import { t } from '../../shared/i18n/index.ts'
import { AccountError, sessionEndedMessage } from '../api.ts'

// The mail program in the browser talks to the mail service's mail endpoint (/jmap/) with the session of the
// mailbox area: the same cookie, and the X-Ownmail-Request header on every request.

const CAPABILITIES = [
  'urn:ietf:params:jmap:core',
  'urn:ietf:params:jmap:mail',
  'urn:ietf:params:jmap:submission',
]

export type MailSession = {
  accounts: Record<string, { name: string; isPersonal: boolean; isReadOnly: boolean }>
  primaryAccounts: Record<string, string>
  username: string
}

export type Mailbox = {
  id: string
  name: string
  parentId: string | null
  role: string | null
  sortOrder: number
  totalEmails: number
  unreadEmails: number
  myRights: {
    mayAddItems: boolean
    mayRemoveItems: boolean
    maySetSeen: boolean
    maySetKeywords: boolean
    mayCreateChild: boolean
    maySubmit: boolean
  }
}

export type Address = { name: string | null; email: string }

export type EmailSummary = {
  id: string
  threadId: string
  mailboxIds: Record<string, boolean>
  keywords: Record<string, boolean>
  from: Address[] | null
  to: Address[] | null
  subject: string | null
  receivedAt: string
  preview: string
  hasAttachment: boolean
}

export type BodyPart = {
  partId: string | null
  blobId: string | null
  size: number
  name: string | null
  type: string
  disposition: string | null
  cid: string | null
}

export type Email = EmailSummary & {
  cc: Address[] | null
  bcc: Address[] | null
  replyTo: Address[] | null
  sentAt: string | null
  messageId: string[] | null
  inReplyTo: string[] | null
  references: string[] | null
  attachments: BodyPart[]
  textBody: BodyPart[]
  bodyValues: Record<string, { value: string; isTruncated: boolean }>
}

export type Identity = { id: string; name: string; email: string }

export const SUMMARY_PROPERTIES = [
  'threadId',
  'mailboxIds',
  'keywords',
  'from',
  'to',
  'subject',
  'receivedAt',
  'preview',
  'hasAttachment',
]

const EMAIL_PROPERTIES = [
  ...SUMMARY_PROPERTIES,
  'cc',
  'bcc',
  'replyTo',
  'sentAt',
  'messageId',
  'inReplyTo',
  'references',
  'attachments',
  'textBody',
  'bodyValues',
]

// A method's error answer, worded for people.
export class MailError extends Error {
  type: string
  constructor(type: string, message: string) {
    super(message)
    this.name = 'MailError'
    this.type = type
  }
}

function offline() {
  return new AccountError(0, t({ defaultMessage: "Can't reach the mail server. Check your connection and try again." }))
}

async function send(url: string, init: RequestInit): Promise<Response> {
  let response: Response
  try {
    response = await fetch(url, {
      ...init,
      credentials: 'same-origin',
      headers: { 'X-Ownmail-Request': '1', ...(init.headers ?? {}) },
    })
  } catch {
    throw offline()
  }
  if (response.status === 401) throw new AccountError(401, sessionEndedMessage())
  if (!response.ok) {
    let detail = ''
    try {
      const body: unknown = await response.json()
      if (body && typeof body === 'object' && 'detail' in body && typeof body.detail === 'string') detail = body.detail
    } catch {
      // not JSON
    }
    if (response.status === 413) throw new AccountError(413, t({ defaultMessage: 'The file is too large.' }))
    if (response.status === 429) throw new AccountError(429, t({ defaultMessage: 'Too many attempts. Wait a moment and try again.' }))
    throw new AccountError(response.status, detail || t({ defaultMessage: 'Something went wrong on the server. Try again in a moment.' }))
  }
  return response
}

export async function loadMailSession(): Promise<MailSession> {
  return (await send('/jmap/session', { method: 'GET' })).json() as Promise<MailSession>
}

type Call = [string, Record<string, unknown>, string]

// Runs method calls in one request and returns their answers by call id. A method that failed throws.
export async function call(...calls: Call[]): Promise<Record<string, Record<string, unknown>>> {
  const response = await send('/jmap/api', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ using: CAPABILITIES, methodCalls: calls }),
  })
  const body = (await response.json()) as { methodResponses: [string, Record<string, unknown>, string][] }
  const out: Record<string, Record<string, unknown>> = {}
  for (const [name, args, id] of body.methodResponses) {
    if (name === 'error') throw new MailError(String(args.type ?? ''), methodErrorText(args))
    // Implicit answers (the Email/set after sending) come with the same id: keep both.
    out[out[id] ? `${id}:${name}` : id] = args
  }
  return out
}

function methodErrorText(args: Record<string, unknown>): string {
  switch (args.type) {
    case 'accountReadOnly':
      return t({ defaultMessage: 'You may only read this mailbox.' })
    case 'unsupportedFilter':
      return t({ defaultMessage: 'This search reads too much mail at once. Search in one folder or for other words.' })
    case 'accountNotFound':
      return t({ defaultMessage: "This mailbox isn't available to you any more." })
  }
  return t({ defaultMessage: 'Something went wrong on the server. Try again in a moment.' })
}

// The text of a SetError, worded for people.
export function setErrorText(error: unknown): string {
  if (!error || typeof error !== 'object') return t({ defaultMessage: 'Something went wrong. Try again.' })
  const e = error as { type?: string; description?: string }
  switch (e.type) {
    case 'overQuota':
      return t({ defaultMessage: 'The mailbox is full.' })
    case 'tooLarge':
      return t({ defaultMessage: 'The message is too large.' })
    case 'noRecipients':
      return t({ defaultMessage: 'Add at least one recipient.' })
    case 'forbiddenFrom':
    case 'forbiddenToSend':
    case 'invalidRecipients':
    case 'tooManyRecipients':
      return e.description || t({ defaultMessage: "The message couldn't be sent." })
    case 'invalidProperties':
      return e.description || t({ defaultMessage: 'Something in the message is not valid.' })
    case 'notFound':
      return t({ defaultMessage: "The message isn't there any more." })
    case 'forbidden':
      return t({ defaultMessage: "You aren't allowed to do this in this mailbox." })
  }
  return t({ defaultMessage: 'Something went wrong. Try again.' })
}

// Throws the first failure of a /set answer.
export function checkSet(answer: Record<string, unknown> | undefined) {
  if (!answer) return
  for (const key of ['notCreated', 'notUpdated', 'notDestroyed']) {
    const failed = answer[key] as Record<string, unknown> | null | undefined
    if (failed) {
      const first = Object.values(failed)[0]
      if (first) throw new MailError(String((first as { type?: string }).type ?? ''), setErrorText(first))
    }
  }
}

export async function loadMailboxes(accountId: string): Promise<Mailbox[]> {
  const r = await call(['Mailbox/get', { accountId }, 'm'])
  return (r.m.list as Mailbox[]).sort(compareMailboxes)
}

const ROLE_ORDER: Record<string, number> = { inbox: 1, drafts: 2, sent: 3, archive: 4, junk: 5, trash: 6 }

export function compareMailboxes(a: Mailbox, b: Mailbox): number {
  const ra = ROLE_ORDER[a.role ?? ''] ?? 10
  const rb = ROLE_ORDER[b.role ?? ''] ?? 10
  return ra - rb || a.name.localeCompare(b.name)
}

export type EmailPage = { ids: string[]; total: number; emails: EmailSummary[] }

export async function loadEmails(accountId: string, mailboxId: string, search: string, limit: number): Promise<EmailPage> {
  const filter: Record<string, unknown> = { inMailbox: mailboxId }
  const text = search.trim()
  const r = await call(
    [
      'Email/query',
      {
        accountId,
        filter: text ? { operator: 'AND', conditions: [filter, { text }] } : filter,
        sort: [{ property: 'receivedAt', isAscending: false }],
        limit,
        calculateTotal: true,
      },
      'q',
    ],
    [
      'Email/get',
      {
        accountId,
        '#ids': { resultOf: 'q', name: 'Email/query', path: '/ids' },
        properties: SUMMARY_PROPERTIES,
      },
      'g',
    ],
  )
  const emails = r.g.list as EmailSummary[]
  const byId = new Map(emails.map((e) => [e.id, e]))
  const ids = r.q.ids as string[]
  return { ids, total: Number(r.q.total ?? ids.length), emails: ids.map((id) => byId.get(id)).filter((e) => e !== undefined) }
}

export async function loadEmail(accountId: string, id: string): Promise<Email | null> {
  const r = await call([
    'Email/get',
    { accountId, ids: [id], properties: EMAIL_PROPERTIES, fetchTextBodyValues: true, maxBodyValueBytes: 512 * 1024 },
    'g',
  ])
  return ((r.g.list as Email[])[0] ?? null)
}

// The HTML version of a saved draft, if it has one (to keep its formatting when it is opened again).
export async function loadDraftHTML(accountId: string, id: string): Promise<string | null> {
  const r = await call([
    'Email/get',
    { accountId, ids: [id], properties: ['htmlBody', 'textBody', 'bodyValues'], fetchHTMLBodyValues: true, maxBodyValueBytes: 512 * 1024 },
    'g',
  ])
  const e = (r.g.list as { htmlBody: BodyPart[]; textBody: BodyPart[]; bodyValues: Record<string, { value: string }> }[])[0]
  const part = e?.htmlBody.find((p) => p.type === 'text/html' && p.partId)
  return part?.partId ? e.bodyValues[part.partId]?.value ?? null : null
}

export async function loadIdentities(accountId: string): Promise<Identity[]> {
  const r = await call(['Identity/get', { accountId }, 'i'])
  return r.i.list as Identity[]
}

// Changes keywords or the mailbox of messages, or deletes them for good.
export async function changeEmails(
  accountId: string,
  update: Record<string, Record<string, unknown>> | null,
  destroy: string[] | null = null,
) {
  const r = await call(['Email/set', { accountId, update, destroy }, 's'])
  checkSet(r.s)
}

export async function uploadFile(accountId: string, file: File): Promise<{ blobId: string; type: string; size: number }> {
  const response = await send(`/jmap/upload/${encodeURIComponent(accountId)}/`, {
    method: 'POST',
    headers: { 'Content-Type': file.type || 'application/octet-stream' },
    body: file,
  })
  return response.json() as Promise<{ blobId: string; type: string; size: number }>
}

export type Draft = {
  identity: Identity
  to: string[]
  cc: string[]
  bcc: string[]
  subject: string
  text: string
  // The formatted version (a whole HTML document), or null for a message in plain text.
  html: string | null
  inReplyTo: string[] | null
  references: string[] | null
  attachments: { blobId: string; name: string; type: string; size: number }[]
}

function addresses(list: string[]): Address[] {
  return list.map((email) => ({ name: null, email }))
}

function draftEmail(d: Draft, draftsId: string, keywords: Record<string, boolean>) {
  return {
    mailboxIds: { [draftsId]: true },
    keywords,
    from: [{ name: d.identity.name || null, email: d.identity.email }],
    to: addresses(d.to),
    cc: addresses(d.cc),
    bcc: addresses(d.bcc),
    subject: d.subject,
    inReplyTo: d.inReplyTo,
    references: d.references,
    // A formatted message has both versions; the server puts them together (and side by side for programs that
    // show only one).
    bodyValues: d.html ? { body: { value: d.text }, html: { value: d.html } } : { body: { value: d.text } },
    textBody: [{ partId: 'body', type: 'text/plain' }],
    ...(d.html ? { htmlBody: [{ partId: 'html', type: 'text/html' }] } : {}),
    attachments: d.attachments.map((a) => ({ blobId: a.blobId, name: a.name, type: a.type })),
  }
}

// Saves a draft in the Drafts folder, replacing an earlier one; returns the new draft's id.
export async function saveDraft(accountId: string, d: Draft, draftsId: string, replaces: string | null): Promise<string> {
  const r = await call([
    'Email/set',
    {
      accountId,
      create: { draft: draftEmail(d, draftsId, { $draft: true, $seen: true }) },
      destroy: replaces ? [replaces] : null,
    },
    's',
  ])
  checkSet(r.s)
  return ((r.s.created as Record<string, { id: string }>).draft).id
}

// Sends a message: it is written as a draft, sent, and moved to the Sent folder; an earlier draft goes.
export async function sendMessage(
  accountId: string,
  d: Draft,
  draftsId: string,
  sentId: string | null,
  replaces: string | null,
  answered: string | null,
) {
  const onSuccess: Record<string, unknown> = { 'keywords/$draft': null, [`mailboxIds/${draftsId}`]: null }
  if (sentId) onSuccess[`mailboxIds/${sentId}`] = true
  const r = await call(
    [
      'Email/set',
      {
        accountId,
        create: { draft: draftEmail(d, draftsId, { $draft: true, $seen: true }) },
        destroy: replaces ? [replaces] : null,
      },
      'c',
    ],
    [
      'EmailSubmission/set',
      {
        accountId,
        create: { send: { identityId: d.identity.id, emailId: '#draft' } },
        onSuccessUpdateEmail: sentId ? { '#send': onSuccess } : undefined,
        onSuccessDestroyEmail: sentId ? undefined : ['#send'],
      },
      's',
    ],
  )
  checkSet(r.c)
  checkSet(r.s)
  if (answered) {
    // Marking the original is a courtesy: the message went out either way.
    await changeEmails(accountId, { [answered]: { 'keywords/$answered': true } }).catch(() => undefined)
  }
}

export function viewUrl(accountId: string, emailId: string, images: boolean): string {
  return `/jmap/view/${encodeURIComponent(accountId)}/${encodeURIComponent(emailId)}${images ? '?images=1' : ''}`
}

export function downloadUrl(accountId: string, blobId: string, name: string, type: string): string {
  return `/jmap/download/${encodeURIComponent(accountId)}/${encodeURIComponent(blobId)}/${encodeURIComponent(name)}?type=${encodeURIComponent(type)}`
}

// Whether a message has pictures from the internet (they are only loaded when asked for).
export async function hasRemoteImages(accountId: string, emailId: string): Promise<boolean> {
  try {
    const response = await fetch(viewUrl(accountId, emailId, false), { method: 'HEAD', credentials: 'same-origin' })
    return response.headers.get('X-Ownmail-Remote-Images') === '1'
  } catch {
    return false
  }
}

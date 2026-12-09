import { ApiError, encodeSegment, fallbackMessage, isNotFound, request } from '../../shared/api/index.ts'
import { t } from '../../shared/i18n/index.ts'
import type { RelayCheck, RelayInput } from '../../shared/settings/index.ts'
import type { FilteredEntry, FilteredResult, LearnedCounts } from './types.ts'
import type { AliasOptions, AppPassword, ArchiveQuery, ArchiveResult, BookingChange, ClientHostRecord, ImportCheck, ImportChoices, ImportSource, LimitsChange, MailAlias, MailDeliverability, MailDomain, MailDomainArchive, MailImport, MailOrganisation, MailRecords, MailRestore, MailStatus, MailTLSReports, Mailbox, MailboxBackups, MailboxChange, MailboxKind, MailboxRules, NewAppPassword, NewMailbox } from './types.ts'

const domainPath = (domain: string) => `/mail/domains/${encodeSegment(domain)}`

// Lists may come as null from the server; the interface always sees arrays.
function withDomainLists(mail: MailDomain): MailDomain {
  const organisation = mail.organisation ?? null
  return { ...mail, organisation: organisation ? { ...organisation, domains: organisation.domains ?? [] } : null }
}

export const listMailDomains = async () =>
  ((await request<MailDomain[] | null>('/mail/domains')) ?? []).map(withDomainLists)
export const getMailDomain = async (domain: string) => withDomainLists(await request<MailDomain>(domainPath(domain)))
export const enableMailDomain = (domain: string) =>
  request<MailDomain>('/mail/domains', { method: 'POST', body: { domain } })
export const checkMailDomain = (domain: string) =>
  request<MailDomain>(`${domainPath(domain)}/check`, { method: 'POST' })
export const activateMailDomain = (domain: string) =>
  request<MailDomain>(`${domainPath(domain)}/activate`, { method: 'POST' })
export const setMailDomainMTASTS = async (domain: string, mode: 'testing' | 'enforce') =>
  withDomainLists(await request<MailDomain>(`${domainPath(domain)}/mta-sts`, { method: 'PUT', body: { mode } }))
export async function getMailTLSReports(domain: string): Promise<MailTLSReports> {
  const data = await request<MailTLSReports>(`${domainPath(domain)}/tls-reports`)
  return {
    ...data,
    orgs: data.orgs ?? [],
    failures: (data.failures ?? []).map((failure) => ({ ...failure, orgs: failure.orgs ?? [] })),
  }
}
const withResults = (data: MailDeliverability): MailDeliverability => ({ ...data, results: data.results ?? [] })
export const getMailDeliverability = async (domain: string) =>
  withResults(await request<MailDeliverability>(`${domainPath(domain)}/deliverability`))
export const startDeliverabilityCheck = async (domain: string) =>
  withResults(await request<MailDeliverability>(`${domainPath(domain)}/deliverability`, { method: 'POST' }))
export const startDKIMKeyChange = async (domain: string) =>
  withDomainLists(await request<MailDomain>(`${domainPath(domain)}/dkim-change`, { method: 'POST' }))
export const cancelDKIMKeyChange = async (domain: string) =>
  withDomainLists(await request<MailDomain>(`${domainPath(domain)}/dkim-change`, { method: 'DELETE' }))
export const deleteMailDomain = (domain: string, confirm: string) =>
  request<void>(domainPath(domain), { method: 'DELETE', body: { confirm } })

export const getMailStatus = () => request<MailStatus>('/mail/status')

// ---- organisations ----

const organisationPath = (id: string) => `/mail/organisations/${encodeSegment(id)}`

export const listOrganisations = async () =>
  ((await request<MailOrganisation[] | null>('/mail/organisations')) ?? []).map((organisation) => ({
    ...organisation,
    domains: organisation.domains ?? [],
  }))
export const createOrganisation = (name: string) =>
  request<MailOrganisation>('/mail/organisations', { method: 'POST', body: { name } })
export const renameOrganisation = (id: string, name: string) =>
  request<MailOrganisation>(organisationPath(id), { method: 'PATCH', body: { name } })
export const deleteOrganisation = (id: string) => request<void>(organisationPath(id), { method: 'DELETE' })
// organisation "" lets the domain stand alone.
export const setDomainOrganisation = async (domain: string, organisation: string) =>
  withDomainLists(
    await request<MailDomain>(`${domainPath(domain)}/organisation`, { method: 'PUT', body: { organisation } }),
  )
// The domain's own name for mail programs; name "" removes it.
export const setMailDomainClientHost = async (domain: string, name: string, record: ClientHostRecord | '') =>
  withDomainLists(
    await request<MailDomain>(`${domainPath(domain)}/client-host`, { method: 'PUT', body: { name, record } }),
  )
// The domain's mailboxes may be used from AI programs, or none of them.
export const setMailDomainMayUseAI = async (domain: string, allowed: boolean) =>
  withDomainLists(await request<MailDomain>(`${domainPath(domain)}/may-use-ai`, { method: 'PUT', body: { allowed } }))

export const setMailDomainSignature = async (domain: string, add: boolean) =>
  withDomainLists(await request<MailDomain>(`${domainPath(domain)}/signature`, { method: 'PUT', body: { add } }))

export const setMailDomainPlusAddressing = async (domain: string, on: boolean) =>
  withDomainLists(await request<MailDomain>(`${domainPath(domain)}/plus-addressing`, { method: 'PUT', body: { on } }))

// The domain's own relay; host "" removes it, a password left out keeps the saved one for the same relay and user.
export const setMailDomainRelay = async (domain: string, relay: RelayInput) =>
  withDomainLists(await request<MailDomain>(`${domainPath(domain)}/relay`, { method: 'PUT', body: relay }))

// Connects to a relay for the domain and signs in, as sending would; nothing is sent or saved.
export const testMailDomainRelay = (domain: string, relay: RelayInput) =>
  request<RelayCheck>(`${domainPath(domain)}/relay/test`, { method: 'POST', body: relay })

export const setMailDomainArchive = async (domain: string, archive: MailDomainArchive) =>
  withDomainLists(await request<MailDomain>(`${domainPath(domain)}/archive`, { method: 'PUT', body: archive }))

const archiveParams = (query: ArchiveQuery, cursor?: string) => {
  const params = new URLSearchParams()
  if (query.text.trim()) params.set('q', query.text.trim())
  if (query.after) params.set('after', query.after)
  if (query.before) params.set('before', query.before)
  if (cursor) params.set('cursor', cursor)
  const s = params.toString()
  return s ? `?${s}` : ''
}

export const searchArchive = async (domain: string, query: ArchiveQuery, cursor?: string) => {
  const result = await request<ArchiveResult>(`${domainPath(domain)}/archive${archiveParams(query, cursor)}`)
  return { entries: result.entries ?? [], next: result.next }
}
// Downloads, opened as links (the session cookie goes along).
export const archivedMessageHref = (domain: string, id: string) => `/api${domainPath(domain)}/archive/messages/${encodeSegment(id)}`
export const archiveExportHref = (domain: string, query: ArchiveQuery) => `/api${domainPath(domain)}/archive/export${archiveParams(query)}`

// Lists may come as null (or, from an older server, not at all); the interface always sees them.
function withMailboxLists(mailbox: Mailbox): Mailbox {
  return {
    ...mailbox,
    kind: mailbox.kind === 'shared' || mailbox.kind === 'resource' ? mailbox.kind : 'personal',
    keep_sent_copy: mailbox.keep_sent_copy ?? false,
    booking:
      mailbox.kind === 'resource' && mailbox.booking
        ? { ...mailbox.booking, bookers: mailbox.booking.bookers ?? [] }
        : null,
    shared_with: (mailbox.shared_with ?? []).map((entry) => ({ ...entry, rights: entry.rights ?? [] })),
    access_to: (mailbox.access_to ?? []).map((entry) => ({ ...entry, rights: entry.rights ?? [] })),
  }
}

const mailboxIdPath = (id: string) => `/mail/mailboxes/${encodeSegment(id)}`

export const listMailboxes = async (domain: string) =>
  ((await request<Mailbox[] | null>(`${domainPath(domain)}/mailboxes`)) ?? []).map(withMailboxLists)
export const getMailbox = async (id: string) => withMailboxLists(await request<Mailbox>(mailboxIdPath(id)))
// A shared mailbox has no password; empty fields stay out of the request.
export const createMailbox = async (domain: string, mailbox: NewMailbox) => {
  const body: Record<string, unknown> = { local_part: mailbox.local_part, kind: mailbox.kind }
  if (mailbox.kind === 'personal') body.password = mailbox.password ?? ''
  if (mailbox.display_name) body.display_name = mailbox.display_name
  if (mailbox.kind === 'shared' && mailbox.keep_sent_copy) body.keep_sent_copy = true
  return withMailboxLists(await request<Mailbox>(`${domainPath(domain)}/mailboxes`, { method: 'POST', body }))
}
// Making a mailbox personal needs a new password; making it shared drops its password and app passwords.
export const setMailboxKind = async (id: string, kind: MailboxKind, password = '') =>
  withMailboxLists(
    await request<Mailbox>(`${mailboxIdPath(id)}/kind`, {
      method: 'PUT',
      body: kind === 'personal' ? { kind, password } : { kind },
    }),
  )
// The booking rules of a room or equipment.
export const setResourceBooking = async (id: string, change: BookingChange) =>
  withMailboxLists(await request<Mailbox>(`${mailboxIdPath(id)}/booking`, { method: 'PUT', body: change }))
// The kinds of mailbox the mail server offers; an older server answers 404: personal and shared.
export const getMailboxKinds = async (): Promise<MailboxKind[]> => {
  try {
    const answer = await request<{ kinds: string[] | null }>('/mail/mailbox-kinds')
    return (answer.kinds ?? []).filter((k): k is MailboxKind => k === 'personal' || k === 'shared' || k === 'resource')
  } catch (error) {
    if (isNotFound(error)) return ['personal', 'shared']
    throw error
  }
}
export const setKeepSentCopy = async (id: string, keep: boolean) =>
  withMailboxLists(
    await request<Mailbox>(`${mailboxIdPath(id)}/keep-sent-copy`, { method: 'PUT', body: { keep_sent_copy: keep } }),
  )
// Gives a personal mailbox of the organisation access to a shared one, or changes its rights.
export const setMailboxGrant = async (id: string, address: string, rights: string[]) =>
  withMailboxLists(await request<Mailbox>(`${mailboxIdPath(id)}/grants`, { method: 'PUT', body: { address, rights } }))
export const removeMailboxGrant = async (id: string, granteeId: string) =>
  withMailboxLists(await request<Mailbox>(`${mailboxIdPath(id)}/grants/${encodeSegment(granteeId)}`, { method: 'DELETE' }))
export const setMailboxPassword = (id: string, password: string) =>
  request<void>(`/mail/mailboxes/${encodeSegment(id)}/password`, { method: 'POST', body: { password } })
// The mailbox may be used from AI programs, or not.
export const setMailboxMayUseAI = async (id: string, allowed: boolean) =>
  withMailboxLists(await request<Mailbox>(`${mailboxIdPath(id)}/may-use-ai`, { method: 'PUT', body: { allowed } }))

export const setMailboxLimits = (id: string, change: LimitsChange) => updateMailbox(id, change)
export const updateMailbox = (id: string, change: MailboxChange) =>
  request<Mailbox>(`/mail/mailboxes/${encodeSegment(id)}`, { method: 'PATCH', body: change })

// ---- app passwords ----

const appPasswordsPath = (id: string) => `/mail/mailboxes/${encodeSegment(id)}/app-passwords`

export const listAppPasswords = async (id: string) => (await request<AppPassword[] | null>(appPasswordsPath(id))) ?? []
// The answer carries the password once; callers show it and drop it.
export const createAppPassword = (id: string, name: string, sendOnly: boolean) =>
  request<NewAppPassword>(appPasswordsPath(id), { method: 'POST', body: { name, send_only: sendOnly } })
export const revokeAppPassword = (id: string, appId: string) =>
  request<void>(`${appPasswordsPath(id)}/${encodeSegment(appId)}`, { method: 'DELETE' })
// ---- out-of-office and forwarding ----

const mailboxRulesPath = (id: string) => `/mail/mailboxes/${encodeSegment(id)}`

export type OutOfOfficeRequest = {
  enabled: boolean
  subject: string
  text: string
  start: string
  end: string
  zone: string
  days: number
}
export type ForwardingRequest = { enabled: boolean; to: string; keep_copy: boolean }

export const getMailboxRules = (id: string) => request<MailboxRules>(`${mailboxRulesPath(id)}/rules`)
export const setMailboxOutOfOffice = (id: string, body: OutOfOfficeRequest, replace: boolean) =>
  request<MailboxRules>(`${mailboxRulesPath(id)}/out-of-office`, { method: 'PUT', body: { ...body, replace } })
export const setMailboxForwarding = (id: string, body: ForwardingRequest, replace: boolean) =>
  request<MailboxRules>(`${mailboxRulesPath(id)}/forwarding`, { method: 'PUT', body: { ...body, replace } })
export const setMailboxMayForward = (id: string, allowed: boolean) =>
  request<void>(`${mailboxRulesPath(id)}/may-forward`, { method: 'PUT', body: { allowed } })

// The mailbox's mail, calendars and contacts are left out of every backup, or taken in again.
export const setMailboxBackupExcluded = async (id: string, excluded: boolean) =>
  withMailboxLists(await request<Mailbox>(`${mailboxIdPath(id)}/backup`, { method: 'PUT', body: { excluded } }))
export const unblockMailbox = (id: string) => request<void>(`/mail/mailboxes/${encodeSegment(id)}/unblock`, { method: 'POST' })

// For someone who lost their phone and their backup codes: they sign in to their mailbox's page with the
// password alone again.
export const turnOffMailboxTwoFactor = (id: string) =>
  request<Mailbox>(`/mail/mailboxes/${encodeSegment(id)}/two-factor/off`, { method: 'POST' })
export const deleteMailbox = (id: string) => request<void>(`/mail/mailboxes/${encodeSegment(id)}`, { method: 'DELETE' })
// A file download, opened as a link (the session cookie goes along).
export const appleProfileHref = (id: string) => `/api/mail/mailboxes/${encodeSegment(id)}/apple-profile`

export const listAllMailboxes = async () =>
  ((await request<Mailbox[] | null>('/mail/mailboxes')) ?? []).map(withMailboxLists)

const withAliasDefaults = (alias: MailAlias): MailAlias => ({
  ...alias,
  targets: alias.targets ?? [],
  sender_policy: alias.sender_policy || 'anyone',
  senders: alias.senders ?? [],
  hide_from_directory: alias.hide_from_directory ?? false,
})

export const listAliases = async (domain: string) =>
  ((await request<MailAlias[] | null>(`${domainPath(domain)}/aliases`)) ?? []).map(withAliasDefaults)
export const listAllAliases = async () =>
  ((await request<MailAlias[] | null>('/mail/aliases')) ?? []).map(withAliasDefaults)
export const createAlias = (domain: string, localPart: string, targets: string[], options: AliasOptions) =>
  request<MailAlias>(`${domainPath(domain)}/aliases`, {
    method: 'POST',
    body: { local_part: localPart, targets, ...options },
  })
export const updateAlias = (id: string, localPart: string, targets: string[], options: AliasOptions) =>
  request<MailAlias>(`/mail/aliases/${encodeSegment(id)}`, { method: 'PUT', body: { local_part: localPart, targets, ...options } })
export const deleteAlias = (id: string) => request<void>(`/mail/aliases/${encodeSegment(id)}`, { method: 'DELETE' })

export async function getMailRecords(domain: string): Promise<MailRecords> {
  const data = await request<MailRecords>(`${domainPath(domain)}/records`)
  return {
    ...data,
    records: (data.records ?? []).map((record) => ({ ...record, found: record.found ?? [], ttl: record.ttl ?? 0 })),
    ptr: {
      ...(data.ptr ?? { id: 'ptr', state: 'unknown', detail: '' }),
      found: data.ptr?.found ?? [],
      expected: data.ptr?.expected ?? [],
    },
  }
}

// ---- import and export ----

const mailboxPath = (domain: string, localPart: string) =>
  `${domainPath(domain)}/mailboxes/${encodeSegment(localPart)}`

export const checkImport = (domain: string, localPart: string, source: ImportSource) =>
  request<ImportCheck>(`${mailboxPath(domain, localPart)}/imports/check`, { method: 'POST', body: source })
export const startImport = (domain: string, localPart: string, source: ImportSource, choices: ImportChoices) =>
  request<MailImport>(`${mailboxPath(domain, localPart)}/imports`, { method: 'POST', body: { ...source, choices } })
export const createUpload = (domain: string, localPart: string, name: string, size: number) =>
  request<MailImport>(`${mailboxPath(domain, localPart)}/uploads`, { method: 'POST', body: { name, size } })
export const startFileImport = (domain: string, localPart: string, id: string, choices: ImportChoices) =>
  request<MailImport>(`${mailboxPath(domain, localPart)}/imports/${encodeSegment(id)}/start`, { method: 'POST', body: { choices } })
export const continueImport = (domain: string, localPart: string, id: string, password: string) =>
  request<MailImport>(`${mailboxPath(domain, localPart)}/imports/${encodeSegment(id)}/start`, { method: 'POST', body: { password } })
export const listImports = async (domain: string, localPart: string) =>
  (await request<MailImport[] | null>(`${mailboxPath(domain, localPart)}/imports`)) ?? []
export const getImport = (domain: string, localPart: string, id: string) =>
  request<MailImport>(`${mailboxPath(domain, localPart)}/imports/${encodeSegment(id)}`)
export const cancelImport = (domain: string, localPart: string, id: string) =>
  request<void>(`${mailboxPath(domain, localPart)}/imports/${encodeSegment(id)}`, { method: 'DELETE' })
// A file download, opened as a link (the session cookie goes along).
export const exportHref = (domain: string, localPart: string) => `/api${mailboxPath(domain, localPart)}/export`

// uploadPart sends one part of a file and reports the bytes sent so far;
// it resolves with how many bytes the server has stored.
export function uploadPart(
  domain: string,
  localPart: string,
  id: string,
  offset: number,
  part: Blob,
  onBytes: (sent: number) => void,
  signal?: AbortSignal,
): Promise<number> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('PUT', `/api${mailboxPath(domain, localPart)}/uploads/${encodeSegment(id)}?offset=${offset}`)
    xhr.setRequestHeader('X-Ownmail-Request', '1')
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    xhr.withCredentials = true
    xhr.upload.onprogress = (event) => onBytes(event.loaded)
    xhr.onerror = () =>
      reject(
        new ApiError(
          0,
          t({
            defaultMessage: "Can't reach OwnMail. Check your connection and try again.",
          }),
        ),
      )
    xhr.ontimeout = xhr.onerror
    xhr.onabort = () => reject(new DOMException(t({ defaultMessage: 'The upload was stopped.' }), 'AbortError'))
    xhr.onload = () => {
      let data: unknown = null
      try {
        data = JSON.parse(xhr.responseText)
      } catch {
        // Not JSON; handled below.
      }
      if (xhr.status >= 200 && xhr.status < 300 && data && typeof data === 'object' && 'received' in data) {
        resolve(Number(data.received))
        return
      }
      const message =
        data && typeof data === 'object' && 'error' in data && typeof data.error === 'string' ? data.error : ''
      reject(new ApiError(xhr.status, message || fallbackMessage(xhr.status)))
    }
    signal?.addEventListener('abort', () => xhr.abort())
    xhr.send(part)
  })
}

// ---- restore from a backup ----

export async function listMailboxBackups(domain: string, localPart: string): Promise<MailboxBackups> {
  const data = await request<MailboxBackups>(`${mailboxPath(domain, localPart)}/backups`)
  return { backups: data.backups ?? [], unavailable: data.unavailable ?? [] }
}
export const startRestore = (domain: string, localPart: string, target: string, snapshot: string, folder: string) =>
  request<MailRestore>(`${mailboxPath(domain, localPart)}/restore`, { method: 'POST', body: { target, snapshot, folder } })
// The restore under way or the last one; null when there was none.
export async function getRestore(domain: string, localPart: string): Promise<MailRestore | null> {
  try {
    return (await request<MailRestore | null>(`${mailboxPath(domain, localPart)}/restore`)) ?? null
  } catch (error) {
    if (isNotFound(error)) return null
    throw error
  }
}
export const cancelRestore = (domain: string, localPart: string) =>
  request<void>(`${mailboxPath(domain, localPart)}/restore`, { method: 'DELETE' })

export const searchFiltered = async (domain: string, text: string, cursor?: string) => {
  const q = new URLSearchParams()
  if (text) q.set('q', text)
  if (cursor) q.set('cursor', cursor)
  const r = await request<FilteredResult>(`${domainPath(domain)}/filtered${q.size ? `?${q}` : ''}`)
  return { entries: r.entries ?? [], next: r.next }
}
export const moveFilteredToInbox = (domain: string, id: string) =>
  request<FilteredEntry>(`${domainPath(domain)}/filtered/${encodeSegment(id)}/to-inbox`, { method: 'POST' })
export const releaseHeld = (domain: string, id: string) =>
  request<FilteredEntry>(`${domainPath(domain)}/filtered/${encodeSegment(id)}/release`, { method: 'POST' })
export const deleteHeld = (domain: string, id: string) => request<void>(`${domainPath(domain)}/filtered/${encodeSegment(id)}`, { method: 'DELETE' })
export const mailboxLearned = (id: string) => request<LearnedCounts>(`/mail/mailboxes/${encodeSegment(id)}/learned`)
export const forgetMailboxLearned = (id: string) => request<void>(`/mail/mailboxes/${encodeSegment(id)}/learned`, { method: 'DELETE' })

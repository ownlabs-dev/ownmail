import { formatDate, formatDateTime, formatTime, type DateFormatOptions } from '../../shared/format/index.ts'
import { currentIntl, t } from '../../shared/i18n/index.ts'
import type { Address, Email, Identity, Mailbox } from './jmap.ts'

// Words and small rules of the mail program, apart from the components so they can be tested.

// The name of a folder as people know it: the usual folders in the interface's language.
export function mailboxName(m: Pick<Mailbox, 'name' | 'role'>): string {
  switch (m.role) {
    case 'inbox':
      return t({ defaultMessage: 'Inbox' })
    case 'drafts':
      return t({ defaultMessage: 'Drafts' })
    case 'sent':
      return t({ defaultMessage: 'Sent' })
    case 'archive':
      return t({ defaultMessage: 'Archive' })
    case 'junk':
      return t({ defaultMessage: 'Junk' })
    case 'trash':
      return t({ defaultMessage: 'Trash' })
  }
  return m.name
}

// Folders in the order of the tree: each folder followed by those inside it, with their depth.
export function mailboxTree(list: Mailbox[]): { mailbox: Mailbox; depth: number }[] {
  const children = new Map<string | null, Mailbox[]>()
  const ids = new Set(list.map((m) => m.id))
  for (const m of list) {
    const parent = m.parentId && ids.has(m.parentId) ? m.parentId : null
    children.set(parent, [...(children.get(parent) ?? []), m])
  }
  const out: { mailbox: Mailbox; depth: number }[] = []
  const walk = (parent: string | null, depth: number) => {
    for (const m of children.get(parent) ?? []) {
      out.push({ mailbox: m, depth })
      if (depth < 20) walk(m.id, depth + 1)
    }
  }
  walk(null, 0)
  return out
}

// The title of a folder above its messages: its name, and for a folder named with levels ("A/B/C") the level
// above it too ("C · B"), since names like INBOX repeat.
export function mailboxTitle(m: Pick<Mailbox, 'name' | 'role'>): string {
  const parts = m.role ? [] : m.name.split('/').filter(Boolean)
  return parts.length >= 2 ? `${parts[parts.length - 1]} · ${parts[parts.length - 2]}` : mailboxName(m)
}

// A folder in the tree of the folder list: a mailbox folder, or a group standing for the levels of folders named
// "A/B/C" whose parents don't exist as folders (for example copies of other mailboxes' folders from another
// server: "Shared/team@example.com/INBOX").
export type FolderNode = { key: string; label: string; mailbox: Mailbox | null; children: FolderNode[] }

export function folderTree(list: Mailbox[]): FolderNode[] {
  const ids = new Set(list.map((m) => m.id))
  const byParent = new Map<string | null, Mailbox[]>()
  for (const m of list) {
    const parent = m.parentId && ids.has(m.parentId) ? m.parentId : null
    byParent.set(parent, [...(byParent.get(parent) ?? []), m])
  }
  const build = (m: Mailbox, depth: number): FolderNode => ({
    key: m.id,
    label: mailboxName(m),
    mailbox: m,
    children: depth < 20 ? (byParent.get(m.id) ?? []).map((c) => build(c, depth + 1)) : [],
  })
  const roots: FolderNode[] = []
  const groups = new Map<string, FolderNode>()
  for (const m of byParent.get(null) ?? []) {
    const node = build(m, 0)
    const parts = m.role ? [] : m.name.split('/').filter(Boolean)
    if (parts.length < 2) {
      roots.push(node)
      continue
    }
    node.label = parts[parts.length - 1]
    let level = roots
    let path = ''
    for (const part of parts.slice(0, -1)) {
      path += '/' + part
      let group = groups.get(path)
      if (!group) {
        group = { key: 'group:' + path, label: part, mailbox: null, children: [] }
        groups.set(path, group)
        level.push(group)
      }
      level = group.children
    }
    level.push(node)
  }
  return roots
}

// The unread messages of a folder and everything below it, without Junk and Trash.
export function unreadBelow(node: FolderNode): number {
  const own = node.mailbox && node.mailbox.role !== 'junk' && node.mailbox.role !== 'trash' ? node.mailbox.unreadEmails : 0
  return node.children.reduce((n, c) => n + unreadBelow(c), own)
}

// Whether the folder with id is the node or below it.
export function holds(node: FolderNode, id: string | undefined): boolean {
  return id !== undefined && (node.mailbox?.id === id || node.children.some((c) => holds(c, id)))
}

export function addressName(a: Address): string {
  return a.name?.trim() || a.email
}

// "Ann, Bob and 2 more": who a message is from or to, for a list.
export function people(list: Address[] | null | undefined): string {
  if (!list || list.length === 0) return t({ defaultMessage: '(nobody)' })
  const names = list.slice(0, 2).map(addressName)
  if (list.length > 2) {
    return t({ defaultMessage: '{names} and {count, plural, one {# more} other {# more}}' }, {
      names: names.join(', '),
      count: list.length - 2,
    })
  }
  return currentIntl().formatList(names, { type: 'conjunction' })
}

export function subjectText(subject: string | null | undefined): string {
  return subject?.trim() || t({ defaultMessage: '(no subject)' })
}

// A time in a list: the time for today, else the date.
export function listDate(iso: string, now = new Date(), options?: DateFormatOptions): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return sameDay(d, now, options) ? formatTime(d, options) : formatDate(d, options)
}

function sameDay(a: Date, b: Date, options?: DateFormatOptions): boolean {
  return formatDate(a, options) === formatDate(b, options)
}

const prefixRe = /^\s*((re|aw|fwd?|wg)\s*:\s*)+/i

// The subject of an answer or a forwarded message, without piling up prefixes.
export function replySubject(subject: string | null | undefined): string {
  return `Re: ${(subject ?? '').replace(prefixRe, '').trim()}`
}

export function forwardSubject(subject: string | null | undefined): string {
  return `Fwd: ${(subject ?? '').replace(prefixRe, '').trim()}`
}

function lower(list: Address[] | null | undefined): string[] {
  return (list ?? []).map((a) => a.email.toLowerCase()).filter(Boolean)
}

// Who an answer goes to: the Reply-To or the sender; to everyone, also the other recipients but never the
// person's own addresses. Repeats are left out.
export function replyRecipients(e: Email, all: boolean, own: string[]): { to: string[]; cc: string[] } {
  const mine = new Set(own.map((a) => a.toLowerCase()))
  const seen = new Set<string>()
  const keep = (list: string[]) =>
    list.filter((a) => {
      if (mine.has(a) || seen.has(a)) return false
      seen.add(a)
      return true
    })
  const fromMe = lower(e.from).some((a) => mine.has(a))
  // Answering one's own sent message goes to its recipients again.
  let to = keep(fromMe ? lower(e.to) : lower(e.replyTo).length ? lower(e.replyTo) : lower(e.from))
  if (to.length === 0 && fromMe) to = keep(lower(e.from))
  const cc = all ? keep([...lower(e.to), ...lower(e.cc)]) : []
  return { to, cc }
}

// The text of a message (as far as it was loaded).
export function bodyText(e: Email): string {
  return e.textBody
    .map((p) => (p.partId ? e.bodyValues[p.partId]?.value ?? '' : ''))
    .join('\n')
    .replace(/\r\n/g, '\n')
}

// The quoted original below an answer.
export function quoted(e: Email, options?: DateFormatOptions): string {
  const who = e.from?.[0] ? addressName(e.from[0]) : t({ defaultMessage: 'someone' })
  const when = formatDateTime(e.sentAt ?? e.receivedAt, options)
  const intro = t({ defaultMessage: 'On {date}, {name} wrote:' }, { date: when, name: who })
  const lines = bodyText(e).trimEnd().split('\n').map((l) => (l.startsWith('>') ? `>${l}` : `> ${l}`))
  return `\n\n${intro}\n${lines.join('\n')}\n`
}

// The text a new message, answer or forward starts with, with the person's signature: below the place to write,
// above what is quoted or forwarded, after the usual "-- " line that mail programs recognise.
export function withSignature(text: string, signature: string | undefined): string {
  const sig = signature?.trim()
  if (!sig) return text
  // A non-breaking space keeps the editor from dropping it; the sent text has a plain one (blocksToText).
  const block = `\n\n--\u00a0\n${sig}`
  const rest = text.replace(/^\n+/, '')
  return rest ? `${block}\n\n${rest}` : block
}

// The forwarded original below the new text.
export function forwarded(e: Email, options?: DateFormatOptions): string {
  const list = (l: Address[] | null) => (l ?? []).map((a) => (a.name ? `${a.name} <${a.email}>` : a.email)).join(', ')
  const rows = [
    t({ defaultMessage: '---------- Forwarded message ----------' }),
    `${t({ defaultMessage: 'From:', description: 'Header of a forwarded message' })} ${list(e.from)}`,
    `${t({ defaultMessage: 'Date:', description: 'Header of a forwarded message' })} ${formatDateTime(e.sentAt ?? e.receivedAt, options)}`,
    `${t({ defaultMessage: 'Subject:', description: 'Header of a forwarded message' })} ${e.subject ?? ''}`,
    `${t({ defaultMessage: 'To:', description: 'Header of a forwarded message' })} ${list(e.to)}`,
  ]
  if (e.cc?.length) rows.push(`${t({ defaultMessage: 'Cc:', description: 'Header of a forwarded message' })} ${list(e.cc)}`)
  return `\n\n${rows.join('\n')}\n\n${bodyText(e).trimEnd()}\n`
}

// The identity an answer is sent from: the one the message was sent to, else the first.
export function answerIdentity(e: Email | null, identities: Identity[]): Identity | undefined {
  if (!e) return identities[0]
  const to = new Set([...lower(e.to), ...lower(e.cc)])
  return identities.find((i) => to.has(i.email.toLowerCase())) ?? identities[0]
}

export function fileSize(bytes: number): string {
  const intl = currentIntl()
  if (bytes < 1024) return t({ defaultMessage: '{n, number} bytes' }, { n: bytes })
  if (bytes < 1024 * 1024) return t({ defaultMessage: '{n} KB' }, { n: intl.formatNumber(Math.round(bytes / 1024)) })
  return t({ defaultMessage: '{n} MB' }, { n: intl.formatNumber(Math.round((bytes / 1024 / 1024) * 10) / 10) })
}

import { addressList } from '../../shared/sharing/rights.ts'
import { uniqueSuggestions, type AddressSuggestion } from '../../shared/ui/addressPicker.ts'
import type {
  MailAlias,
  MailboxForwarding,
  MailboxOutOfOffice,
  MailClientSettings,
  MailDomain,
  Mailbox,
  MailDomainClientHost,
  MailRecord,
  MailTLSReports,
  MailCheckResult,
  MailDeliverability,
  SenderPolicy,
} from './types.ts'
import { currentIntl, t } from '../../shared/i18n/index.ts'

export type Tone = 'positive' | 'neutral' | 'warning'

// ---- the domain ----

export type DomainState = { tone: Tone; label: string; sentence: string }

export function domainState(mail: Pick<MailDomain, 'domain' | 'active' | 'problem'>): DomainState {
  if (mail.active) {
    return { tone: 'positive', label: t({ defaultMessage: 'Receives mail' }), sentence: t({ defaultMessage: 'Mail for addresses on {domain} arrives here.' }, { domain: mail.domain }) }
  }
  return {
    tone: 'warning',
    label: t({ defaultMessage: 'Waiting for its mail records' }),
    sentence: t({ defaultMessage: "Mail for {domain} is received here once the domain's mail records point to this server. Until then its mailboxes can't send or receive." }, { domain: mail.domain }),
  }
}

// ---- sizes and limits ----

const GB = 1024 ** 3
const MB = 1024 ** 2

function trimNumber(value: number, digits: number): string {
  return value.toLocaleString(currentIntl().locale, {
    maximumFractionDigits: digits,
  })
}

export function formatBytes(bytes: number): string {
  if (bytes >= GB)
    return t({ defaultMessage: '{value} GB' }, { value: trimNumber(bytes / GB, bytes >= 10 * GB ? 0 : 1) })
  if (bytes >= MB)
    return t({ defaultMessage: '{value} MB' }, { value: trimNumber(bytes / MB, bytes >= 10 * MB ? 0 : 1) })
  if (bytes === 0) return t({ defaultMessage: '{value} MB' }, { value: '0' })
  if (bytes >= 1024) return t({ defaultMessage: '{value} KB' }, { value: trimNumber(bytes / 1024, 0) })
  return t({ defaultMessage: '{count, plural, one {# byte} other {# bytes}}' }, { count: bytes })
}

export function usageText(mailbox: Pick<Mailbox, 'quota_bytes' | 'usage'>): string {
  const quota = mailbox.quota_bytes > 0 ? formatBytes(mailbox.quota_bytes) : null
  if (!mailbox.usage) return quota ? t({ defaultMessage: 'Room for {quota}' }, { quota }) : t({ defaultMessage: 'No storage limit' })
  const used = formatBytes(mailbox.usage.used_bytes)
  return quota ? t({ defaultMessage: '{used} of {quota} used' }, { used, quota }) : t({ defaultMessage: '{used} used, no storage limit' }, { used })
}

// Share of the quota in use, 0 to 1; null without a quota or usage.
export function usageShare(mailbox: Pick<Mailbox, 'quota_bytes' | 'usage'>): number | null {
  if (!mailbox.usage || mailbox.quota_bytes <= 0) return null
  return Math.min(1, mailbox.usage.used_bytes / mailbox.quota_bytes)
}

// How full a mailbox is when that needs attention: full (new mail is refused) or nearly full (the server's
// mark, 90 % of its quota); null otherwise, without a quota, or when the mail server could not be asked.
export function fullness(mailbox: Pick<Mailbox, 'quota_bytes' | 'usage'>): 'full' | 'nearly' | null {
  const usage = mailbox.usage
  if (!usage || mailbox.quota_bytes <= 0) return null
  if (usage.used_bytes >= mailbox.quota_bytes) return 'full'
  return usage.nearly_full ? 'nearly' : null
}

// The word for a mailbox's fullness, as a status next to its address.
export function fullnessText(fullness: 'full' | 'nearly'): string {
  return fullness === 'full' ? t({ defaultMessage: 'Full', description: 'Status of a mailbox that stores as much as it may' }) : t({ defaultMessage: 'Nearly full', description: 'Status of a mailbox that uses most of the storage it may' })
}

export function sendLimitsText(mailbox: Pick<Mailbox, 'send_per_hour' | 'send_per_day'>): string {
  return t({ defaultMessage: 'Sends up to {hour, number} messages an hour, {day, number} a day' }, { hour: mailbox.send_per_hour, day: mailbox.send_per_day })
}

export function bytesToGb(bytes: number): string {
  return bytes > 0 ? trimNumber(bytes / GB, 3) : ''
}

export type LimitsDraft = { quotaGb: string; perHour: number | null; perDay: number | null }
export type LimitsErrors = { quota?: string; perHour?: string; perDay?: string }

// The fields that changed, or the errors. An empty quota means "no limit", which only admins may choose.
export function limitsChange(
  current: Pick<Mailbox, 'quota_bytes' | 'send_per_hour' | 'send_per_day'>,
  draft: LimitsDraft,
  isAdmin: boolean,
): { change: { quota_bytes?: number; send_per_hour?: number; send_per_day?: number }; errors: LimitsErrors } {
  const errors: LimitsErrors = {}
  const change: { quota_bytes?: number; send_per_hour?: number; send_per_day?: number } = {}
  const text = draft.quotaGb.trim().replace(',', '.')
  if (text === '') {
    if (!isAdmin) errors.quota = t({ defaultMessage: 'Enter the storage in GB.' })
    else if (current.quota_bytes !== 0) change.quota_bytes = 0
  } else {
    const gb = Number(text)
    if (!Number.isFinite(gb) || gb <= 0) errors.quota = t({ defaultMessage: 'Enter a number of GB, for example 2 or 0.5.' })
    else {
      const bytes = Math.round(gb * GB)
      if (bytes !== current.quota_bytes) change.quota_bytes = bytes
    }
  }
  if (draft.perHour === null || !Number.isInteger(draft.perHour) || draft.perHour < 1) {
    errors.perHour = t({ defaultMessage: 'Enter a whole number of at least 1.' })
  } else if (draft.perHour !== current.send_per_hour) change.send_per_hour = draft.perHour
  if (draft.perDay === null || !Number.isInteger(draft.perDay) || draft.perDay < 1) {
    errors.perDay = t({ defaultMessage: 'Enter a whole number of at least 1.' })
  } else if (draft.perDay !== current.send_per_day) change.send_per_day = draft.perDay
  return { change, errors }
}

// ---- addresses ----

const LOCAL_PART = /^[a-z0-9._+-]{1,64}$/

export function validateLocalPart(value: string): string | null {
  const local = value.trim().toLowerCase()
  if (!local) return t({ defaultMessage: 'Enter the part before the @.' })
  if (local.includes('@')) return t({ defaultMessage: 'Enter only the part before the @.' })
  if (local.length > 64) return t({ defaultMessage: 'Use at most 64 characters.' })
  if (!LOCAL_PART.test(local)) return t({ defaultMessage: 'Use letters, digits and . - _ + only, without spaces.' })
  if (local.startsWith('.') || local.endsWith('.') || local.includes('..')) {
    return t({ defaultMessage: "A dot can't come first, last or twice in a row." })
  }
  return null
}

const ADDRESS = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

export const TARGETS_MAX = 50

export const pendingAddress = () => t({ defaultMessage: 'Add the address you started typing, or remove it.' })

// What's wrong with the addresses a forwarding delivers to, or null.
export function checkTargets(targets: readonly string[]): string | null {
  if (targets.length === 0) return t({ defaultMessage: 'Add at least one address to deliver to.' })
  if (targets.length > TARGETS_MAX) return t({ defaultMessage: 'Add at most {TARGETS_MAX} addresses.' }, { TARGETS_MAX })
  return null
}

// The addresses offered while typing where mail goes: every mailbox and every forwarding address (not the
// ones that catch all other addresses of a domain).
export function addressSuggestions(
  mailboxes: readonly Pick<Mailbox, 'address'>[],
  aliases: readonly Pick<MailAlias, 'address' | 'catch_all'>[],
): AddressSuggestion[] {
  return uniqueSuggestions([
    ...mailboxes.map((mailbox) => ({ address: mailbox.address, hint: t({ defaultMessage: 'Mailbox' }) })),
    ...aliases.filter((alias) => !alias.catch_all).map((alias) => ({ address: alias.address, hint: t({ defaultMessage: 'Forwarding' }) })),
  ])
}

// ---- rooms and equipment ----

export const BOOKERS_MAX = 100
export const WINDOW_DAYS_MAX = 730
export const BOOKING_MINUTES_MAX = 366 * 24 * 60
export const CAPACITY_MAX = 100000

// The addresses that may book; none means everyone of the organisation.
export function parseBookers(text: string): { bookers: string[]; error: string | null } {
  const bookers: string[] = []
  for (const part of text.split(/[\s,;]+/)) {
    const value = part.trim().toLowerCase()
    if (!value) continue
    if (!ADDRESS.test(value))
      return {
        bookers,
        error: t({ defaultMessage: '{address} is not an e-mail address.' }, { address: part.trim() }),
      }
    if (!bookers.includes(value)) bookers.push(value)
  }
  if (bookers.length > BOOKERS_MAX) return { bookers, error: t({ defaultMessage: 'Enter at most {BOOKERS_MAX} addresses.' }, { BOOKERS_MAX }) }
  return { bookers, error: null }
}

export type BookingNumbers = {
  windowDays: number | null
  maxMinutes: number | null
  maxBookedMinutes: number | null
  capacity: number | null
}
export type BookingErrors = { windowDays?: string; maxMinutes?: string; maxBookedMinutes?: string; capacity?: string }

function between(v: number | null, low: number, high: number): boolean {
  return v !== null && Number.isInteger(v) && v >= low && v <= high
}

export function validateBookingNumbers(n: BookingNumbers): BookingErrors {
  const errors: BookingErrors = {}
  if (!between(n.windowDays, 1, WINDOW_DAYS_MAX)) errors.windowDays = t({ defaultMessage: 'Enter a number of days from 1 to {max}.' }, { max: WINDOW_DAYS_MAX })
  if (!between(n.maxMinutes, 1, BOOKING_MINUTES_MAX)) errors.maxMinutes = t({ defaultMessage: 'Enter a number of minutes, at least 1.' })
  if (!between(n.maxBookedMinutes, 1, BOOKING_MINUTES_MAX)) errors.maxBookedMinutes = t({ defaultMessage: 'Enter a number of minutes, at least 1.' })
  if (n.capacity !== null && !between(n.capacity, 0, CAPACITY_MAX))
    errors.capacity = t({ defaultMessage: 'Enter a number of people from 0 to {max}, or leave it empty.' }, { max: CAPACITY_MAX })
  return errors
}

// A duration in minutes in words: 90 is "1 hour 30 minutes".
export function minutesText(minutes: number): string {
  const h = Math.floor(minutes / 60)
  const m = minutes % 60
  const parts: string[] = []
  if (h > 0) parts.push(t({ defaultMessage: '{count, plural, one {# hour} other {# hours}}' }, { count: h }))
  if (m > 0 || h === 0)
    parts.push(t({ defaultMessage: '{count, plural, one {# minute} other {# minutes}}' }, { count: m }))
  return parts.join(' ')
}

// The facts shown for a room or equipment.
export function bookingFacts(mailbox: Pick<Mailbox, 'kind' | 'booking'>): string[] {
  const b = mailbox.booking
  if (mailbox.kind !== 'resource' || !b) return []
  const facts = [
    b.auto === 'manual' ? t({ defaultMessage: 'Bookings wait for approval' }) : t({ defaultMessage: 'Free times are booked at once' }),
    b.bookers.length === 0
      ? t({ defaultMessage: 'Everyone of the organisation may book it' })
      : t({ defaultMessage: 'May be booked by {people}' }, { people: addressList(b.bookers.map((x) => x.address)) }),
    t({ defaultMessage: 'Up to {days} days ahead, at most {length} at a time' }, { days: b.window_days, length: minutesText(b.max_minutes) }),
  ]
  if (b.capacity > 0) facts.push(t({ defaultMessage: '{count, plural, one {For # person} other {For # people}}' }, { count: b.capacity }))
  return facts
}

export function aliasTitle(alias: Pick<MailAlias, 'catch_all' | 'address' | 'domain'>): string {
  return alias.catch_all ? t({ defaultMessage: 'All other addresses @{domain}' }, { domain: alias.domain }) : alias.address
}

// Catch-all last, the rest by address.
export function sortAliases<T extends Pick<MailAlias, 'catch_all' | 'address'>>(aliases: T[]): T[] {
  return [...aliases].sort((a, b) =>
    a.catch_all !== b.catch_all ? (a.catch_all ? 1 : -1) : a.address.localeCompare(b.address),
  )
}

// ---- settings for mail programs ----

// copy: what the Copy button copies, for screen readers ("the server name").
export type ClientRow = { label: string; value: string; copy?: string }

// address: the mailbox the settings are for; without it they describe any mailbox.
export function clientRows(client: MailClientSettings, address?: string): ClientRow[] {
  const userName =
    client.user_name_is_address && address
      ? { label: t({ defaultMessage: 'User name' }), value: address, copy: t({ defaultMessage: 'the user name', description: 'Hidden words after Copy' }) }
      : { label: t({ defaultMessage: 'User name' }), value: client.user_name_is_address ? t({ defaultMessage: 'The full e-mail address' }) : t({ defaultMessage: 'The mailbox name' }) }
  const rows: ClientRow[] = [
    { label: t({ defaultMessage: 'Server (incoming and outgoing)' }), value: client.server, copy: t({ defaultMessage: 'the server name', description: 'Hidden words after Copy' }) },
    userName,
    { label: t({ defaultMessage: 'Password' }), value: t({ defaultMessage: 'The password of the mailbox' }) },
    { label: t({ defaultMessage: 'Incoming mail (IMAP)' }), value: t({ defaultMessage: 'Port {imap_port}, SSL/TLS' }, { imap_port: client.imap_port }) },
    {
      label: t({ defaultMessage: 'Outgoing mail (SMTP)' }),
      value: t({ defaultMessage: 'Port {smtp_port}, SSL/TLS, or port {smtp_starttls_port}, STARTTLS' }, { smtp_port: client.smtp_port, smtp_starttls_port: client.smtp_starttls_port }),
    },
  ]
  if (client.dav_url) {
    rows.push({ label: t({ defaultMessage: 'Calendars and contacts' }), value: client.dav_url, copy: t({ defaultMessage: 'the address for calendars and contacts', description: 'Hidden words after Copy' }) })
  }
  return rows
}

// ---- DNS records ----

const KIND_LABEL = (): Record<string, string> => ({
  mx: t({ defaultMessage: 'Where mail for the domain goes' }),
  spf: t({ defaultMessage: 'Which servers may send for the domain' }),
  dkim: t({ defaultMessage: 'Signature of sent mail' }),
  'mta-sts': t({ defaultMessage: 'Where senders fetch the encryption policy' }),
  'mta-sts-txt': t({ defaultMessage: 'Tells senders the domain wants encrypted delivery' }),
  'tls-rpt': t({ defaultMessage: 'Lets senders report problems with encrypted delivery' }),
  'dkim-next': t({ defaultMessage: 'New signature key for sent mail' }),
  'dkim-old': t({ defaultMessage: 'Previous signature key for sent mail' }),
  dmarc: t({ defaultMessage: 'What receivers do with forged mail' }),
  'srv-submissions': t({ defaultMessage: 'Lets mail programs find the server for sending' }),
  'srv-imaps': t({ defaultMessage: 'Lets mail programs find the server for receiving' }),
  autoconfig: t({ defaultMessage: 'Lets mail programs set themselves up' }),
  autodiscover: t({ defaultMessage: 'Lets Outlook set itself up' }),
  'srv-caldav': t({ defaultMessage: 'Lets calendar programs find the server' }),
  'txt-caldav': t({ defaultMessage: 'Tells calendar programs where calendars start' }),
  'srv-carddav': t({ defaultMessage: 'Lets contacts programs find the server' }),
  'txt-carddav': t({ defaultMessage: 'Tells contacts programs where address books start' }),
  'mail-host-spf': t({ defaultMessage: 'Lets bounces and forwarded mail from the mail server pass' }),
  'mail-host-a': t({ defaultMessage: 'Points the name of the mail server to it' }),
  'mail-host-aaaa': t({ defaultMessage: 'Points the name of the mail server to it' }),
  'client-host': t({ defaultMessage: "Points the domain's own name for mail programs to the server" }),
  'client-host-a': t({ defaultMessage: "Points the domain's own name for mail programs to the server" }),
  'client-host-aaaa': t({ defaultMessage: "Points the domain's own name for mail programs to the server" }),
})

export function recordPurpose(kind: string): string {
  return KIND_LABEL()[kind] ?? t({ defaultMessage: 'Mail record' })
}

const STATUS = (): Record<string, { tone: Tone; label: string }> => ({
  ok: { tone: 'positive', label: t({ defaultMessage: 'Set up' }) },
  missing: { tone: 'warning', label: t({ defaultMessage: 'Missing' }) },
  different: { tone: 'warning', label: t({ defaultMessage: 'Has another value' }) },
  conflict: { tone: 'warning', label: t({ defaultMessage: 'Clashes with an existing record' }) },
  unknown: { tone: 'neutral', label: t({ defaultMessage: "Couldn't check" }) },
})

export function recordStatus(status: string, optional = false): { tone: Tone; label: string } {
  if (optional && (status === 'missing' || status === 'different'))
    return {
      tone: 'neutral',
      label: t({
        defaultMessage: 'Recommended',
        description: 'Status of an optional DNS record',
      }),
    }
  return STATUS()[status] ?? STATUS().unknown
}

// The name as people type it at a DNS provider: "@" for the domain itself.
export function recordName(record: Pick<MailRecord, 'name'>): string {
  return record.name === '' ? '@' : record.name
}

// Records mail needs that aren't set up yet; recommended ones are counted by recommendedOpen.
// How long other servers may keep the value, in words: 3600 is "1 hour".
export function cacheTimeText(seconds: number): string {
  if (!seconds || seconds <= 0)
    return t({
      defaultMessage: 'Default',
      description: 'Cache time of a DNS record',
    })
  if (seconds % 86400 === 0)
    return t({ defaultMessage: '{count, plural, one {# day} other {# days}}' }, { count: seconds / 86400 })
  if (seconds % 3600 === 0)
    return t({ defaultMessage: '{count, plural, one {# hour} other {# hours}}' }, { count: seconds / 3600 })
  if (seconds % 60 === 0)
    return t({ defaultMessage: '{count, plural, one {# minute} other {# minutes}}' }, { count: seconds / 60 })
  return t({ defaultMessage: '{count, plural, one {# second} other {# seconds}}' }, { count: seconds })
}

export function recordsNeedWork(records: Pick<MailRecord, 'status' | 'optional'>[]): number {
  return records.filter((record) => !record.optional && record.status !== 'ok').length
}

// The records that only let mail, calendar and contacts programs set
// themselves up: mail is delivered and accepted without them.
const SETUP_KINDS = new Set([
  'srv-submissions',
  'srv-imaps',
  'autoconfig',
  'autodiscover',
  'client-host',
  'client-host-a',
  'client-host-aaaa',
  'srv-caldav',
  'txt-caldav',
  'srv-carddav',
  'txt-carddav',
])

export function isSetupRecord(record: Pick<MailRecord, 'kind'>): boolean {
  return SETUP_KINDS.has(record.kind)
}

// How far the records for setting up programs are: shown on their group while it is closed.
export function setupProgress(records: Pick<MailRecord, 'status'>[]): { tone: Tone; label: string } {
  const done = records.filter((record) => record.status === 'ok').length
  if (done === records.length) return { tone: 'positive', label: t({ defaultMessage: 'All set up' }) }
  return { tone: 'neutral', label: done === 0 ? 'Recommended' : t({ defaultMessage: '{done} of {count} set up' }, { done, count: records.length }) }
}

export function recommendedOpen(records: Pick<MailRecord, 'status' | 'optional'>[]): number {
  return records.filter((record) => record.optional && record.status !== 'ok').length
}

const HOST = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$/

export function validateMailDomain(value: string): string | null {
  const domain = value.trim().toLowerCase().replace(/\.$/, '')
  if (!domain) return t({ defaultMessage: 'Enter a domain.' })
  if (domain.includes('@')) return t({ defaultMessage: 'Enter only the domain, the part after the @.' })
  if (!HOST.test(domain)) return t({ defaultMessage: 'Enter a domain name like example.com.' })
  return null
}

// ---- sender name, app passwords and organisations ----

export const DISPLAY_NAME_MAX = 64
export const APP_PASSWORD_NAME_MAX = 64
export const ORGANISATION_NAME_MAX = 64

// The sender's name as the server accepts it: one line, at most 64
// characters, none of < > " ; (they would break the sender line). Empty removes it.
export function validateDisplayName(value: string): string | null {
  const name = value.trim()
  if (/[\r\n]/.test(name)) return t({ defaultMessage: 'Use a single line.' })
  if ([...name].length > DISPLAY_NAME_MAX) return t({ defaultMessage: 'Use at most {DISPLAY_NAME_MAX} characters.' }, { DISPLAY_NAME_MAX })
  if (/[<>";]/.test(name)) return t({ defaultMessage: 'Leave out < > " and ;.' })
  return null
}

export function validateAppPasswordName(value: string): string | null {
  const name = value.trim()
  if (!name) return t({ defaultMessage: 'Enter the device or program, for example "Phone".' })
  if ([...name].length > APP_PASSWORD_NAME_MAX) return t({ defaultMessage: 'Use at most {APP_PASSWORD_NAME_MAX} characters.' }, { APP_PASSWORD_NAME_MAX })
  return null
}

export function validateOrganisationName(value: string): string | null {
  const name = value.trim()
  if (!name) return t({ defaultMessage: 'Enter a name, for example the name of the company.' })
  if ([...name].length > ORGANISATION_NAME_MAX) return t({ defaultMessage: 'Use at most {ORGANISATION_NAME_MAX} characters.' }, { ORGANISATION_NAME_MAX })
  return null
}

// "Not used yet" or "Last used 25 Nov 2026, 10:00 from 203.0.113.0/24".
export function appPasswordUse(
  app: { last_used_at: string | null; last_used_network: string },
  formatDateTime: (value: string) => string,
): string {
  if (!app.last_used_at) return t({ defaultMessage: 'Not used yet' })
  const when = formatDateTime(app.last_used_at)
  return app.last_used_network
    ? t({ defaultMessage: 'Last used {when} from {network}' }, { when, network: app.last_used_network })
    : t({ defaultMessage: 'Last used {when}' }, { when })
}

// The sentence about a domain's organisation on its page.
export function organisationSentence(organisation: MailDomain['organisation']): string {
  if (!organisation) return t({ defaultMessage: 'This domain stands alone.' })
  return t({ defaultMessage: 'Part of {name}.' }, { name: organisation.name })
}

export function organisationDomainsText(organisation: MailDomain['organisation']): string {
  if (!organisation) return ''
  if (organisation.domains.length === 0) return t({ defaultMessage: 'No other domains you can see belong to it.' })
  return t({ defaultMessage: 'Together with {domains}.' }, { domains: organisation.domains.join(', ') })
}

// ---- shared mailboxes and who may write to an address ----

export const notInEffect = () => t({ defaultMessage: 'Not in effect: the two mailboxes belong to different organisations now.' })

// Short facts for a mailbox's row: who uses a shared one, what a personal one can use and who it is shared with.
export function accessFacts(mailbox: Pick<Mailbox, 'kind' | 'shared_with' | 'access_to'>): string[] {
  const names = (list: { address: string }[]) => addressList(list.map((entry) => entry.address))
  if (mailbox.kind === 'shared') {
    return [mailbox.shared_with.length === 0 ? t({ defaultMessage: 'Nobody has access yet' }) : t({ defaultMessage: 'Used by {value}' }, { value: names(mailbox.shared_with) })]
  }
  if (mailbox.kind === 'resource') {
    const approvers = mailbox.shared_with.filter((person) => person.rights.includes('write'))
    return [approvers.length === 0 ? t({ defaultMessage: 'Nobody looks after its bookings yet' }) : t({ defaultMessage: 'Bookings looked after by {value}' }, { value: names(approvers) })]
  }
  const facts: string[] = []
  if (mailbox.access_to.length > 0) facts.push(t({ defaultMessage: 'Has access to {value}' }, { value: names(mailbox.access_to) }))
  if (mailbox.shared_with.length > 0) facts.push(t({ defaultMessage: 'Shared with {value}' }, { value: names(mailbox.shared_with) }))
  return facts
}

export const SENDER_POLICIES = (): { value: SenderPolicy; label: string; hint: string }[] => ([
  { value: 'anyone', label: t({ defaultMessage: 'Anyone' }), hint: t({ defaultMessage: 'Also people outside the organisation, for example customers.' }) },
  {
    value: 'organisation',
    label: t({ defaultMessage: 'Only addresses of this organisation' }),
    hint: t({ defaultMessage: 'Mail from anywhere else is turned away.' }),
  },
  {
    value: 'members',
    label: t({ defaultMessage: 'Only its members' }),
    hint: t({ defaultMessage: 'Only the addresses it delivers to, here or outside. Mail from anyone else is turned away.' }),
  },
  {
    value: 'chosen',
    label: t({ defaultMessage: 'Only chosen senders' }),
    hint: t({ defaultMessage: 'Addresses or whole domains you list, also outside the organisation, for example a partner company.' }),
  },
])

export const SENDERS_MAX = 100
// The most moderators a forwarding address has (config.MaxModerators).
export const MODERATORS_MAX = 20

// What's wrong with the chosen senders of a forwarding, or null.
export function checkSenders(senders: readonly string[]): string | null {
  if (senders.length === 0) return t({ defaultMessage: 'Add at least one address or domain that may write.' })
  if (senders.length > SENDERS_MAX) return t({ defaultMessage: 'Add at most {SENDERS_MAX} addresses and domains.' }, { SENDERS_MAX })
  return null
}

// The fact in the list of forwarding; empty for "anyone".
export function senderPolicyText(policy: string): string {
  if (policy === 'organisation') return t({ defaultMessage: 'Only the organisation may write to it' })
  if (policy === 'members') return t({ defaultMessage: 'Only its members may write to it' })
  if (policy === 'chosen') return t({ defaultMessage: 'Only chosen senders may write to it' })
  return ''
}

// ---- out-of-office and forwarding ----

// What can be said here about a mailbox's out-of-office reply. Its text shows only when it was set here;
// what the person wrote stays private.
export function outOfOfficeStatus(
  reply: Pick<MailboxOutOfOffice, 'enabled' | 'on' | 'start' | 'end' | 'set_by' | 'set_at'>,
  formatDay: (day: string) => string,
  formatDateTime: (value: string) => string,
): string {
  if (!reply.enabled) return t({ defaultMessage: 'Off.' })
  const state = reply.on ? t({ defaultMessage: 'On' }) : t({ defaultMessage: 'Turned on, but not answering today' })
  const dates = reply.start || reply.end ? ` (${outOfOfficeDates(reply, formatDay)})` : ''
  const who = reply.set_by
    ? reply.set_at
      ? t({ defaultMessage: 'Set by {who} on {when}.' }, { who: reply.set_by, when: formatDateTime(reply.set_at) })
      : t({ defaultMessage: 'Set by {who}.' }, { who: reply.set_by })
    : t({ defaultMessage: 'Set by the person; its text is private.' })
  return `${state}${dates}. ${who}`
}

function outOfOfficeDates(reply: Pick<MailboxOutOfOffice, 'start' | 'end'>, formatDay: (day: string) => string) {
  if (reply.start && reply.end) return `${formatDay(reply.start)} to ${formatDay(reply.end)}`
  if (reply.start) return `from ${formatDay(reply.start)}`
  return `until ${formatDay(reply.end)}`
}

export function forwardingStatus(
  forwarding: Pick<MailboxForwarding, 'enabled' | 'to' | 'set_by' | 'set_at'>,
  formatDateTime: (value: string) => string,
): string {
  if (!forwarding.enabled) return t({ defaultMessage: 'Off.' })
  if (!forwarding.set_by) return t({ defaultMessage: 'On. Set by the person; the address is private.' })
  const when = forwarding.set_at ? ` on ${formatDateTime(forwarding.set_at)}` : ''
  return t({ defaultMessage: 'On, to {to}. Set by {set_by}{when}.' }, { to: forwarding.to, set_by: forwarding.set_by, when })
}

// Whether a mailbox shows the switch that leaves it out of backups: where the server offers it
// (a place backs up the mail). Older servers don't say, and show none.
export function showsBackupSwitch(mailbox: Pick<Mailbox, 'backup_exclusion_offered'>): boolean {
  return mailbox.backup_exclusion_offered === true
}

// ---- the domain's own name for mail programs ----

// The name suggested when a domain gets its own name for mail programs.
export function suggestedClientHost(domain: string): string {
  return `mail.${domain}`
}

// Checks a typed own name before it is sent: a name below the domain. The server checks the rest.
export function validateClientHost(name: string, domain: string): string | undefined {
  const value = name.trim().toLowerCase().replace(/\.$/, '')
  if (value === '') return t({ defaultMessage: 'Enter a name, for example {value}.' }, { value: suggestedClientHost(domain) })
  if (/\s/.test(value)) return t({ defaultMessage: 'A name has no spaces.' })
  if (value === domain || !value.endsWith(`.${domain}`)) {
    return t({ defaultMessage: 'The name must end in .{domain}, like {value}.' }, { domain, value: suggestedClientHost(domain) })
  }
  return undefined
}

// What the domain's settings say about its own name.
export function clientHostSentence(host: MailDomainClientHost | null | undefined, mailHost: string): string {
  const server = mailHost || t({ defaultMessage: 'the name of the mail server' })
  if (!host) {
    return mailHost
      ? t({ defaultMessage: 'Mail programs connect to {mailHost}, the name of the mail server.' }, { mailHost })
      : t({ defaultMessage: 'Mail programs connect to the name of the mail server.' })
  }
  if (host.in_use) return t({ defaultMessage: 'Mail programs of this domain connect to {name}.' }, { name: host.name })
  return t({ defaultMessage: 'Mail programs keep connecting to {server} until {name} points to this server and is ready for secure connections, usually a few minutes after its record is in place. The record is listed under DNS records.' }, { server, name: host.name })
}

// ---- reports about encrypted delivery ----

const TLS_RESULT_TEXT = (): Record<string, string> => ({
  'starttls-not-supported': t({ defaultMessage: 'The server did not offer encryption' }),
  'certificate-host-mismatch': t({ defaultMessage: 'The certificate was for another name' }),
  'certificate-expired': t({ defaultMessage: 'The certificate had expired' }),
  'certificate-not-trusted': t({ defaultMessage: 'The certificate was not trusted' }),
  'validation-failure': t({ defaultMessage: 'The certificate could not be checked' }),
  'sts-policy-fetch-error': t({ defaultMessage: 'The policy for encrypted delivery could not be fetched' }),
  'sts-policy-invalid': t({ defaultMessage: 'The policy for encrypted delivery was not valid' }),
  'sts-webpki-invalid': t({ defaultMessage: 'The policy for encrypted delivery was served with a certificate that is not trusted' }),
  'tlsa-invalid': t({ defaultMessage: 'The server’s DANE records did not fit' }),
  'dnssec-invalid': t({ defaultMessage: 'The server’s DANE records did not fit' }),
  'dane-required': t({ defaultMessage: 'The server’s DANE records did not fit' }),
})

// What a reported failure means, in words; unknown kinds are shown as the sender named them.
export function tlsResultText(result: string): string {
  return TLS_RESULT_TEXT()[result] ?? t({ defaultMessage: 'Reported as “{result}”' }, { result })
}

// One line on how deliveries went: nothing reported yet, all encrypted, or how many failed.
export function tlsReportSummary(r: Pick<MailTLSReports, 'days' | 'reports' | 'success' | 'failure'>): {
  tone: Tone
  label: string
  text: string
} {
  if (r.reports === 0) {
    return { tone: 'neutral', label: t({ defaultMessage: 'No reports' }), text: t({ defaultMessage: 'No reports from other servers in the last {days} days.' }, { days: r.days }) }
  }
  const total = r.success + r.failure
  const reports = t({ defaultMessage: '{count, plural, one {# report} other {# reports}}' }, { count: r.reports })
  if (r.failure === 0) {
    return {
      tone: 'positive',
      label: t({ defaultMessage: 'Encrypted' }),
      text: t(
        {
          defaultMessage: 'All {total, number} connections were encrypted ({reports} in the last {days} days).',
        },
        { total, reports, days: r.days },
      ),
    }
  }
  return {
    tone: 'warning',
    label: t({ defaultMessage: 'Problems' }),
    text: t(
      {
        defaultMessage:
          '{failed, number} of {total, number} connections could not be encrypted ({reports} in the last {days} days).',
      },
      { failed: r.failure, total, reports, days: r.days },
    ),
  }
}

// ---- the deliverability check ----

const CHECK_LABEL = (): Record<string, string> => ({
  spf: t({ defaultMessage: 'Sent from a server the domain allows' }),
  dkim: t({ defaultMessage: 'Signature of the message' }),
  dmarc: t({ defaultMessage: "Follows the domain's rules against forged mail" }),
  iprev: t({ defaultMessage: 'Name of the sending server' }),
  helo: t({ defaultMessage: 'Name the sending server introduced itself with' }),
  rdns: t({ defaultMessage: 'Name of the sending server' }),
  spamassassin: t({ defaultMessage: 'Spam filter' }),
})

// checkLabel says what a check of the checking service's answer looks at; unknown ones keep their name.
export function checkLabel(name: string): string {
  return CHECK_LABEL()[name] ?? name
}

// checkOutcome is the badge of one result.
export function checkOutcome(result: MailCheckResult): { tone: Tone; label: string } {
  if (result.name === 'spamassassin') {
    if (result.state === 'ok') return { tone: 'positive', label: t({ defaultMessage: 'Not spam' }) }
    if (result.state === 'error') return { tone: 'warning', label: t({ defaultMessage: 'Looks like spam' }) }
  }
  switch (result.state) {
    case 'ok':
      return { tone: 'positive', label: t({ defaultMessage: 'Passed' }) }
    case 'warning':
      return { tone: 'warning', label: t({ defaultMessage: 'Check this' }) }
    case 'error':
      return { tone: 'warning', label: t({ defaultMessage: 'Failed' }) }
  }
  return { tone: 'neutral', label: result.result }
}

// deliverabilitySummary sums up the last check of a domain.
export function deliverabilitySummary(d: Pick<MailDeliverability, 'domain' | 'state' | 'results'>): {
  tone: Tone
  label: string
  text: string
} {
  switch (d.state) {
    case 'none':
      return { tone: 'neutral', label: t({ defaultMessage: 'Not checked' }), text: t({ defaultMessage: 'No test message has been sent yet.' }) }
    case 'waiting':
      return { tone: 'neutral', label: t({ defaultMessage: 'Waiting' }), text: t({ defaultMessage: 'Waiting for the answer. It usually comes within a few minutes.' }) }
    case 'no_answer':
      return {
        tone: 'warning',
        label: t({ defaultMessage: 'No answer' }),
        text: t({ defaultMessage: 'No answer came within 15 minutes. The checking service may be slow, or the test message did not reach it. Send another.' }),
      }
  }
  const failed = d.results.filter((r) => r.state === 'error' || r.state === 'warning')
  if (d.results.length === 0) {
    return { tone: 'neutral', label: t({ defaultMessage: 'Answered' }), text: t({ defaultMessage: 'The answer lists no results; its text is below.' }) }
  }
  if (failed.length === 0) {
    return { tone: 'positive', label: t({ defaultMessage: 'Passed' }), text: t({ defaultMessage: 'Receivers can tell that mail from {domain} is genuine.' }, { domain: d.domain }) }
  }
  return {
    tone: 'warning',
    label: t({ defaultMessage: 'Problems' }),
    text: t(
      { defaultMessage: '{count, plural, one {One check} other {# checks}} did not pass: receivers may put mail from {domain} in spam or refuse it.' },
      { count: failed.length, domain: d.domain },
    ),
  }
}

// Shared texts of the mailbox and organisation pages.
export const displayNameHint = () =>
  t({
    defaultMessage: 'Shown as the sender’s name next to the address, for example “Anna Muster”.',
  })
export const boundaryText = () =>
  t({
    defaultMessage:
      'Mailboxes can only share mail, calendars and contacts with mailboxes of the same organisation. Group domains that belong to one company.',
  })

import { currentIntl, t } from '../../shared/i18n/index.ts'
import type { Activity } from './types.ts'

export const LIMITS = [50, 100, 200] as const

export function nextLimit(limit: number): number | null {
  return LIMITS.find((candidate) => candidate > limit) ?? null
}

type Entry = Pick<Activity, 'actor' | 'action' | 'target'>

function about(target: string, withTarget: (target: string) => string, without: string): string {
  return target ? withTarget(target) : without
}

export function describeActor(actor: string): string {
  return actor || t({ defaultMessage: 'Someone', description: 'Who did something, when unknown' })
}

function formatMiB(mib: number): string {
  if (mib >= 1024) {
    return t({ defaultMessage: '{value} GB' }, { value: (mib / 1024).toLocaleString(currentIntl().locale, { maximumFractionDigits: 1 }) })
  }
  return t({ defaultMessage: '{value} MB' }, { value: String(mib) })
}

const KIND_PREFIX = (): [string, string][] => [
  ['shared; ', t({ defaultMessage: 'Shared mailbox' })],
  ['a room or equipment; ', t({ defaultMessage: 'Room or equipment' })],
]

// "quota 5120 MiB, 100 messages per hour, 500 per day" from OwnMail; a new mailbox that isn't personal
// starts with "shared; " or "a room or equipment; ".
function describeMailLimits(detail: string): string {
  const kind = KIND_PREFIX().find(([prefix]) => detail.startsWith(prefix))
  const rest = kind ? detail.slice(kind[0].length) : detail
  const match = /^(?:quota (\d+) MiB|no quota), (\d+) messages per hour, (\d+) per day$/.exec(rest)
  const limits = match
    ? [
        match[1]
          ? t({ defaultMessage: 'Storage {size}' }, { size: formatMiB(Number(match[1])) })
          : t({ defaultMessage: 'No storage limit' }),
        t({ defaultMessage: '{count, number} messages an hour' }, { count: Number(match[2]) }),
        t({ defaultMessage: '{count, number} a day', description: 'Messages a mailbox may send' }, { count: Number(match[3]) }),
      ].join(' · ')
    : rest
  return kind ? `${kind[1]} · ${limits}` : limits
}

// "now shared: its password and app passwords were removed …" or "now personal, with a new password".
function describeKind(detail: string): string {
  const match = /^now (shared|a room or equipment|personal)(?::|,)? ?(.*)$/.exec(detail)
  if (!match) return capitalize(detail)
  const kind =
    match[1] === 'shared'
      ? t({ defaultMessage: 'Now a shared mailbox' })
      : match[1] === 'personal'
        ? t({ defaultMessage: 'Now a personal mailbox' })
        : t({ defaultMessage: 'Now a room or equipment' })
  return match[2] ? `${kind} · ${capitalize(match[2])}` : kind
}

// "room, bookings are accepted at once; everyone of the organisation may book; up to 365 days ahead, …".
function describeBooking(detail: string): string {
  return detail
    .split('; ')
    .flatMap((part) => {
      const typed = /^(room|equipment), (.*)$/.exec(part)
      return typed ? [typed[1] === 'room' ? t({ defaultMessage: 'Room' }) : t({ defaultMessage: 'Equipment' }), typed[2]] : [part]
    })
    .map(capitalize)
    .join(' · ')
}

// "on from 2026-12-01 to -" or "off", maybe with "; filters written in a mail program replaced".
function describeOutOfOffice(detail: string): string {
  const [main, ...rest] = detail.split('; ')
  const dates = /^on from (\S+) to (\S+)$/.exec(main)
  let text = main === 'off' ? off() : main === 'on' ? on() : capitalize(main)
  if (dates) {
    const from = dates[1] === '-' ? '' : dates[1]
    const to = dates[2] === '-' ? '' : dates[2]
    text = from
      ? to
        ? t({ defaultMessage: 'On from {from} until {to}' }, { from, to })
        : t({ defaultMessage: 'On from {from}' }, { from })
      : to
        ? t({ defaultMessage: 'On until {to}' }, { to })
        : on()
  }
  return [text, ...rest.map(capitalize)].join(' · ')
}

// "to a@x.org, keeping a copy" or "off", maybe with "; filters written in a mail program replaced".
function describeForwarding(detail: string): string {
  const [main, ...rest] = detail.split('; ')
  const copy = main.endsWith(', keeping a copy')
  const to = /^to (.+?)(?:, keeping a copy)?$/.exec(main)
  const text =
    main === 'off'
      ? off()
      : [to ? t({ defaultMessage: 'To {targets}' }, { targets: to[1] }) : capitalize(main), copy ? t({ defaultMessage: 'A copy stays in the mailbox' }) : '']
          .filter(Boolean)
          .join(' · ')
  return [text, ...rest.map(capitalize)].join(' · ')
}

// "a message to a@x was not forwarded to b@y: <reason>" from the mail service.
function describeNotForwarded(detail: string): string {
  const match = /^a (message|delivery report) (?:to|for) \S+ was not (?:forwarded to (.+?)|passed on): (.+)$/.exec(detail)
  if (!match) return detail
  const reason = match[3]
  let why = reason.charAt(0).toUpperCase() + reason.slice(1)
  const limit = /^the domain (\S+) reached its limit of (\d+) messages per hour$/.exec(reason)
  if (limit) {
    why = t({ defaultMessage: '{domain} reached its limit of {count, number} messages an hour' }, { domain: limit[1], count: Number(limit[2]) })
  } else if (/spam|junk|score|dmarc/i.test(reason)) {
    why = t({ defaultMessage: 'It looked like spam' })
  } else if (reason === 'forwarding is not available') {
    why = t({ defaultMessage: "Forwarding isn't available on this server" })
  }
  return `${match[2] ? t({ defaultMessage: 'To {targets}' }, { targets: match[2] }) : t({ defaultMessage: 'Delivery report' })} · ${why}`
}

// "import 3 from me@x.org at imap.x.org (continued)" from OwnMail, or
// "import 3 from old.mbox: 5 copied, 1 already there, 0 failed: reason"
// from the mail service.
function describeImport(detail: string): string {
  const match = /^import \d+ from (?:file (.+?)|(.+?)(?: at (\S+))?)( \(continued\))?(?:: (\d+) copied, (\d+) already there, (\d+) failed(?:: (.+))?)?$/.exec(
    detail,
  )
  if (!match) return detail
  const [, file, user, host, continued, copied, there, failed, reason] = match
  const parts = [
    file
      ? t({ defaultMessage: 'From the file {file}' }, { file })
      : host
        ? t({ defaultMessage: 'From {user} on {host}' }, { user, host })
        : t({ defaultMessage: 'From {source}' }, { source: user }),
  ]
  if (continued) parts.push(t({ defaultMessage: 'Continued' }))
  if (copied !== undefined) {
    parts.push(t({ defaultMessage: '{count, number} copied' }, { count: Number(copied) }))
    if (there !== '0') parts.push(t({ defaultMessage: '{count, number} already there' }, { count: Number(there) }))
    if (failed !== '0') parts.push(t({ defaultMessage: '{count, number} not copied' }, { count: Number(failed) }))
  }
  if (reason) parts.push(reason.charAt(0).toUpperCase() + reason.slice(1))
  return parts.join(' · ')
}

const on = () => t({ defaultMessage: 'On' })
const off = () => t({ defaultMessage: 'Off' })

function capitalize(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1)
}

// "stands alone" or "into Acme with a.org, b.org (domains of different owners)" from OwnMail.
function describeDomainOrganisation(detail: string): string {
  if (detail === 'stands alone') return t({ defaultMessage: 'Stands alone' })
  const match = /^into (.+?)(?: with (.+?))?( \(domains of different owners\))?$/.exec(detail)
  if (!match) return capitalize(detail)
  const parts = [t({ defaultMessage: 'Now part of {name}' }, { name: match[1] })]
  if (match[2]) parts.push(t({ defaultMessage: 'Together with {domains}' }, { domains: match[2] }))
  if (match[3]) parts.push(t({ defaultMessage: 'Domains of different owners' }))
  return parts.join(' · ')
}

// A change the mailbox reported may end with "(not taken: <why>)": the
// panel changed the same thing at the same time and its change won.
function describeMailboxReport(detail: string, describe: (main: string) => string): string {
  const match = /^(.*?)\s*\(not taken: (.+)\)$/.exec(detail)
  const main = describe(match ? match[1] : detail)
  if (!match) return main
  const why =
    match[2] === 'changed in the panel at the same time'
      ? t({ defaultMessage: 'it was changed here at the same time' })
      : match[2]
  const notTaken = t({ defaultMessage: 'Not taken: {why}' }, { why })
  return main ? `${main} · ${notTaken}` : notTaken
}

// "now Anna Muster" or "removed".
function describeDisplayName(main: string): string {
  if (main === 'removed') return t({ defaultMessage: 'Removed' })
  const now = /^now (.+)$/.exec(main)
  return now ? t({ defaultMessage: 'Now {name}' }, { name: now[1] }) : main
}

function describeAppPasswordsOnly(main: string): string {
  if (main === 'on') return t({ defaultMessage: 'Only app passwords work in mail programs' })
  if (main === 'off') return t({ defaultMessage: 'The mailbox password works in mail programs again' })
  return main
}

// "read access, expires after 30 days" or "write access, never expires" from OwnMail, maybe with
// ", may forward mail to outside addresses".
function describeToken(detail: string): string {
  const match = /^(read|write) access, (?:expires after (.+?)|never expires)(, may forward mail to outside addresses)?$/.exec(detail)
  if (!match) return capitalize(detail)
  const access = match[1] === 'read' ? t({ defaultMessage: 'Read only' }) : t({ defaultMessage: 'Read and change' })
  const days = match[2] ? /^(\d+) days?$/.exec(match[2]) : null
  const expiry = !match[2]
    ? t({ defaultMessage: 'Never expires' })
    : days
      ? t({ defaultMessage: 'Stops working after {count, plural, one {# day} other {# days}}' }, { count: Number(days[1]) })
      : t({ defaultMessage: 'Stops working after {time}' }, { time: match[2] })
  const outside = match[3] ? ` · ${t({ defaultMessage: 'May forward mail to outside addresses' })}` : ''
  return `${access} · ${expiry}${outside}`
}

// "2 mailboxes, 3 aliases" from OwnMail.
function describeDomainDelete(detail: string): string {
  const match = /^(\d+) mailboxe?s?, (\d+) aliase?s?$/.exec(detail)
  if (!match) return detail
  return [
    t({ defaultMessage: '{count, plural, one {# mailbox} other {# mailboxes}}' }, { count: Number(match[1]) }),
    t({ defaultMessage: '{count, plural, one {# forwarding address} other {# forwarding addresses}}' }, { count: Number(match[2]) }),
  ].join(', ')
}

// "was a@x.org; to b@y.org, c@z.org; only the organisation may write to it; hidden from the address book".
function describeAlias(detail: string): string {
  return detail
    .split('; ')
    .map((part) => {
      const was = /^was (.+)$/.exec(part)
      if (was) return t({ defaultMessage: 'Was {address}' }, { address: mailAddress(was[1]) })
      const to = /^to (.+)$/.exec(part)
      if (to) return t({ defaultMessage: 'To {targets}' }, { targets: to[1] })
      if (part === 'only the organisation may write to it') return t({ defaultMessage: 'Only the organisation may write to it' })
      if (part === 'only its members may write to it') return t({ defaultMessage: 'Only its members may write to it' })
      if (part === 'hidden from the address book') return t({ defaultMessage: 'Hidden from the address book' })
      return capitalize(part)
    })
    .join(' · ')
}

export function describeDetail({ action, detail }: Pick<Activity, 'action' | 'detail'>): string {
  if (!detail) return ''
  switch (action) {
    case 'setup':
    case 'session.create':
      return ''
    case 'settings.update':
    case 'settings.updates':
      return detail.split('; ').map(capitalize).join(' · ')
    case 'update.start':
      return capitalize(detail)
    case 'token.create':
      return describeToken(detail)
    case 'mail.domain.enable':
      return ''
    case 'mail.domain.activate': {
      const match = /^MX points to (\S+)$/.exec(detail)
      return match ? t({ defaultMessage: 'Its mail records point to {host}' }, { host: match[1] }) : detail
    }
    case 'mail.domain.delete':
      return describeDomainDelete(detail)
    case 'mail.domain.relay': {
      if (detail === 'removed') return t({ defaultMessage: 'Goes out like the mail of the other domains again' })
      const match = /^(\S+) as (.+)$/.exec(detail)
      return match ? t({ defaultMessage: 'Through {relay} as {user}' }, { relay: match[1], user: match[2] }) : t({ defaultMessage: 'Through {relay}' }, { relay: detail })
    }
    case 'mail.mailbox.create':
    case 'mail.mailbox.limits':
      return describeMailLimits(detail)
    case 'mail.mailbox.kind':
      return describeKind(detail)
    case 'mail.mailbox.booking':
      return describeBooking(detail)
    case 'mail.mailbox.out-of-office':
      return describeOutOfOffice(detail)
    case 'mail.mailbox.forwarding':
      return describeForwarding(detail)
    case 'mail.mailbox.may-forward':
    case 'mail.mailbox.may-use-ai':
    case 'mail.domain.may-use-ai':
    case 'mail.domain.signature':
    case 'mail.domain.plus-addressing':
    case 'mail.mailbox.keep-sent-copy':
    case 'admin.notices':
      return detail === 'allowed' || detail === 'on' ? on() : detail === 'turned off' || detail === 'off' ? off() : capitalize(detail)
    case 'mail.mailbox.grant':
    case 'mail.mailbox.grant-change':
      return detail.replace(/^(\S+): (.*)$/, (_, who: string, rights: string) => `${who} · ${capitalize(rights)}`)
    case 'mail.mailbox.grant-remove':
      return t({ defaultMessage: 'Taken from {address}' }, { address: detail })
    case 'mail.blocklist.refused':
      return t({ defaultMessage: 'Incoming mail is not checked against it until it answers again. See how the mail server is doing under Server status.' })
    case 'mail.delivery.not-forwarded':
      return describeNotForwarded(detail)
    case 'mail.mailbox.import-started':
    case 'mail.mailbox.import-cancelled':
    case 'mail.mailbox.import-finished':
    case 'mail.mailbox.import-failed':
    case 'mail.mailbox.import-paused':
    case 'mail.mailbox.import-interrupted':
      return describeImport(detail)
    case 'mail.alias.create':
    case 'mail.alias.update':
    case 'mail.alias.delete':
      return describeAlias(detail)
    case 'mail.organisation.rename':
    case 'mail.organisation.delete':
      return capitalize(detail)
    case 'mail.domain.organisation':
      return describeDomainOrganisation(detail)
    case 'mail.mailbox.display-name':
    case 'mail.mailbox.display-name-changed':
      return describeMailboxReport(detail, describeDisplayName)
    case 'mail.mailbox.app-passwords-only':
      return describeMailboxReport(detail, describeAppPasswordsOnly)
    case 'mail.mailbox.password-changed':
    case 'mail.mailbox.app-password-created':
    case 'mail.mailbox.sending-key-created':
    case 'mail.mailbox.app-password-revoked':
      return describeMailboxReport(detail, (main) => main)
    case 'mail.mailbox.mcp-granted':
    case 'mail.mailbox.mcp-revoked':
      return capitalize(detail)
    default:
      return detail
  }
}

// A change the mailbox made itself has the mailbox's address as actor and target.
function bySelf(actor: string, target: string): boolean {
  return actor !== '' && actor === target
}

// "*@example.com" is the forwarding of every other address.
function mailAddress(target: string): string {
  return target.startsWith('*@') ? `${t({ defaultMessage: 'all other addresses', description: 'Before @domain' })} @${target.slice(2)}` : target
}

export function describeActivity({ actor, action, target }: Entry): string {
  const who = describeActor(actor)
  switch (action) {
    case 'setup':
      return t({ defaultMessage: '{who} set up the mail server' }, { who })
    case 'session.create':
      return t({ defaultMessage: '{who} signed in' }, { who })
    case 'admin.create':
      return about(target, (x) => t({ defaultMessage: '{who} added the administrator {target}' }, { who, target: x }), t({ defaultMessage: '{who} added an administrator' }, { who }))
    case 'admin.delete':
      return about(target, (x) => t({ defaultMessage: '{who} removed the administrator {target}' }, { who, target: x }), t({ defaultMessage: '{who} removed an administrator' }, { who }))
    case 'token.create':
      return about(target, (x) => t({ defaultMessage: '{who} added the access token {target}' }, { who, target: x }), t({ defaultMessage: '{who} added an access token' }, { who }))
    case 'token.delete':
      return about(target, (x) => t({ defaultMessage: '{who} deleted the access token {target}' }, { who, target: x }), t({ defaultMessage: '{who} deleted an access token' }, { who }))
    case 'admin.password':
      return t({ defaultMessage: '{who} changed their password' }, { who })
    case 'admin.password-reset':
      return about(target, (x) => t({ defaultMessage: 'A new password was set for {target} on the server' }, { target: x }), t({ defaultMessage: 'A new password was set on the server' }))
    case 'admin.two-factor-on':
      return t({ defaultMessage: '{who} turned on two-factor sign-in' }, { who })
    case 'admin.two-factor-off':
      return t({ defaultMessage: '{who} turned off two-factor sign-in' }, { who })
    case 'admin.backup-codes':
      return t({ defaultMessage: '{who} made new backup codes for two-factor sign-in' }, { who })
    case 'admin.notices':
      return t({ defaultMessage: '{who} changed whether they get mails about problems' }, { who })
    case 'settings.update':
      return t({ defaultMessage: '{who} changed the settings' }, { who })
    case 'settings.updates':
      return t({ defaultMessage: '{who} changed how the server updates' }, { who })
    case 'update.start':
      return about(target, (x) => t({ defaultMessage: '{who} started the update to version {target}' }, { who, target: x }), t({ defaultMessage: '{who} started an update' }, { who }))
    case 'mail.domain.enable':
      return about(target, (x) => t({ defaultMessage: '{who} added the domain {target}' }, { who, target: x }), t({ defaultMessage: '{who} added a domain' }, { who }))
    case 'mail.domain.activate':
      return about(target, (x) => t({ defaultMessage: '{target} started receiving mail here' }, { target: x }), t({ defaultMessage: 'A domain started receiving mail here' }))
    case 'mail.domain.delete':
      return about(target, (x) => t({ defaultMessage: '{who} deleted the domain {target}' }, { who, target: x }), t({ defaultMessage: '{who} deleted a domain' }, { who }))
    case 'mail.domain.activate-manually':
      return about(target, (x) => t({ defaultMessage: '{who} let {target} receive mail here without waiting for its records' }, { who, target: x }), t({ defaultMessage: '{who} let a domain receive mail here without waiting for its records' }, { who }))
    case 'mail.domain.may-use-ai':
      return about(target, (x) => t({ defaultMessage: '{who} changed whether connected programs may use the mailboxes of {target}' }, { who, target: x }), t({ defaultMessage: '{who} changed whether connected programs may use the mailboxes of a domain' }, { who }))
    case 'mail.domain.signature':
      return about(target, (x) => t({ defaultMessage: '{who} changed whether signatures are added to mail from {target}' }, { who, target: x }), t({ defaultMessage: "{who} changed whether signatures are added to a domain's mail" }, { who }))
    case 'mail.domain.relay':
      return about(target, (x) => t({ defaultMessage: '{who} changed the server mail from {target} goes out through' }, { who, target: x }), t({ defaultMessage: "{who} changed the server a domain's mail goes out through" }, { who }))
    case 'mail.domain.plus-addressing':
      return about(target, (x) => t({ defaultMessage: '{who} changed whether {target} takes addresses with a tag' }, { who, target: x }), t({ defaultMessage: '{who} changed whether a domain takes addresses with a tag' }, { who }))
    case 'mail.mailbox.kind':
      return about(target, (x) => t({ defaultMessage: '{who} changed what kind of mailbox {target} is' }, { who, target: x }), t({ defaultMessage: '{who} changed what kind of mailbox a mailbox is' }, { who }))
    case 'mail.mailbox.booking':
      return about(target, (x) => t({ defaultMessage: '{who} changed the booking rules of {target}' }, { who, target: x }), t({ defaultMessage: '{who} changed the booking rules of a room or equipment' }, { who }))
    case 'mail.mailbox.out-of-office':
      return about(target, (x) => t({ defaultMessage: '{who} changed the out-of-office reply of {target}' }, { who, target: x }), t({ defaultMessage: '{who} changed an out-of-office reply' }, { who }))
    case 'mail.mailbox.forwarding':
      return about(target, (x) => t({ defaultMessage: '{who} changed the forwarding of {target}' }, { who, target: x }), t({ defaultMessage: '{who} changed the forwarding of a mailbox' }, { who }))
    case 'mail.mailbox.may-forward':
      return about(target, (x) => t({ defaultMessage: '{who} changed whether the filters of {target} may forward mail' }, { who, target: x }), t({ defaultMessage: "{who} changed whether a mailbox's filters may forward mail" }, { who }))
    case 'mail.mailbox.may-use-ai':
      return about(target, (x) => t({ defaultMessage: '{who} changed whether connected programs may use {target}' }, { who, target: x }), t({ defaultMessage: '{who} changed whether connected programs may use a mailbox' }, { who }))
    case 'mail.mailbox.keep-sent-copy':
      return about(target, (x) => t({ defaultMessage: '{who} changed whether {target} keeps copies of the mail sent for it' }, { who, target: x }), t({ defaultMessage: '{who} changed whether a shared mailbox keeps copies of sent mail' }, { who }))
    case 'mail.mailbox.grant':
      return about(target, (x) => t({ defaultMessage: '{who} gave access to {target}' }, { who, target: x }), t({ defaultMessage: '{who} gave access to a mailbox' }, { who }))
    case 'mail.mailbox.grant-change':
      return about(target, (x) => t({ defaultMessage: "{who} changed someone's access to {target}" }, { who, target: x }), t({ defaultMessage: "{who} changed someone's access to a mailbox" }, { who }))
    case 'mail.mailbox.grant-remove':
      return about(target, (x) => t({ defaultMessage: "{who} took away someone's access to {target}" }, { who, target: x }), t({ defaultMessage: "{who} took away someone's access to a mailbox" }, { who }))
    case 'mail.mailbox.create':
      return about(target, (x) => t({ defaultMessage: '{who} created the mailbox {target}' }, { who, target: x }), t({ defaultMessage: '{who} created a mailbox' }, { who }))
    case 'mail.mailbox.password':
      return about(target, (x) => t({ defaultMessage: '{who} changed the password of {target}' }, { who, target: x }), t({ defaultMessage: '{who} changed the password of a mailbox' }, { who }))
    case 'mail.mailbox.limits':
      return about(target, (x) => t({ defaultMessage: '{who} changed the limits of {target}' }, { who, target: x }), t({ defaultMessage: '{who} changed the limits of a mailbox' }, { who }))
    case 'mail.mailbox.delete':
      return about(target, (x) => t({ defaultMessage: '{who} deleted the mailbox {target}' }, { who, target: x }), t({ defaultMessage: '{who} deleted a mailbox' }, { who }))
    case 'mail.mailbox.unblock':
      return about(target, (x) => t({ defaultMessage: '{who} let {target} send again' }, { who, target: x }), t({ defaultMessage: '{who} let a mailbox send again' }, { who }))
    case 'mail.mailbox.two-factor-reset':
      return about(target, (x) => t({ defaultMessage: '{who} turned off two-factor sign-in for {target}' }, { who, target: x }), t({ defaultMessage: '{who} turned off two-factor sign-in for a mailbox' }, { who }))
    case 'mail.mailbox.import-started':
      return about(target, (x) => t({ defaultMessage: '{who} started importing mail into {target}' }, { who, target: x }), t({ defaultMessage: '{who} started importing mail' }, { who }))
    case 'mail.mailbox.import-cancelled':
      return about(target, (x) => t({ defaultMessage: '{who} cancelled an import into {target}' }, { who, target: x }), t({ defaultMessage: '{who} cancelled an import' }, { who }))
    case 'mail.mailbox.exported':
      return about(target, (x) => t({ defaultMessage: '{who} downloaded all mail of {target}' }, { who, target: x }), t({ defaultMessage: '{who} downloaded all mail of a mailbox' }, { who }))
    case 'mail.mailbox.import-finished':
      return about(target, (x) => t({ defaultMessage: 'Importing mail into {target} finished' }, { target: x }), t({ defaultMessage: 'Importing mail finished' }))
    case 'mail.mailbox.import-failed':
      return about(target, (x) => t({ defaultMessage: 'Importing mail into {target} failed' }, { target: x }), t({ defaultMessage: 'Importing mail failed' }))
    case 'mail.mailbox.import-paused':
      return about(
        target,
        (x) => t({ defaultMessage: 'Importing mail into {target} paused until the other server allows more downloads' }, { target: x }),
        t({ defaultMessage: 'Importing mail paused until the other server allows more downloads' })
      )
    case 'mail.mailbox.import-interrupted':
      return about(
        target,
        (x) => t({ defaultMessage: 'Importing mail into {target} was interrupted by a restart' }, { target: x }),
        t({ defaultMessage: 'Importing mail was interrupted by a restart' })
      )
    case 'mail.alias.create':
      return about(target, (x) => t({ defaultMessage: '{who} added forwarding for {target}' }, { who, target: mailAddress(x) }), t({ defaultMessage: '{who} added forwarding' }, { who }))
    case 'mail.alias.update':
      return about(target, (x) => t({ defaultMessage: '{who} changed the forwarding of {target}' }, { who, target: mailAddress(x) }), t({ defaultMessage: '{who} changed forwarding' }, { who }))
    case 'mail.alias.delete':
      return about(target, (x) => t({ defaultMessage: '{who} deleted the forwarding of {target}' }, { who, target: mailAddress(x) }), t({ defaultMessage: '{who} deleted forwarding' }, { who }))
    case 'mail.mailbox.blocked':
      return about(target, (x) => t({ defaultMessage: 'The mail server stopped {target} from sending' }, { target: x }), t({ defaultMessage: 'The mail server stopped a mailbox from sending' }))
    case 'mail.mailbox.sign-in-failures':
      return about(target, (x) => t({ defaultMessage: 'Many failed sign-ins to {target}' }, { target: x }), t({ defaultMessage: 'Many failed sign-ins to a mailbox' }))
    case 'mail.mailbox.send-limit':
      return about(target, (x) => t({ defaultMessage: '{target} reached its sending limit' }, { target: x }), t({ defaultMessage: 'A mailbox reached its sending limit' }))
    case 'mail.delivery.bounced':
      return about(target, (x) => t({ defaultMessage: 'Mail from {target} could not be delivered' }, { target: x }), t({ defaultMessage: 'Mail could not be delivered' }))
    case 'mail.listener.failed':
      return t({ defaultMessage: 'Part of the mail server stopped accepting connections' })
    case 'mail.blocklist.refused':
      return about(
        target,
        (x) => t({ defaultMessage: 'The list of spam senders {target} stopped answering this server' }, { target: x }),
        t({ defaultMessage: 'A list of spam senders stopped answering this server' })
      )
    case 'mail.delivery.not-forwarded':
      return about(target, (x) => t({ defaultMessage: 'Mail to {target} was not forwarded' }, { target: mailAddress(x) }), t({ defaultMessage: 'Mail was not forwarded' }))
    case 'mail.organisation.create':
      return about(target, (x) => t({ defaultMessage: '{who} created the organisation {target}' }, { who, target: x }), t({ defaultMessage: '{who} created an organisation' }, { who }))
    case 'mail.organisation.rename':
      return about(target, (x) => t({ defaultMessage: '{who} renamed an organisation to {target}' }, { who, target: x }), t({ defaultMessage: '{who} renamed an organisation' }, { who }))
    case 'mail.organisation.delete':
      return about(target, (x) => t({ defaultMessage: '{who} deleted the organisation {target}' }, { who, target: x }), t({ defaultMessage: '{who} deleted an organisation' }, { who }))
    case 'mail.domain.organisation':
      return about(target, (x) => t({ defaultMessage: '{who} changed the organisation of {target}' }, { who, target: x }), t({ defaultMessage: '{who} changed the organisation of a domain' }, { who }))
    case 'mail.mailbox.display-name':
      return about(target, (x) => t({ defaultMessage: '{who} changed the display name of {target}' }, { who, target: x }), t({ defaultMessage: '{who} changed the display name of a mailbox' }, { who }))
    case 'mail.mailbox.app-password-create':
      return about(target, (x) => t({ defaultMessage: '{who} created an app password for {target}' }, { who, target: x }), t({ defaultMessage: '{who} created an app password' }, { who }))
    case 'mail.mailbox.app-password-revoke':
      return about(target, (x) => t({ defaultMessage: '{who} deleted an app password of {target}' }, { who, target: x }), t({ defaultMessage: '{who} deleted an app password' }, { who }))
    case 'mail.mailbox.sending-key-create':
      return about(target, (x) => t({ defaultMessage: '{who} created a sending key for {target}' }, { who, target: x }), t({ defaultMessage: '{who} created a sending key' }, { who }))
    case 'mail.mailbox.app-passwords-only':
      if (bySelf(actor, target)) return t({ defaultMessage: '{target} changed how mail programs sign in to it' }, { target })
      return about(
        target,
        (x) => t({ defaultMessage: '{who} changed how mail programs sign in to {target}' }, { who, target: x }),
        t({ defaultMessage: '{who} changed how mail programs sign in to a mailbox' }, { who }),
      )
    // Reported later by the mailbox itself; the actor is its address.
    case 'mail.mailbox.password-changed':
      if (bySelf(actor, target)) return t({ defaultMessage: '{target} changed its password' }, { target })
      return about(target, (x) => t({ defaultMessage: 'The password of {target} was changed' }, { target: x }), t({ defaultMessage: 'The password of a mailbox was changed' }))
    case 'mail.mailbox.display-name-changed':
      if (bySelf(actor, target)) return t({ defaultMessage: '{target} changed its display name' }, { target })
      return about(target, (x) => t({ defaultMessage: 'The display name of {target} was changed' }, { target: x }), t({ defaultMessage: 'The display name of a mailbox was changed' }))
    case 'mail.mailbox.two-factor-on':
      return about(target, (x) => t({ defaultMessage: '{target} turned on two-factor sign-in' }, { target: x }), t({ defaultMessage: 'A mailbox turned on two-factor sign-in' }))
    case 'mail.mailbox.two-factor-off':
      return about(target, (x) => t({ defaultMessage: '{target} turned off two-factor sign-in' }, { target: x }), t({ defaultMessage: 'A mailbox turned off two-factor sign-in' }))
    case 'mail.mailbox.backup-codes':
      return about(target, (x) => t({ defaultMessage: '{target} made new backup codes for two-factor sign-in' }, { target: x }), t({ defaultMessage: 'A mailbox made new backup codes for two-factor sign-in' }))
    case 'mail.mailbox.mcp-granted':
      return about(target, (x) => t({ defaultMessage: 'A program was connected to {target}' }, { target: x }), t({ defaultMessage: 'A program was connected to a mailbox' }))
    case 'mail.mailbox.mcp-revoked':
      return about(target, (x) => t({ defaultMessage: 'A connected program was removed from {target}' }, { target: x }), t({ defaultMessage: 'A connected program was removed from a mailbox' }))
    case 'mail.mailbox.app-password-created':
      if (bySelf(actor, target)) return t({ defaultMessage: '{target} created an app password' }, { target })
      return about(target, (x) => t({ defaultMessage: 'An app password was created for {target}' }, { target: x }), t({ defaultMessage: 'An app password was created' }))
    case 'mail.mailbox.sending-key-created':
      if (bySelf(actor, target)) return t({ defaultMessage: '{target} created a sending key' }, { target })
      return about(target, (x) => t({ defaultMessage: 'A sending key was created for {target}' }, { target: x }), t({ defaultMessage: 'A sending key was created' }))
    case 'mail.mailbox.app-password-revoked':
      if (bySelf(actor, target)) return t({ defaultMessage: '{target} deleted an app password' }, { target })
      return about(target, (x) => t({ defaultMessage: 'An app password of {target} was deleted' }, { target: x }), t({ defaultMessage: 'An app password was deleted' }))
    case 'backup.target_add':
      return about(target, (x) => t({ defaultMessage: '{who} added {target} as a place for backups' }, { who, target: x }), t({ defaultMessage: '{who} added a place for backups' }, { who }))
    case 'backup.target_update':
      return about(target, (x) => t({ defaultMessage: '{who} changed the backup place {target}' }, { who, target: x }), t({ defaultMessage: '{who} changed a backup place' }, { who }))
    case 'backup.target_remove':
      return about(target, (x) => t({ defaultMessage: '{who} removed the backup place {target}' }, { who, target: x }), t({ defaultMessage: '{who} removed a backup place' }, { who }))
    case 'backup.schedule':
      return about(target, (x) => t({ defaultMessage: '{who} changed when {target} is backed up to' }, { who, target: x }), t({ defaultMessage: '{who} changed a backup schedule' }, { who }))
    case 'backup.retention':
      return about(target, (x) => t({ defaultMessage: '{who} changed how long backups on {target} are kept' }, { who, target: x }), t({ defaultMessage: '{who} changed how long backups are kept' }, { who }))
    case 'backup.run_request':
      return about(target, (x) => t({ defaultMessage: '{who} started a backup to {target}' }, { who, target: x }), t({ defaultMessage: '{who} started a backup' }, { who }))
    case 'backup.run':
      return about(target, (x) => t({ defaultMessage: 'A backup to {target} ended' }, { target: x }), t({ defaultMessage: 'A backup ended' }))
    case 'notice.sent':
      return about(target, (x) => t({ defaultMessage: '{target} was told by mail about problems on the server' }, { target: x }), t({ defaultMessage: 'An admin was told by mail about problems on the server' }))
    case 'backup.recovery_key_shown':
      return t({ defaultMessage: '{who} looked at the recovery key of the backups' }, { who })
    case 'backup.recovery_key_confirmed':
      return t({ defaultMessage: '{who} confirmed that the recovery key of the backups is kept safe' }, { who })
    case 'mailbox.backup_excluded':
      return about(target, (x) => t({ defaultMessage: '{who} changed whether {target} is backed up' }, { who, target: x }), t({ defaultMessage: '{who} changed whether a mailbox is backed up' }, { who }))
    case 'mail.mailbox.restore-started':
      return about(target, (x) => t({ defaultMessage: '{who} started bringing back mail of {target} from a backup' }, { who, target: x }), t({ defaultMessage: '{who} started bringing back mail from a backup' }, { who }))
    case 'mail.mailbox.restored':
      return about(target, (x) => t({ defaultMessage: 'Mail of {target} was brought back from a backup' }, { target: x }), t({ defaultMessage: 'Mail was brought back from a backup' }))
    case 'mail.mailbox.restore-failed':
      return about(target, (x) => t({ defaultMessage: 'Bringing back mail of {target} from a backup failed' }, { target: x }), t({ defaultMessage: 'Bringing back mail from a backup failed' }))
    case 'mail.mailbox.restore-cancelled':
      return about(target, (x) => t({ defaultMessage: 'Bringing back mail of {target} from a backup was stopped' }, { target: x }), t({ defaultMessage: 'Bringing back mail from a backup was stopped' }))
    case 'mail.filtered.viewed':
      return about(target, (x) => t({ defaultMessage: '{who} looked at the filtered mail of {target}' }, { who, target: x }), t({ defaultMessage: "{who} looked at a domain's filtered mail" }, { who }))
    case 'mail.filtered.moved':
      return about(target, (x) => t({ defaultMessage: '{who} moved a message for {target} out of Junk' }, { who, target: x }), t({ defaultMessage: '{who} moved a message out of Junk' }, { who }))
    case 'mail.queue.retried':
      return about(target, (x) => t({ defaultMessage: '{who} tried again to send a waiting message from {target}' }, { who, target: x }), t({ defaultMessage: '{who} tried again to send a waiting message' }, { who }))
    case 'mail.queue.retried-domain':
      return about(target, (x) => t({ defaultMessage: '{who} tried again to send all waiting mail to {target}' }, { who, target: x }), t({ defaultMessage: '{who} tried again to send waiting mail' }, { who }))
    case 'mail.queue.removed':
      return about(target, (x) => t({ defaultMessage: '{who} removed a waiting message from {target}' }, { who, target: x }), t({ defaultMessage: '{who} removed a waiting message' }, { who }))
    case 'mail.filtered.released':
      return about(target, (x) => t({ defaultMessage: '{who} released a held dangerous message to the Junk folder of {target}' }, { who, target: x }), t({ defaultMessage: '{who} released a held dangerous message to Junk' }, { who }))
    case 'mail.filtered.deleted':
      return about(target, (x) => t({ defaultMessage: '{who} deleted a held dangerous message for {target}' }, { who, target: x }), t({ defaultMessage: '{who} deleted a held dangerous message' }, { who }))
    case 'mail.mailbox.forget-learned':
      return about(target, (x) => t({ defaultMessage: '{who} let the spam filter of {target} start over' }, { who, target: x }), t({ defaultMessage: "{who} let a mailbox's spam filter start over" }, { who }))
    default:
      return about(target, (x) => t({ defaultMessage: '{who} made a change to {target}' }, { who, target: x }), t({ defaultMessage: '{who} made a change' }, { who }))
  }
}

// What the start page shows, worked out from the data it loads: the first steps of a new server, what needs
// attention (only what is wrong, each with the way to fix it) and the numbers at a glance. No React here, so
// every rule is tested on its own (start.test.ts).
import type { BackupStatus, BackupTarget } from '../../modules/backups/api.ts'
import { mailboxHref } from '../../modules/mail/links.ts'
import type { MailDomain, Mailbox } from '../../modules/mail/types.ts'
import type { ServiceStatus } from '../../modules/status/api.ts'
import { hrefFor, hrefWithQuery } from '../../shared/routing/index.ts'
import { healthLine, type MailHealth, type ServerSettings } from '../../shared/settings/index.ts'
import { currentIntl, t } from '../../shared/i18n/index.ts'

const DAY = 24 * 60 * 60 * 1000

/** More messages than this waiting to be sent means other servers turn them away or can't be reached. */
export const QUEUE_ATTENTION = 50
/** Certificates renew about a month before they run out; one this close to its end didn't. */
export const CERTIFICATE_ATTENTION_DAYS = 14


// ---- first steps ----

export type StepId = 'domain' | 'records' | 'mailbox' | 'backups'
export type Step = { id: StepId; label: string; done: boolean; href: string }

export type StepsInput = {
  domains: MailDomain[]
  /** Places backups go to; null while they load or when they couldn't be loaded. */
  backupPlaces: number | null
}

/** The first things to do on a new server, each ticked off by what exists. */
export function firstSteps({ domains, backupPlaces }: StepsInput): Step[] {
  const waiting = domains.find((domain) => !domain.active) ?? domains[0]
  const mailboxes = domains.reduce((sum, domain) => sum + domain.mailboxes, 0)
  return [
    { id: 'domain', label: t({ defaultMessage: 'Add a domain' }), done: domains.length > 0, href: addDomainHref() },
    {
      id: 'records',
      label: waiting ? t({ defaultMessage: 'Enter the mail records of {domain} at your DNS provider' }, { domain: waiting.domain }) : t({ defaultMessage: 'Enter the mail records at your DNS provider' }),
      done: domains.some((domain) => domain.active),
      href: waiting ? hrefFor('domains', waiting.domain, 'dns') : addDomainHref(),
    },
    {
      id: 'mailbox',
      label: t({ defaultMessage: 'Add a mailbox' }),
      done: mailboxes > 0,
      href: domains[0] ? hrefFor('domains', domains[0].domain) : addDomainHref(),
    },
    { id: 'backups', label: t({ defaultMessage: 'Set up backups' }), done: (backupPlaces ?? 0) > 0, href: hrefFor('backups') },
  ]
}

/**
 * The steps show while the server is new: no domain receives mail yet or there is no mailbox. Once mail
 * runs they go away, and a missing backup becomes something that needs attention instead.
 */
export function showFirstSteps(steps: Step[]): boolean {
  const done = (id: StepId) => steps.find((step) => step.id === id)?.done === true
  return !(done('domain') && done('records') && done('mailbox'))
}

export function stepsProgress(steps: Step[]): string {
  return t({ defaultMessage: '{done} of {total} done' }, { done: steps.filter((step) => step.done).length, total: steps.length })
}

export const addDomainHref = () => hrefWithQuery(['domains'], { new: '1' })

// ---- needs attention ----

/** stops: mail doesn't arrive or leave until it is fixed. */
export type Severity = 'stops' | 'warning'

export type Attention = {
  id: string
  severity: Severity
  title: string
  detail?: string
  action: { label: string; href: string }
}

export type AttentionInput = {
  now: Date
  domains?: MailDomain[]
  mailboxes?: Mailbox[]
  status?: ServiceStatus
  health?: MailHealth
  backups?: BackupStatus
  /** The first steps are on screen: what they already ask for isn't repeated. */
  firstSteps: boolean
}

// Checks that, when they fail, keep mail from arriving or leaving.
const STOPS = new Set(['service', 'listeners', 'certificate', 'outbound_port', 'mail_host_dns'])
// Where a failing check is fixed; the rest is explained on the status page.
const IN_SETTINGS = new Set(['postmaster', 'blocklists'])
// Most urgent first; everything else after these, in the server's order.
const ORDER = ['service', 'listeners', 'sync', 'certificate', 'outbound_port', 'mail_host_dns', 'ptr', 'queue']

const statusAction = () => ({ label: t({ defaultMessage: 'Open server status' }), href: hrefFor('status') })
const backupsAction = () => ({ label: t({ defaultMessage: 'Open backups' }), href: hrefFor('backups') })

function healthItems(health: MailHealth): Attention[] {
  return health.checks
    .filter((check) => check.state === 'warning' || check.state === 'error')
    .map((check) => {
      const line = healthLine(check, health.mail_host)
      return {
        id: check.id,
        severity: STOPS.has(check.id) ? 'stops' : 'warning',
        title: line.title,
        detail: line.hint,
        action: IN_SETTINGS.has(check.id) ? { label: t({ defaultMessage: 'Open settings' }), href: hrefFor('settings') } : statusAction(),
      }
    })
}

function statusItems(status: ServiceStatus, now: Date): Attention[] {
  const items: Attention[] = []
  if (!status.service_set_up) return items
  if (!status.reachable) {
    items.push({
      id: 'service',
      severity: 'stops',
      title: t({ defaultMessage: "The mail service doesn't answer." }),
      detail: t({ defaultMessage: 'No mail is received or sent until it does.' }),
      action: statusAction(),
    })
  } else if (!status.in_sync) {
    items.push({
      id: 'sync',
      severity: 'warning',
      title: t({ defaultMessage: "The mail service hasn't taken over the latest changes yet." }),
      detail: t({ defaultMessage: 'It keeps trying by itself.' }),
      action: statusAction(),
    })
  }
  const days = daysUntil(status.certificate_expires, now)
  if (days !== null && days < CERTIFICATE_ATTENTION_DAYS) {
    const host = status.mail_host || t({ defaultMessage: 'the mail server' })
    items.push({
      id: 'certificate',
      severity: days <= 0 ? 'stops' : 'warning',
      title:
        days <= 0
          ? t({ defaultMessage: 'The certificate of {host} has run out.' }, { host })
          : t({ defaultMessage: '{days, plural, one {The certificate of {host} runs out tomorrow.} other {The certificate of {host} runs out in # days.}}' }, { host, days }),
      detail: t({ defaultMessage: 'It renews by itself while the name points to this server. Mail programs warn once it has run out.' }),
      action: statusAction(),
    })
  }
  if (status.queue_length > QUEUE_ATTENTION) {
    items.push({
      id: 'queue',
      severity: 'warning',
      title: t({ defaultMessage: '{count, plural, one {# message is waiting to be sent.} other {# messages are waiting to be sent.}}' }, { count: status.queue_length }),
      detail: t({ defaultMessage: 'Other mail servers may be turning them away, or this server may not reach them.' }),
      action: { label: t({ defaultMessage: 'Show waiting mail' }), href: hrefFor('queue') },
    })
  }
  return items
}

function domainItems(domains: MailDomain[]): Attention[] {
  return domains
    .filter((domain) => !domain.active)
    .map((domain) => ({
      id: `domain:${domain.domain}`,
      severity: 'warning',
      title: t({ defaultMessage: '{domain} waits for its mail records.' }, { domain: domain.domain }),
      detail: domain.problem || t({ defaultMessage: "Its mailboxes can't send or receive until the records point to this server." }),
      action: { label: t({ defaultMessage: 'Show records' }), href: hrefFor('domains', domain.domain, 'dns') },
    }))
}

function mailboxItems(mailboxes: Mailbox[]): Attention[] {
  return mailboxes
    .filter((mailbox) => mailbox.usage?.blocked)
    .map((mailbox) => ({
      id: `mailbox:${mailbox.id}`,
      severity: 'warning',
      title: t({ defaultMessage: '{address} may not send mail right now.' }, { address: mailbox.address }),
      detail: mailbox.usage?.blocked_reason || t({ defaultMessage: 'It was stopped after sending unusually much.' }),
      action: { label: t({ defaultMessage: 'Allow sending' }), href: mailboxHref(mailbox) },
    }))
}

/** Places this server backs up to (not those it only restores from). */
export function backupPlaces(backups: BackupStatus): BackupTarget[] {
  return backups.targets.filter((target) => !target.restore_only)
}

function backupItems(backups: BackupStatus, firstSteps: boolean, now: Date): Attention[] {
  const places = backupPlaces(backups)
  if (places.length === 0) {
    if (firstSteps) return []
    return [
      {
        id: 'backups',
        severity: 'warning',
        title: t({ defaultMessage: "The mail isn't backed up." }),
        detail: t({ defaultMessage: 'A copy somewhere else keeps the mailboxes when this server is lost.' }),
        action: { label: t({ defaultMessage: 'Set up backups' }), href: hrefFor('backups') },
      },
    ]
  }
  const items: Attention[] = []
  for (const place of places) {
    if (place.running) continue
    if (place.last_run?.status === 'failed') {
      items.push({
        id: `backup:${place.id}`,
        severity: 'warning',
        title: t({ defaultMessage: 'The last backup to {name} failed.' }, { name: place.name }),
        detail: place.last_success ? t({ defaultMessage: 'The last one that worked was {when}.' }, { when: relativeTime(place.last_success.finished_at, now) }) : undefined,
        action: backupsAction(),
      })
    } else if (place.overdue) {
      items.push({
        id: `backup:${place.id}`,
        severity: 'warning',
        title: t({ defaultMessage: 'No backup to {name} for a while.' }, { name: place.name }),
        detail: place.last_success ? t({ defaultMessage: 'The last one was {when}.' }, { when: relativeTime(place.last_success.finished_at, now) }) : t({ defaultMessage: 'No backup there has worked yet.' }),
        action: backupsAction(),
      })
    }
  }
  if (backups.recovery_key_unconfirmed) {
    items.push({
      id: 'recovery-key',
      severity: 'warning',
      title: t({ defaultMessage: 'Nobody has confirmed yet that the recovery key is kept safe.' }),
      detail: t({ defaultMessage: 'Without it, backups can’t be restored on another server.' }),
      action: backupsAction(),
    })
  }
  return items
}

/**
 * Everything that needs a look, most urgent first. Data that hasn't loaded (or failed) adds nothing; the page
 * says separately that it couldn't check. The server's checks win over the service's own report when both
 * say the same thing (same id).
 */
export function attention(input: AttentionInput): Attention[] {
  const byId = new Map<string, Attention>()
  const add = (items: Attention[]) => {
    for (const item of items) if (!byId.has(item.id)) byId.set(item.id, item)
  }
  if (input.health) add(healthItems(input.health))
  if (input.status) add(statusItems(input.status, input.now))
  if (input.mailboxes) add(mailboxItems(input.mailboxes))
  // On a new server the first steps lead through the records; the domains repeat it only afterwards.
  if (input.domains && !input.firstSteps) add(domainItems(input.domains))
  if (input.backups) add(backupItems(input.backups, input.firstSteps, input.now))
  // Update available: the server can't tell about updates yet. Once it can, add an item here
  // ({ id: 'update', action: Settings }) and load it on the start page.
  const rank = (item: Attention) => {
    const at = ORDER.indexOf(item.id)
    return (item.severity === 'stops' ? 0 : 100) + (at < 0 ? ORDER.length : at)
  }
  return [...byId.values()].map((item, index) => ({ item, index })).sort((a, b) => rank(a.item) - rank(b.item) || a.index - b.index).map(({ item }) => item)
}

// ---- at a glance ----

export function domainCounts(domains: MailDomain[]) {
  const active = domains.filter((domain) => domain.active).length
  return {
    domains: domains.length,
    active,
    waiting: domains.length - active,
    mailboxes: domains.reduce((sum, domain) => sum + domain.mailboxes, 0),
    aliases: domains.reduce((sum, domain) => sum + domain.aliases, 0),
  }
}

export function domainsDetail(counts: ReturnType<typeof domainCounts>): string {
  if (counts.domains === 0) return t({ defaultMessage: 'None yet' })
  if (counts.waiting === 0) return counts.active === 1 ? t({ defaultMessage: 'Receives mail' }) : t({ defaultMessage: 'All receive mail' })
  return t({ defaultMessage: '{active} receive mail, {waiting} waiting' }, { active: counts.active, waiting: counts.waiting })
}

export type Storage = { used: number; largest: Mailbox[]; blocked: number }

/** The space all mailboxes use, and the largest of them. */
export function storage(mailboxes: Mailbox[], top = 5): Storage {
  const withUsage = mailboxes.filter((mailbox) => mailbox.usage)
  return {
    used: withUsage.reduce((sum, mailbox) => sum + (mailbox.usage?.used_bytes ?? 0), 0),
    largest: withUsage
      .filter((mailbox) => (mailbox.usage?.used_bytes ?? 0) > 0)
      .sort((a, b) => (b.usage?.used_bytes ?? 0) - (a.usage?.used_bytes ?? 0) || a.address.localeCompare(b.address))
      .slice(0, top),
    blocked: mailboxes.filter((mailbox) => mailbox.usage?.blocked).length,
  }
}

export type LastBackup = { at: string; place: string } | null

/** The newest backup that worked, of all places. */
export function lastBackup(backups: BackupStatus): LastBackup {
  let found: LastBackup = null
  for (const place of backupPlaces(backups)) {
    const run = place.last_success
    if (run && (!found || Date.parse(run.finished_at) > Date.parse(found.at))) found = { at: run.finished_at, place: place.name }
  }
  return found
}

/** Whole days from now until the date (negative once past); null without a date. */
export function daysUntil(value: string | null | undefined, now: Date): number | null {
  if (!value) return null
  const at = Date.parse(value)
  if (Number.isNaN(at) || at <= 0) return null
  return Math.floor((at - now.getTime()) / DAY)
}

// In the interface's language.
const relative = () => new Intl.RelativeTimeFormat(currentIntl().locale, { numeric: 'auto' })

/** "5 minutes ago", "yesterday", "in 3 days". */
export function relativeTime(value: string, now: Date): string {
  const at = Date.parse(value)
  if (Number.isNaN(at)) return t({ defaultMessage: 'at an unknown time' })
  const seconds = Math.round((at - now.getTime()) / 1000)
  const abs = Math.abs(seconds)
  if (abs < 45) return t({ defaultMessage: 'just now' })
  if (abs < 3600) return relative().format(Math.round(seconds / 60), 'minute')
  if (abs < 86400) return relative().format(Math.round(seconds / 3600), 'hour')
  if (abs < 30 * 86400) return relative().format(Math.round(seconds / 86400), 'day')
  if (abs < 365 * 86400) return relative().format(Math.round(seconds / (30 * 86400)), 'month')
  return relative().format(Math.round(seconds / (365 * 86400)), 'year')
}

/** What the server's checks depend on, as Server status names it in their key, so both share the answer. */
export function healthVersion(settings: Pick<ServerSettings, 'mail_host' | 'postmaster_address' | 'mail_blocklists'>): string {
  return `${settings.mail_host}|${settings.postmaster_address}|${settings.mail_blocklists.join(',')}`
}

/** A share from 0 to 1 of the largest value, for the bars next to the largest mailboxes. */
export function share(value: number, largest: number): number {
  if (largest <= 0) return 0
  return Math.max(0, Math.min(1, value / largest))
}

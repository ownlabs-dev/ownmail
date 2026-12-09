import { request } from '../../shared/api/index.ts'
import { t } from '../../shared/i18n/index.ts'

export type Listener = { name: string; address: string; listening: boolean; error: string }

// What GET /api/mail/status says about the mail service (the settings for mail programs are left out here).
export type ServiceStatus = {
  mail_host: string
  service_set_up: boolean
  reachable: boolean
  in_sync: boolean
  problem: string
  listeners: Listener[]
  certificate_expires: string | null
  queue_length: number
}

export const serviceStatusKey = ['status', 'service'] as const

export async function getServiceStatus(): Promise<ServiceStatus> {
  const data = await request<ServiceStatus>('/mail/status')
  return { ...data, listeners: data.listeners ?? [], problem: data.problem ?? '', queue_length: data.queue_length ?? 0 }
}

const LISTENER_NAMES = (): Record<string, string> => ({
  smtp: t({ defaultMessage: 'Receiving mail from other servers' }),
  submission: t({ defaultMessage: 'Sending from mail programs' }),
  submissions: t({ defaultMessage: 'Sending from mail programs (encrypted)' }),
  imaps: t({ defaultMessage: 'Reading mail in mail programs' }),
  imap: t({ defaultMessage: 'Reading mail in mail programs' }),
  managesieve: t({ defaultMessage: 'Filters from mail programs' }),
  sieve: t({ defaultMessage: 'Filters from mail programs' }),
})

// What a listener is for, in words; its port stays in the address next to it.
export function listenerName(name: string): string {
  return LISTENER_NAMES()[name.toLowerCase()] ?? name
}

// The check from outside (GET and POST /api/mail/reach): a checking service on another machine connects to the
// mail ports and says, per port and address family, what it found.
export type ReachPortState = 'open' | 'closed' | 'filtered' | 'mismatch' | 'no_address' | 'untested'

export type ReachPort = {
  port: number
  family: 'ipv4' | 'ipv6'
  state: ReachPortState | string
  // What doesn't fit when state is 'mismatch': other_program, greeting_name, no_starttls, tls, certificate.
  problem?: string
  certificate?: 'fits' | 'wrong'
  // Port 25 is closed or filtered, but mail from other servers arrives through a relay, so that is no problem.
  not_needed?: boolean
}

export type ReachResult = { host: string; finished: string; error?: string; checks: ReachPort[] }

// How mail from other servers arrives when relays are MX hosts; null when it arrives directly. backup: the relays only
// keep mail while this server can't be reached, so port 25 is still needed.
export type ReachRelay = { backup: boolean; names: string[] } | null

export type ReachCheck = {
  // false when the check is turned off for good when the server starts.
  available: boolean
  // A checking service is set in the settings.
  configured: boolean
  service?: string
  running: boolean
  result: ReachResult | null
  incoming_relay?: ReachRelay
}

export const reachKey = ['status', 'reach'] as const

function normalizeReach(data: ReachCheck): ReachCheck {
  return {
    available: data.available ?? false,
    configured: data.configured ?? false,
    service: data.service ?? '',
    running: data.running ?? false,
    result: data.result ? { ...data.result, checks: data.result.checks ?? [] } : null,
    incoming_relay: data.incoming_relay ? { backup: data.incoming_relay.backup ?? false, names: data.incoming_relay.names ?? [] } : null,
  }
}

export async function getReach(): Promise<ReachCheck> {
  return normalizeReach(await request<ReachCheck>('/mail/reach'))
}

export async function startReach(): Promise<ReachCheck> {
  return normalizeReach(await request<ReachCheck>('/mail/reach', { method: 'POST' }))
}

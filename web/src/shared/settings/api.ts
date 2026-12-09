import { request } from '../api/index.ts'

export type DetectedAddress = { ip: string; public: boolean }

export type ServerSettings = {
  mail_host: string
  mail_host_locked: boolean
  postmaster_address: string
  // The public addresses the mail server's name should point to; detected_ips those the server found itself.
  server_ips: string[]
  server_ips_locked: boolean
  detected_ips: DetectedAddress[]
  acme_email: string
  acme_email_locked: boolean
  // How the mail server gets its certificate: acme (issued automatically), internal (its own) or files.
  tls_mode: string
  // Lists with a key come back hidden, like "••••.zen.dq.spamhaus.net"; sending them back unchanged keeps the key.
  mail_blocklists: string[]
  mail_blocklists_default: boolean
  mail_junk_score: number
  mail_greylisting: boolean
  // Lists of known malware attachments are looked up in ("cymru", "spamhaus"); mail_malware_spamhaus_key tells
  // whether the spam lists hold the Spamhaus key the "spamhaus" list needs.
  mail_malware_lists: string[]
  mail_malware_spamhaus_key: boolean
  // The server all mail to other servers goes through; null sends it directly.
  mail_relay: MailRelay | null
  // Servers that receive mail for the domains and hand it on to this one; empty: mail arrives directly.
  mail_incoming_relays: IncomingRelay[]
  // Where test messages of the deliverability check go; mail_check_service_default when it is the built-in one.
  mail_check_service: string
  mail_check_service_default: boolean
  // The checking service that connects to the mail ports from outside ('' for none); reach_check_off when the check
  // is turned off for good when the server starts.
  reach_check_url: string
  reach_check_off: boolean
}

export type MailRelay = { host: string; port: number; username: string; password_set: boolean }

// A relay to save or test; a password left out keeps the saved one for the same relay and user. host "" removes it.
export type RelayInput = { host: string; port: number; username: string; password?: string }

export type RelayCheck = { ok: boolean; error?: string }

// A server trusted to hand on mail it received: the addresses it connects from, the names the MX records point to
// for it (none when it is not one), and whether it only stands in while this server can't be reached.
export type IncomingRelay = { name: string; networks: string[]; mx_hosts: string[]; backup: boolean }

export type SettingsChange = {
  mail_host?: string
  postmaster_address?: string
  server_ips?: string[]
  acme_email?: string
  mail_blocklists?: string[]
  mail_blocklists_default?: boolean
  mail_junk_score?: number
  mail_greylisting?: boolean
  mail_malware_lists?: string[]
  mail_relay?: RelayInput
  mail_incoming_relays?: IncomingRelay[]
  mail_check_service?: string
  reach_check_url?: string
}

function normalize(settings: ServerSettings): ServerSettings {
  return {
    ...settings,
    mail_host: settings.mail_host ?? '',
    mail_host_locked: settings.mail_host_locked ?? false,
    postmaster_address: settings.postmaster_address ?? '',
    server_ips: settings.server_ips ?? [],
    server_ips_locked: settings.server_ips_locked ?? false,
    detected_ips: settings.detected_ips ?? [],
    acme_email: settings.acme_email ?? '',
    acme_email_locked: settings.acme_email_locked ?? false,
    tls_mode: settings.tls_mode ?? '',
    mail_blocklists: settings.mail_blocklists ?? [],
    mail_blocklists_default: settings.mail_blocklists_default ?? true,
    mail_junk_score: settings.mail_junk_score ?? 5,
    mail_greylisting: settings.mail_greylisting ?? false,
    mail_malware_lists: settings.mail_malware_lists ?? [],
    mail_malware_spamhaus_key: settings.mail_malware_spamhaus_key ?? false,
    mail_relay: settings.mail_relay ?? null,
    mail_incoming_relays: (settings.mail_incoming_relays ?? []).map((relay) => ({
      ...relay,
      networks: relay.networks ?? [],
      mx_hosts: relay.mx_hosts ?? [],
      backup: relay.backup ?? false,
    })),
    mail_check_service: settings.mail_check_service ?? '',
    mail_check_service_default: settings.mail_check_service_default ?? true,
    reach_check_url: settings.reach_check_url ?? '',
    reach_check_off: settings.reach_check_off ?? false,
  }
}

export async function getSettings(): Promise<ServerSettings> {
  return normalize(await request<ServerSettings>('/settings'))
}

export async function updateSettings(change: SettingsChange): Promise<ServerSettings> {
  return normalize(await request<ServerSettings>('/settings', { method: 'PUT', body: change }))
}

// Connects to the relay and signs in, as sending would; nothing is sent or saved.
export async function testRelay(relay: RelayInput): Promise<RelayCheck> {
  return request<RelayCheck>('/settings/relay/test', { method: 'POST', body: relay })
}

import { vi } from 'vitest'
import type { ServerSettings } from './api.ts'

export function settingsFixture(overrides: Partial<ServerSettings> = {}): ServerSettings {
  return {
    mail_host: '',
    mail_host_locked: false,
    postmaster_address: '',
    server_ips: [],
    server_ips_locked: false,
    detected_ips: [
      { ip: '203.0.113.5', public: true },
      { ip: '2001:db8::5', public: true },
      { ip: '192.168.1.20', public: false },
    ],
    acme_email: '',
    acme_email_locked: false,
    tls_mode: 'acme',
    mail_blocklists: ['zen.spamhaus.org'],
    mail_blocklists_default: true,
    mail_junk_score: 5,
    mail_greylisting: false,
    mail_malware_lists: [],
    mail_malware_spamhaus_key: false,
    mail_relay: null,
    mail_incoming_relays: [],
    mail_check_service: 'check-auth@verifier.port25.com',
    mail_check_service_default: true,
    reach_check_url: '',
    reach_check_off: false,
    ...overrides,
  }
}

export const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

export function mockFetch(...responses: Array<Response | Error>) {
  const queue = [...responses]
  const fn = vi.fn(async (_url: string, _init?: RequestInit) => {
    const next = queue.shift() ?? json({})
    if (next instanceof Error) throw next
    return next
  })
  vi.stubGlobal('fetch', fn)
  return fn
}

export const call = (fn: ReturnType<typeof mockFetch>, index: number) => fn.mock.calls[index] as [string, RequestInit]

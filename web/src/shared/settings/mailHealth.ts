import { request } from '../api/index.ts'
import { normalizeDomain } from './rules.ts'
import { currentIntl, t } from '../i18n/index.ts'

export type HealthState = 'ok' | 'warning' | 'error' | 'unknown'

export type HealthCheck = {
  id: string
  state: HealthState | string
  found: string[]
  expected: string[]
  detail: string
  // detail as codes with values, worded in the chosen language (wordsText); the English detail is the fallback.
  detail_words?: unknown
  // A known reason for the state: 'cloudflare_proxy' when the name goes through Cloudflare's proxy.
  cause?: string
}

export type MailHealth = { mail_host: string; checks: HealthCheck[] }

/** `getMailHealth()`; the rest of the key names what was looked up, so a change of the settings checks again. */
export const mailHealthKey = ['settings', 'mail-health'] as const

export async function getMailHealth(): Promise<MailHealth> {
  const data = await request<MailHealth>('/mail/health')
  return {
    mail_host: data.mail_host ?? '',
    checks: (data.checks ?? []).map((check) => ({
      ...check,
      found: check.found ?? [],
      expected: check.expected ?? [],
      detail: check.detail ?? '',
    })),
  }
}

// The checks that need the hosting provider (reverse name, outgoing mail) for a name that may not be saved yet.
export const mailReadinessKey = (host: string) => ['settings', 'mail-readiness', host] as const

export async function getMailReadiness(host: string, signal?: AbortSignal): Promise<MailHealth> {
  const data = await request<MailHealth>(`/mail/readiness?host=${encodeURIComponent(host)}`, { signal })
  return {
    mail_host: data.mail_host ?? '',
    checks: (data.checks ?? []).map((check) => ({
      ...check,
      found: check.found ?? [],
      expected: check.expected ?? [],
      detail: check.detail ?? '',
    })),
  }
}

// Whether OwnMail runs with its mail service (GET /api/mail/status; the rest of the answer isn't needed here).
export const mailServiceKey = ['settings', 'mail-service'] as const

export async function getMailService(signal?: AbortSignal): Promise<{ installed: boolean }> {
  const data = await request<{ service_set_up?: boolean }>('/mail/status', { signal })
  return { installed: data.service_set_up === true }
}

// ownDetail: the hint already says what the server's detail says, in plainer words.
export type HealthLine = {
  tone: 'positive' | 'warning' | 'neutral'
  badge: string
  title: string
  hint?: string
  ownDetail?: boolean
}

const list = (values: string[]) => values.join(', ')

const BADGE = (): Record<string, { tone: HealthLine['tone']; badge: string }> => ({
  ok: { tone: 'positive', badge: t({ defaultMessage: 'Fine' }) },
  warning: { tone: 'warning', badge: t({ defaultMessage: 'Check this' }) },
  error: { tone: 'warning', badge: t({ defaultMessage: 'Needs fixing' }) },
  unknown: { tone: 'neutral', badge: t({ defaultMessage: "Couldn't check" }) },
})

// What could not be checked, as a whole sentence.
function uncheckedTitle(id: string): string {
  switch (id) {
    case 'service':
      return t({ defaultMessage: "Couldn't check whether the mail service runs." })
    case 'mail_host_dns':
      return t({ defaultMessage: "Couldn't check where the mail server name points." })
    case 'mail_host_spf':
      return t({ defaultMessage: "Couldn't check whether other servers trust bounces and forwarded mail from here." })
    case 'ptr':
      return t({ defaultMessage: "Couldn't check which name the server's addresses carry." })
    case 'outbound_port':
      return t({ defaultMessage: "Couldn't check whether this server can deliver mail to others." })
    case 'certificate':
      return t({ defaultMessage: "Couldn't check the certificate of the mail server." })
    case 'listeners':
      return t({ defaultMessage: "Couldn't check whether the mail server accepts connections." })
    case 'postmaster':
      return t({ defaultMessage: "Couldn't check where reports about mail problems go." })
    case 'blocklists':
      return t({ defaultMessage: "Couldn't check the lists of known spam senders." })
    case 'listed':
      return t({ defaultMessage: "Couldn't check whether the server's addresses are on lists of spam senders." })
    case 'self_service':
      return t({ defaultMessage: "Couldn't check whether mail programs can connect securely." })
    case 'inbound':
      return t({ defaultMessage: "Couldn't check how mail from other servers arrives." })
  }
  return t({ defaultMessage: "Couldn't check this." })
}

function sentence(check: HealthCheck, host: string): { title: string; hint?: string; ownDetail?: boolean } {
  const ok = check.state === 'ok'
  const name = host || t({ defaultMessage: 'the mail server' })
  switch (check.id) {
    case 'service':
      return ok
        ? { title: t({ defaultMessage: 'The mail service runs.' }) }
        : {
            title: t({ defaultMessage: "The mail service isn't running or can't be reached." }),
            hint: t({ defaultMessage: 'No mail is received or sent until it runs again.' }),
          }
    case 'mail_host_dns':
      if (!host) return { title: t({ defaultMessage: 'The mail server has no name yet.' }), hint: t({ defaultMessage: 'Set one in the settings, like mail.example.com.' }) }
      if (check.cause === 'cloudflare_proxy') {
        return {
          title: t({ defaultMessage: "{host} goes through Cloudflare's proxy, so no mail reaches this server." }, { host }),
          hint: t({ defaultMessage: 'The proxy passes only web pages. At Cloudflare, set the records of {host} to "DNS only" (grey cloud).' }, { host }),
          ownDetail: true,
        }
      }
      return ok
        ? { title: t({ defaultMessage: '{host} points to this server.' }, { host }) }
        : {
            title: t({ defaultMessage: "{host} doesn't point to this server yet." }, { host }),
            hint: [
              check.expected.length > 0 ? t({ defaultMessage: 'Create records for {host} with {addresses}.' }, { host, addresses: list(check.expected) }) : '',
              check.found.length > 0 ? t({ defaultMessage: 'Now it points to {addresses}.' }, { addresses: list(check.found) }) : '',
            ]
              .filter(Boolean)
              .join(' '),
          }
    case 'mail_host_spf':
      if (ok) return { title: t({ defaultMessage: 'Other mail servers can tell that bounces and forwarded mail from {name} are genuine.' }, { name }) }
      if (check.state === 'warning' && check.expected.length === 0) {
        return { title: t({ defaultMessage: 'The record that says which servers may send for {name} needs a look.' }, { name }) }
      }
      return {
        title: t({ defaultMessage: 'Bounces and forwarded mail from {name} may land in spam.' }, { name }),
        hint: [
          check.expected.length > 0
            ? check.found.length > 0
              ? t({ defaultMessage: 'Add a TXT record for {name} with the value {value} in place of the one there now.' }, { name, value: check.expected[0] })
              : t({ defaultMessage: 'Add a TXT record for {name} with the value {value}.' }, { name, value: check.expected[0] })
            : '',
          check.found.length > 0 ? t({ defaultMessage: 'Now: {values}.' }, { values: list(check.found) }) : '',
        ]
          .filter(Boolean)
          .join(' '),
        ownDetail: check.expected.length > 0,
      }
    case 'ptr': {
      // The server sends "address → name" pairs; the hint names the addresses, and only names that exist.
      const addresses = check.expected.map((pair) => pair.split(' → ')[0])
      const current = check.found.filter((pair) => !pair.endsWith('(none)') && !pair.endsWith('(lookup failed)'))
      return ok
        ? {
            title: t({ defaultMessage: "The server's addresses carry the name {name}." }, { name }),
            hint: t({ defaultMessage: 'Other mail servers check this before they accept mail from here.' }),
          }
        : {
            title: t({ defaultMessage: "The server's addresses don't carry the name {name} yet." }, { name }),
            // The server's detail names the addresses and what to ask for; without one, say it here.
            hint: check.detail
              ? undefined
              : t(
                  { defaultMessage: 'Many mail servers turn mail away without it. Ask your hosting provider to set the reverse name (often called reverse DNS) of {addresses} to {name}.' },
                  { addresses: addresses.length > 0 ? list(addresses) : t({ defaultMessage: "this server's addresses" }), name },
                ) + (current.length > 0 ? ' ' + t({ defaultMessage: 'Now: {values}.' }, { values: list(current) }) : ''),
          }
    }
    case 'outbound_port':
      return ok
        ? { title: t({ defaultMessage: 'This server can deliver mail to other mail servers.' }) }
        : {
            title: t({ defaultMessage: "This server can't reach other mail servers." }),
            hint: t({ defaultMessage: 'Many hosting providers block outgoing mail (port 25) on new servers. Ask yours to unblock it.' }),
          }
    case 'certificate':
      return ok
        ? { title: t({ defaultMessage: '{name} has a trusted certificate.' }, { name }) }
        : {
            title: t({ defaultMessage: '{name} has no trusted certificate yet.' }, { name }),
            hint: t({ defaultMessage: 'It is requested once the name points to this server. Until then, mail programs warn when they connect.' }),
          }
    case 'listeners':
      return ok
        ? { title: t({ defaultMessage: 'The mail server accepts connections.' }) }
        : { title: t({ defaultMessage: "Parts of the mail server don't accept connections yet." }) }
    case 'postmaster':
      return ok
        ? {
            title: check.found[0]
              ? t({ defaultMessage: 'Reports about mail problems go to {address}.' }, { address: check.found[0] })
              : t({ defaultMessage: 'Reports about mail problems reach someone.' }),
          }
        : {
            title: t({ defaultMessage: 'No address receives reports about mail problems.' }),
            hint: t({ defaultMessage: 'Set a postmaster address in the settings.' }),
          }
    case 'blocklists': {
      if (ok) {
        return check.expected.length > 0
          ? { title: t({ defaultMessage: 'Incoming mail is checked against {lists}.' }, { lists: list(check.expected) }) }
          : { title: t({ defaultMessage: "Incoming mail isn't checked against lists of known spam senders." }) }
      }
      return {
        title: t(
          { defaultMessage: "{count, plural, one {{lists} doesn't answer this server, so mail isn't checked against it.} other {{lists} don't answer this server, so mail isn't checked against them.}}" },
          { count: check.found.length, lists: list(check.found) },
        ),
        hint: t({ defaultMessage: 'These lists turn away servers that ask them through big public lookup services. Let the server look up names itself, or get a free key for the Spamhaus Data Query Service and enter it as a list in the settings.' }),
        ownDetail: true,
      }
    }
    case 'listed':
      // The server's detail names the lists and what to do.
      if (ok) {
        return check.found.length > 0
          ? { title: t({ defaultMessage: "The server's address is on a list of spam senders, but mail goes out through the relay." }) }
          : { title: t({ defaultMessage: "The server's addresses aren't on lists of known spam senders." }) }
      }
      return { title: t({ defaultMessage: "The server's address is on a list of known spam senders, so its mail may be refused." }) }
    case 'self_service':
      // The server's detail says what is missing (a name of its own, an update or the certificate).
      if (ok) return { title: t({ defaultMessage: 'Mail programs, calendars and contacts connect to {name}.' }, { name }) }
      return { title: t({ defaultMessage: "Mail programs, calendars and contacts can't connect to {name} securely yet." }, { name }) }
    case 'inbound':
      // The server's detail says on which port; found names the relays.
      return check.found.length > 0
        ? { title: t({ defaultMessage: 'Mail from other servers arrives through {relays}.' }, { relays: currentIntl().formatList(check.found) }) }
        : { title: t({ defaultMessage: 'Mail from other servers arrives directly at this server.' }) }
    default:
      return { title: ok ? t({ defaultMessage: 'Fine.' }) : t({ defaultMessage: 'Something about the mail server needs a look.' }) }
  }
}

export function healthLine(check: HealthCheck, host: string): HealthLine {
  const badge = BADGE()[check.state] ?? BADGE().unknown
  if (check.state === 'unknown') {
    return { ...badge, title: uncheckedTitle(check.id) }
  }
  return { ...badge, ...sentence(check, host) }
}

export function validateMailHost(input: string): string | null {
  const host = normalizeDomain(input)
  if (!host) return null
  if (/^[0-9.]+$/.test(host) || host.includes(':')) return t({ defaultMessage: 'Enter a name like mail.example.com, not an IP address.' })
  if (!/^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(host) || host.split('.').some((label) => label.startsWith('-') || label.endsWith('-'))) {
    return t({ defaultMessage: 'Enter a name like mail.example.com, without spaces or other characters.' })
  }
  return null
}

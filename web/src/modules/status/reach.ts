import { currentIntl, t } from '../../shared/i18n/index.ts'
import { listenerName, type ReachPort, type ReachRelay, type ReachResult } from './api.ts'

// The ports in the order they are shown, with what each is for.
export const REACH_PORTS = [25, 465, 587, 993, 4190, 443] as const

export function reachPortName(port: number): string {
  switch (port) {
    case 25:
      return listenerName('smtp')
    case 465:
      return listenerName('submissions')
    case 587:
      return listenerName('submission')
    case 993:
      return listenerName('imaps')
    case 4190:
      return listenerName('managesieve')
    case 443:
      return t({ defaultMessage: 'Administration and setting up mail programs' })
  }
  return String(port)
}

export const familyName = (family: string) => (family === 'ipv6' ? 'IPv6' : 'IPv4')

export type ReachBadge = { tone: 'positive' | 'warning' | 'neutral'; label: string }

export function reachBadge(check: ReachPort): ReachBadge {
  if (check.not_needed) return { tone: 'neutral', label: t({ defaultMessage: 'Not needed' }) }
  switch (check.state) {
    case 'open':
      return { tone: 'positive', label: t({ defaultMessage: 'Reachable' }) }
    case 'closed':
      return { tone: 'warning', label: t({ defaultMessage: 'Refused' }) }
    case 'filtered':
      return { tone: 'warning', label: t({ defaultMessage: 'No answer' }) }
    case 'mismatch':
      return { tone: 'warning', label: t({ defaultMessage: "Doesn't fit" }) }
    case 'no_address':
      return { tone: 'neutral', label: t({ defaultMessage: 'No address' }) }
  }
  return { tone: 'neutral', label: t({ defaultMessage: 'Not checked' }) }
}

// What to check for a port in this state, as a whole sentence; '' when there is nothing to do.
export function reachHint(check: ReachPort, host: string, relay: ReachRelay = null): string {
  const family = familyName(check.family)
  const count = relay?.names.length ?? 0
  const names = currentIntl().formatList(relay?.names ?? [])
  if (check.not_needed) {
    return t(
      { defaultMessage: '{count, plural, one {Not needed: mail from other servers arrives through the relay {names}.} other {Not needed: mail from other servers arrives through the relays {names}.}}' },
      { count, names },
    )
  }
  // With a backup MX, mail waits there while this port can't be reached; it is still needed.
  const backup =
    check.port === 25 && relay?.backup && count > 0
      ? ' ' + t({ defaultMessage: '{count, plural, one {Until then, the backup relay {names} keeps mail for your domains.} other {Until then, the backup relays {names} keep mail for your domains.}}' }, { count, names })
      : ''
  switch (check.state) {
    case 'closed':
      return check.port === 25
        ? t({ defaultMessage: 'Other mail servers are refused over {family}, so mail to your domains does not arrive. Open the port in the server’s firewall and, with Docker, check that it is passed on to OwnMail.' }, { family }) + backup
        : t({ defaultMessage: 'Connections over {family} are refused. Open the port in the server’s firewall and, with Docker, check that it is passed on to OwnMail.' }, { family })
    case 'filtered':
      return check.port === 25
        ? t({ defaultMessage: 'Other mail servers get no answer over {family}, so mail to your domains does not arrive. A firewall drops the connections: check the server’s firewall and the one at your hosting provider. Some providers block incoming mail on this port; ask yours.' }, { family }) + backup
        : t({ defaultMessage: 'Connections over {family} get no answer. A firewall drops them: check the server’s firewall and the one at your hosting provider.' }, { family })
    case 'untested':
      return t({ defaultMessage: 'The checking service cannot reach {family} addresses itself, so this was not checked.' }, { family })
    case 'mismatch':
      switch (check.problem) {
        case 'greeting_name':
          return t({ defaultMessage: 'Over {family}, a mail server answers with another name than {host}. Another server may get these connections; check where the port is passed on to.' }, { family, host })
        case 'no_starttls':
          return t({ defaultMessage: 'Over {family}, the connection cannot be encrypted here. Another program may answer on this port; check where the port is passed on to.' }, { family })
        case 'tls':
          return t({ defaultMessage: 'Over {family}, the connection could not be encrypted. Another program may answer on this port; check where the port is passed on to.' }, { family })
        case 'certificate':
          return t({ defaultMessage: 'Over {family}, the certificate does not fit {host}, so mail programs warn or refuse to connect. Check the certificate, or whether a program in front of OwnMail answers with its own.' }, { family, host })
      }
      return t({ defaultMessage: 'Over {family}, another program answers on this port. Check where the port is passed on to, and that no other program uses it.' }, { family })
  }
  return ''
}

// Why a check could not be made, as a sentence.
export function reachError(code: string, host: string): string {
  switch (code) {
    case 'token_refused':
      return t({ defaultMessage: 'The checking service could not confirm that it reached this server at https://{host}. Check that {host} points to this server and that web pages of this name reach OwnMail.' }, { host })
    case 'too_many_requests':
      return t({ defaultMessage: 'The checking service was asked too often. Try again in an hour.' })
    case 'busy':
      return t({ defaultMessage: 'The checking service is busy. Try again in a moment.' })
    case 'no_public_address':
      return t({ defaultMessage: '{host} has no public address the checking service could connect to. Check its A and AAAA records.' }, { host })
    case 'bad_answer':
      return t({ defaultMessage: 'The checking service gave an answer this server does not understand. It may need an update.' })
    case 'invalid_request':
      return t({ defaultMessage: 'The checking service did not accept the request. It may need an update.' })
  }
  return t({ defaultMessage: 'The checking service could not be reached. Check its address in the settings.' })
}

export type ReachRow = { port: number; name: string; checks: ReachPort[] }

// One row per port, IPv4 before IPv6; families without an address are left out of the rows (noAddress names them).
export function reachRows(result: ReachResult): { rows: ReachRow[]; noAddress: string[] } {
  const noAddress = new Set<string>()
  const rows: ReachRow[] = []
  for (const port of REACH_PORTS) {
    const checks = result.checks
      .filter((check) => check.port === port)
      .filter((check) => {
        if (check.state !== 'no_address') return true
        noAddress.add(check.family)
        return false
      })
      .sort((a, b) => a.family.localeCompare(b.family))
    if (checks.length > 0) rows.push({ port, name: reachPortName(port), checks })
  }
  return { rows, noAddress: [...noAddress].sort() }
}

// The summary line: everything reachable, or how many ports need a look.
export function reachSummary(result: ReachResult): ReachBadge & { text: string } {
  const { rows } = reachRows(result)
  const bad = rows.filter((row) => row.checks.some((check) => reachBadge(check).tone === 'warning'))
  if (rows.length === 0) {
    return { tone: 'neutral', label: t({ defaultMessage: 'Not checked' }), text: t({ defaultMessage: 'The checking service found no address to connect to.' }) }
  }
  if (bad.length === 0) {
    return { tone: 'positive', label: t({ defaultMessage: 'Reachable' }), text: t({ defaultMessage: 'Other mail servers and mail programs can reach every port.' }) }
  }
  return {
    tone: 'warning',
    label: t({ defaultMessage: 'Check this' }),
    text: t({ defaultMessage: '{count, plural, one {# port can’t be reached properly from outside.} other {# ports can’t be reached properly from outside.}}' }, { count: bad.length }),
  }
}

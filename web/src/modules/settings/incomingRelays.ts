import { normalizeDomain, validateDomain, type IncomingRelay } from '../../shared/settings/index.ts'
import { currentIntl, t } from '../../shared/i18n/index.ts'

// What the form holds for one relay: everything as typed.
export type IncomingRelayDraft = { name: string; networks: string; mxHosts: string; backup: boolean }

export type IncomingRelayErrors = { name?: string; networks?: string; mxHosts?: string }

export const emptyIncomingRelay = (): IncomingRelayDraft => ({ name: '', networks: '', mxHosts: '', backup: false })

export function incomingRelayDraft(relay: IncomingRelay): IncomingRelayDraft {
  return { name: relay.name, networks: relay.networks.join('\n'), mxHosts: relay.mx_hosts.join('\n'), backup: relay.backup }
}

const split = (value: string) => value.split(/[\s,]+/).filter(Boolean)

const IPV4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/
const IPV6 = /^[0-9a-f:.]+$/i

// The widest networks the server takes: anyone in a wider one could pretend to send for anybody.
const WIDEST_V4 = 16
const WIDEST_V6 = 32

// networkProblem tells what is wrong with one address or network, or null.
export function networkProblem(input: string): string | null {
  const [address, bits, ...rest] = input.trim().toLowerCase().split('/')
  const v6 = address.includes(':')
  const valid = rest.length === 0 && (v6 ? IPV6.test(address) && address.split('::').length <= 2 : IPV4.test(address))
  const size = bits === undefined ? (v6 ? 128 : 32) : /^\d{1,3}$/.test(bits) ? Number(bits) : -1
  if (!valid || size < 0 || size > (v6 ? 128 : 32)) {
    return t({ defaultMessage: '{value} is not an address or a network like 203.0.113.0/24.' }, { value: input.trim() })
  }
  const widest = v6 ? WIDEST_V6 : WIDEST_V4
  if (size < widest) {
    return t(
      { defaultMessage: '{value} is too wide: anyone in it could pretend to send for anybody. Use at most /{widest}.' },
      { value: input.trim(), widest },
    )
  }
  return null
}

export function incomingRelayErrors(draft: IncomingRelayDraft, others: IncomingRelayDraft[]): IncomingRelayErrors {
  const errors: IncomingRelayErrors = {}
  const name = draft.name.trim()
  if (!name) errors.name = t({ defaultMessage: 'Give the relay a name, like the provider it belongs to.' })
  else if (others.some((other) => other.name.trim().toLowerCase() === name.toLowerCase())) {
    errors.name = t({ defaultMessage: 'Another relay already has this name.' })
  }
  const networks = split(draft.networks)
  if (networks.length === 0) errors.networks = t({ defaultMessage: 'Enter at least one address the relay connects from.' })
  for (const network of networks) {
    const problem = networkProblem(network)
    if (problem) {
      errors.networks = problem
      break
    }
  }
  for (const host of split(draft.mxHosts)) {
    const problem = validateDomain(host)
    if (problem) {
      errors.mxHosts = problem
      break
    }
  }
  return errors
}

// The request for one relay; "backup" only counts with server names.
export function incomingRelayInput(draft: IncomingRelayDraft): IncomingRelay {
  const mx = [...new Set(split(draft.mxHosts).map(normalizeDomain))]
  return { name: draft.name.trim(), networks: split(draft.networks), mx_hosts: mx, backup: draft.backup && mx.length > 0 }
}

// The relays as one line on the settings page.
export function incomingRelaysText(relays: IncomingRelay[]): string {
  if (relays.length === 0) return t({ defaultMessage: 'Directly from the sending servers' })
  return t({ defaultMessage: 'Through {relays}' }, { relays: currentIntl().formatList(relays.map((relay) => relay.name)) })
}

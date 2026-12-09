import type { MailRelay, RelayInput } from './api.ts'
import { validateDomain } from './rules.ts'
import { t } from '../i18n/index.ts'

// What the relay form holds: everything as typed.
export type RelayDraft = { host: string; port: string; username: string; password: string }

export type RelayErrors = { host?: string; port?: string; password?: string; form?: string }

// The saved password is only kept for the same server and user name.
export function keepsPassword(draft: RelayDraft, saved: MailRelay | null): boolean {
  return (
    saved !== null &&
    saved.password_set &&
    draft.host.trim().toLowerCase().replace(/\.$/, '') === saved.host &&
    draft.username.trim() === saved.username
  )
}

export function relayDraftErrors(draft: RelayDraft, saved: MailRelay | null): RelayErrors {
  const errors: RelayErrors = {}
  const host = draft.host.trim()
  if (!host) errors.host = t({ defaultMessage: 'Enter the server mail is sent through.' })
  else {
    const problem = validateDomain(host)
    if (problem) errors.host = problem
  }
  const port = Number(draft.port.trim())
  if (!/^\d+$/.test(draft.port.trim()) || port < 1 || port > 65535) errors.port = t({ defaultMessage: 'Enter a port between 1 and 65535, usually 465 or 587.' })
  if (draft.username.trim() && !draft.password && !keepsPassword(draft, saved)) errors.password = t({ defaultMessage: 'Enter the password for this user.' })
  return errors
}

// The request: the password only when one was typed (else the saved one is kept).
export function relayInput(draft: RelayDraft): RelayInput {
  const input: RelayInput = { host: draft.host.trim(), port: Number(draft.port.trim()), username: draft.username.trim() }
  if (draft.password) input.password = draft.password
  return input
}

// The relay as one line on the settings page.
export function relayText(relay: MailRelay | null): string {
  if (!relay) return t({ defaultMessage: 'Directly to the receiving servers' })
  return relay.username
    ? t({ defaultMessage: 'Through {host}:{port} as {user}' }, { host: relay.host, port: String(relay.port), user: relay.username })
    : t({ defaultMessage: 'Through {host}:{port}' }, { host: relay.host, port: String(relay.port) })
}

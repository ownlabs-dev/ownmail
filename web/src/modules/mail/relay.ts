import type { MailRelay } from '../../shared/settings/index.ts'
import { t } from '../../shared/i18n/index.ts'

// domainRelayText is the domain's relay as one line: its own server, or the server's setting.
export function domainRelayText(relay: MailRelay | null): string {
  if (!relay) return t({ defaultMessage: 'Like the other domains, as set for the whole server.' })
  return relay.username
    ? t({ defaultMessage: 'Through {host}:{port} as {user}' }, { host: relay.host, port: String(relay.port), user: relay.username })
    : t({ defaultMessage: 'Through {host}:{port}' }, { host: relay.host, port: String(relay.port) })
}

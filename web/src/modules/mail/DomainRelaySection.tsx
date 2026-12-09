import { Button } from '@ui-sdk/react/button'
import { hrefFor } from '../../shared/routing/index.ts'
import { Section } from '../../shared/ui/index.ts'
import { domainRelayText } from './relay.ts'
import type { MailDomain } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

// DomainRelaySection shows whether the domain sends its mail to other servers through a server of its own (for
// example its provider's) and links to the page that sets it.
export function DomainRelaySection({ mail }: { mail: MailDomain }) {
  const relay = mail.relay ?? null
  return (
    <Section
      title={t({ defaultMessage: 'Server for outgoing mail' })}
      description={t({ defaultMessage: 'Mail from {domain} to other servers can go through a server of your mail provider, for example when the provider asks for it. Other domains are not affected.' }, { domain: mail.domain })}
      actions={
        <Button render={<a href={hrefFor('domains', mail.domain, 'relay')} />}>
          {relay ? t({ defaultMessage: 'Change' }) : t({ defaultMessage: 'Set up' })}
        </Button>
      }
    >
      <p className="mail-relay-current">{domainRelayText(relay)}</p>
    </Section>
  )
}

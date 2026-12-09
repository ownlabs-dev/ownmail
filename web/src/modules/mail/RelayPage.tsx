import { errorMessage } from '../../shared/api/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { useMutation, useQuery } from '../../shared/query/index.ts'
import { hrefFor } from '../../shared/routing/index.ts'
import { RelayEditor, type RelayInput } from '../../shared/settings/index.ts'
import { ArrowLeftIcon, ErrorState, LoadingState, PageHeader } from '../../shared/ui/index.ts'
import { getMailDomain, setMailDomainRelay, testMailDomainRelay } from './api.ts'
import { goBack } from './links.ts'
import { saved } from './mailboxActions.tsx'
import { mailKeys } from './queries.ts'
import { t } from '../../shared/i18n/index.ts'

// #/domains/<domain>/relay: the server the domain's mail to other servers goes through, tested before saving,
// or removed so it goes out like that of the other domains.
export function RelayPage({ domain }: { domain: string }) {
  const title = t({ defaultMessage: 'Server for outgoing mail' })
  usePageTitle(`${title} · ${domain}`)
  const mail = useQuery({ queryKey: mailKeys.domain(domain), queryFn: () => getMailDomain(domain) })
  const save = useMutation({ mutationFn: (relay: RelayInput) => setMailDomainRelay(domain, relay) })
  const test = useMutation({ mutationFn: (relay: RelayInput) => testMailDomainRelay(domain, relay) })
  const domainHref = hrefFor('domains', domain, 'settings')
  const leave = () => goBack(domainHref)

  if (mail.status === 'pending') return <LoadingState label={t({ defaultMessage: 'Loading the domain…' })} />
  if (mail.status === 'error') {
    return <ErrorState title={t({ defaultMessage: "Couldn't load the domain" })} message={errorMessage(mail.error)} onRetry={() => mail.refetch()} />
  }
  const current = mail.data.relay ?? null
  return (
    <>
      <PageHeader
        back={
          <a className="inline-link" href={domainHref}>
            <ArrowLeftIcon />
            {domain}
          </a>
        }
        title={title}
        description={t({ defaultMessage: 'Mail from {domain} to other servers goes through this server instead of directly or through the server set for all domains. Add this server to the SPF record of {domain} as your provider describes. Mail forwarded from outside, bounces and other domains are not affected.' }, { domain })}
      />
      <div className="section mail-page-form">
        <RelayEditor
          saved={current}
          busy={save.isPending || test.isPending}
          testing={test.isPending}
          saving={save.isPending}
          onCancel={leave}
          test={(relay) => test.mutateAsync(relay)}
          save={async (relay) => {
            await saved(() => save.mutateAsync(relay), t({ defaultMessage: 'Mail from {domain} to other servers now goes through {host}.' }, { domain, host: relay.host }))
            leave()
          }}
          remove={
            current
              ? {
                  label: t({ defaultMessage: 'Stop using it' }),
                  run: async () => {
                    await saved(() => save.mutateAsync({ host: '', port: 0, username: '' }), t({ defaultMessage: 'Mail from {domain} now goes out like that of the other domains.' }, { domain }))
                    leave()
                  },
                }
              : undefined
          }
        />
      </div>
    </>
  )
}

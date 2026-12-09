import { Button } from '@ui-sdk/react/button'
import { errorMessage } from '../../shared/api/index.ts'
import { formatDateTime } from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, useQueryClient, wentThrough } from '../../shared/query/index.ts'
import { hrefFor } from '../../shared/routing/index.ts'
import { ErrorState, LoadingState, Section, StatusBadge } from '../../shared/ui/index.ts'
import { getReach, reachKey, startReach, type ReachCheck, type ReachRelay, type ReachResult } from './api.ts'
import { familyName, reachBadge, reachError, reachHint, reachRows, reachSummary } from './reach.ts'

// Whether the mail ports can be reached from the Internet: a checking service on another machine connects to them
// when an admin asks. While it runs, the page asks every two seconds.
export function ReachSection() {
  const queryClient = useQueryClient()
  // Asks a service outside OwnMail: changes don't wait for it.
  const reach = useQuery({
    queryKey: reachKey,
    queryFn: getReach,
    meta: { slow: true },
    refetchInterval: (query) => (query.state.data?.running ? 2_000 : false),
  })
  const start = useMutation({ mutationFn: startReach, meta: { errorToast: true } })

  async function check() {
    const change = start.mutateAsync()
    if (await wentThrough(change)) queryClient.setQueryData(reachKey, await change)
  }

  const description = t({ defaultMessage: 'Whether other mail servers and mail programs can connect to this server from the Internet. The server can’t see this from the inside: a firewall or a missing port forwarding look fine from here.' })
  if (reach.status === 'pending') {
    return (
      <Section title={t({ defaultMessage: 'Reachable from outside' })} description={description}>
        <LoadingState label={t({ defaultMessage: 'Loading the last check…' })} />
      </Section>
    )
  }
  if (reach.status === 'error') {
    return (
      <Section title={t({ defaultMessage: 'Reachable from outside' })} description={description}>
        <ErrorState title={t({ defaultMessage: 'The last check could not be loaded' })} message={errorMessage(reach.error)} onRetry={() => reach.refetch()} />
      </Section>
    )
  }
  const data = reach.data
  const canRun = data.available && data.configured
  return (
    <Section
      title={t({ defaultMessage: 'Reachable from outside' })}
      description={description}
      actions={
        canRun ? (
          <Button
            data-variant={data.result ? undefined : 'solid'}
            disabled={data.running}
            pendingAnnouncement={t({ defaultMessage: 'Starting the check' })}
            onClick={() => void check()}
          >
            {data.result ? t({ defaultMessage: 'Check again' }) : t({ defaultMessage: 'Check from outside' })}
          </Button>
        ) : undefined
      }
    >
      <ReachBody data={data} />
    </Section>
  )
}

function ReachBody({ data }: { data: ReachCheck }) {
  if (!data.available) {
    return <p className="muted">{t({ defaultMessage: 'Checking from outside is turned off on this server.' })}</p>
  }
  return (
    <div className="reach">
      {!data.configured ? (
        <p className="muted">
          {t({ defaultMessage: 'Not set up yet: no checking service is set.' })}{' '}
          <a className="inline-link" href={hrefFor('settings')}>
            {t({ defaultMessage: 'Set one in the settings' })}
          </a>
        </p>
      ) : null}
      {data.running ? <LoadingState label={t({ defaultMessage: 'Checking from outside… This takes up to a minute.' })} /> : null}
      {data.result && !data.running ? <ReachResultView result={data.result} service={data.service ?? ''} relay={data.incoming_relay ?? null} /> : null}
      {data.configured && !data.result && !data.running ? (
        <p className="muted">
          {t({ defaultMessage: 'The checking service {service} gets the name of this server and connects to its mail ports. Nothing is sent before you start the check.' }, { service: data.service })}
        </p>
      ) : null}
    </div>
  )
}

function ReachResultView({ result, service, relay }: { result: ReachResult; service: string; relay: ReachRelay }) {
  const when = formatDateTime(result.finished)
  const footer = service
    ? t({ defaultMessage: 'Checked {when} for {host} by {service}.' }, { when, host: result.host, service })
    : t({ defaultMessage: 'Checked {when} for {host}.' }, { when, host: result.host })
  if (result.error) {
    return (
      <>
        <p>
          <StatusBadge tone="neutral">{t({ defaultMessage: "Couldn't check" })}</StatusBadge> {reachError(result.error, result.host)}
        </p>
        <p className="muted reach-footer">{footer}</p>
      </>
    )
  }
  const summary = reachSummary(result)
  const { rows, noAddress } = reachRows(result)
  return (
    <>
      <p>
        <StatusBadge tone={summary.tone}>{summary.label}</StatusBadge> {summary.text}
      </p>
      {rows.length > 0 ? (
        <ul className="mail-health-list" aria-label={t({ defaultMessage: 'Ports reached from outside' })}>
          {rows.map((row) => (
            <li key={row.port} className="mail-health-item">
              <div className="mail-health-row">
                <span className="mail-health-title">
                  {row.name} <span className="muted">{t({ defaultMessage: 'port {port}' }, { port: String(row.port) })}</span>
                </span>
                <span className="reach-badges">
                  {row.checks.map((check) => {
                    const badge = reachBadge(check)
                    return (
                      <StatusBadge key={check.family} tone={badge.tone}>
                        {t({ defaultMessage: '{family}: {state}' }, { family: familyName(check.family), state: badge.label })}
                      </StatusBadge>
                    )
                  })}
                </span>
              </div>
              {/* The same sentence for both families (port 25 not needed) is said once. */}
              {[...new Set(row.checks.map((check) => reachHint(check, result.host, relay)).filter(Boolean))].map((hint) => (
                <p key={hint} className="muted">
                  {hint}
                </p>
              ))}
            </li>
          ))}
        </ul>
      ) : null}
      {noAddress.map((family) => (
        <p key={family} className="muted">
          {t({ defaultMessage: '{host} has no {family} address, so nothing was checked over {family}.' }, { host: result.host, family: familyName(family) })}
        </p>
      ))}
      <p className="muted reach-footer">{footer}</p>
    </>
  )
}

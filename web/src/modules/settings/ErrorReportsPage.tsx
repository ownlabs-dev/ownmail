import { Field, FieldDescription, FieldLabel } from '@ui-sdk/react/field'
import { Switch, SwitchThumb } from '@ui-sdk/react/switch'
import { errorMessage } from '../../shared/api/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, useQueryClient } from '../../shared/query/index.ts'
import { guideHref } from '../../shared/routing/index.ts'
import { ErrorState, LoadingState, Section } from '../../shared/ui/index.ts'
import {
  errorReportsKey,
  getErrorReports,
  kindLabel,
  setErrorReports,
  shortFile,
  shortFunction,
  type ErrorReport,
  type ErrorReportsInfo,
} from './errorReports.ts'

const DOCS = guideHref('ErrorReports')

function ChoiceSection({ info }: { info: ErrorReportsInfo }) {
  const queryClient = useQueryClient()
  const save = useMutation({ mutationFn: setErrorReports, meta: { errorToast: true } })
  async function toggle(next: boolean) {
    const result = await save.mutateAsync(next).catch(() => null)
    if (result) queryClient.setQueryData(errorReportsKey, result)
  }
  let note: string
  if (!info.available) {
    note = t({ defaultMessage: 'This version of OwnMail can’t send error reports. Only published versions can.' })
  } else if (info.locked) {
    note = t({ defaultMessage: 'Turned off when the server was started, so it can’t be turned on here.' })
  } else if (info.state === 'undecided') {
    note = t({ defaultMessage: 'Not chosen yet, so nothing is sent.' })
  } else {
    note = t({ defaultMessage: 'You can change this at any time. Turning it on again gives this server a new random id.' })
  }
  return (
    <Section
      title={t({ defaultMessage: 'Error reports' })}
      description={t({
        defaultMessage:
          'When something goes wrong inside OwnMail, it can tell its developers where in the program it happened, so it gets fixed. Nothing about your mail, your domains or the people using this server is sent.',
      })}
    >
      <Field className="setting-switch">
        <Switch
          checked={info.state === 'on'}
          disabled={!info.available || info.locked || save.isPending}
          onCheckedChange={(next) => toggle(next === true)}
        >
          <SwitchThumb />
        </Switch>
        <div className="choice-text">
          <FieldLabel>{t({ defaultMessage: 'Send anonymous error reports' })}</FieldLabel>
          <FieldDescription>{note}</FieldDescription>
        </div>
      </Field>
      <p>
        <a href={DOCS} target="_blank" rel="noreferrer">
          {t({ defaultMessage: 'More about error reports' })}
        </a>
      </p>
    </Section>
  )
}

function ExampleSection({ report }: { report: ErrorReport }) {
  const frames = report.frames ?? []
  return (
    <Section
      title={t({ defaultMessage: 'What a report holds' })}
      description={t({ defaultMessage: 'An example from this server. A report holds these parts and nothing else.' })}
    >
      <dl className="report-example">
        <dt>{t({ defaultMessage: 'What happened' })}</dt>
        <dd>{kindLabel(report.kind)}</dd>
        <dt>{t({ defaultMessage: 'Kind of error' })}</dt>
        <dd data-mono="">
          {report.type}
          {report.detail ? ` · ${report.detail}` : null}
        </dd>
        <dt>{t({ defaultMessage: 'Where in the program' })}</dt>
        <dd>
          <ol className="report-frames">
            {frames.map((frame, index) => (
              <li key={index} data-mono="">
                {shortFunction(frame.function)} <span className="muted">{shortFile(frame.file, frame.line)}</span>
              </li>
            ))}
          </ol>
        </dd>
        <dt>{t({ defaultMessage: 'Version' })}</dt>
        <dd data-mono="">{report.version}</dd>
        <dt>{t({ defaultMessage: 'System' })}</dt>
        <dd data-mono="">{report.system}</dd>
        <dt>{t({ defaultMessage: 'Random id of this server' })}</dt>
        {report.installation ? <dd data-mono="">{report.installation}</dd> : <dd>{t({ defaultMessage: 'Made when reports are turned on' })}</dd>}
      </dl>
      <p className="muted">
        {t({
          defaultMessage:
            'Never sent: what the error said, addresses, names of domains or of this server, contents of mail, calendars or contacts, and anything from the requests to this server. The kind of error only names a type from the program, plus the system’s own words for errors such as a full disk.',
        })}
      </p>
    </Section>
  )
}

export function ErrorReportsSection() {
  const reports = useQuery({ queryKey: errorReportsKey, queryFn: getErrorReports })
  if (reports.status === 'pending') return <LoadingState label={t({ defaultMessage: 'Loading error reports…' })} />
  if (reports.status === 'error') {
    return (
      <ErrorState
        title={t({ defaultMessage: "Couldn't load the error reports" })}
        message={errorMessage(reports.error)}
        onRetry={() => reports.refetch()}
      />
    )
  }
  const info = reports.data
  return (
    <>
      <ChoiceSection info={info} />
      {info.example ? <ExampleSection report={info.example} /> : null}
    </>
  )
}

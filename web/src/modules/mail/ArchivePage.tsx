import { Button } from '@ui-sdk/react/button'
import { Field, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { useEffect, useState, type FormEvent } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { formatDateTime } from '../../shared/format/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { hrefFor } from '../../shared/routing/index.ts'
import { ArrowLeftIcon, EmptyState, ErrorState, LoadingState, PageHeader } from '../../shared/ui/index.ts'
import { archivedMessageHref, archiveExportHref, searchArchive } from './api.ts'
import { directionText } from './archive.ts'
import { formatBytes } from './rules.ts'
import type { ArchiveEntry, ArchiveQuery } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

type State =
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | { status: 'done'; entries: ArchiveEntry[]; next?: string; more: boolean }

// ArchivePage searches the archive of a domain: when, from whom, to whom, the subject; each message can be
// downloaded, and what matches downloaded as a whole. Every search and download is recorded in the activity
// log, since it shows other people's mail.
export function ArchivePage({ domain }: { domain: string }) {
  const title = t({ defaultMessage: 'Archive' })
  usePageTitle(`${title} · ${domain}`)
  const [form, setForm] = useState<ArchiveQuery>({ text: '', after: '', before: '' })
  const [query, setQuery] = useState<ArchiveQuery>({ text: '', after: '', before: '' })
  const [state, setState] = useState<State>({ status: 'loading' })

  useEffect(() => {
    let live = true
    searchArchive(domain, query)
      .then((r) => live && setState({ status: 'done', entries: r.entries, next: r.next, more: false }))
      .catch((failure) => live && setState({ status: 'error', message: errorMessage(failure) }))
    return () => {
      live = false
    }
  }, [domain, query])

  function search(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setState({ status: 'loading' })
    setQuery({ ...form })
  }

  async function more() {
    if (state.status !== 'done' || !state.next) return
    setState({ ...state, more: true })
    try {
      const r = await searchArchive(domain, query, state.next)
      setState({ status: 'done', entries: [...state.entries, ...r.entries], next: r.next, more: false })
    } catch (failure) {
      setState({ status: 'error', message: errorMessage(failure) })
    }
  }

  const domainHref = hrefFor('domains', domain, 'settings')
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
        description={t({ defaultMessage: 'Copies of the mail that reached or left the mailboxes of {domain}. Every search and download is recorded in the activity log.' }, { domain })}
      />
      <form className="section mail-archive-search" onSubmit={search} role="search">
        <Field name="q">
          <FieldLabel>{t({ defaultMessage: 'Sender, recipient, subject or mailbox' })}</FieldLabel>
          <Input value={form.text} maxLength={200} onChange={(e) => setForm({ ...form, text: e.target.value })} />
        </Field>
        <Field name="after">
          <FieldLabel>{t({ defaultMessage: 'From' })}</FieldLabel>
          <Input type="date" value={form.after} onChange={(e) => setForm({ ...form, after: e.target.value })} />
        </Field>
        <Field name="before">
          <FieldLabel>{t({ defaultMessage: 'Until' })}</FieldLabel>
          <Input type="date" value={form.before} onChange={(e) => setForm({ ...form, before: e.target.value })} />
        </Field>
        <div className="mail-archive-search-actions">
          <Button type="submit" data-variant="solid">
            {t({ defaultMessage: 'Search' })}
          </Button>
        </div>
      </form>
      {state.status === 'loading' ? <LoadingState label={t({ defaultMessage: 'Searching the archive…' })} /> : null}
      {state.status === 'error' ? <ErrorState title={t({ defaultMessage: "Couldn't search the archive" })} message={state.message} onRetry={() => setQuery({ ...query })} /> : null}
      {state.status === 'done' && state.entries.length === 0 ? (
        <EmptyState title={t({ defaultMessage: 'Nothing found' })} description={t({ defaultMessage: 'No kept message matches. Mail is only kept from the moment the archive was turned on.' })} />
      ) : null}
      {state.status === 'done' && state.entries.length > 0 ? (
        <section className="section">
          <div className="mail-archive-head">
            <p className="muted">
              {state.next
                ? t({ defaultMessage: 'The newest {count} that match.' }, { count: state.entries.length })
                : t({ defaultMessage: '{count, plural, one {# message} other {# messages}} match.' }, { count: state.entries.length })}
            </p>
            <Button render={<a href={archiveExportHref(domain, query)} download />}>{t({ defaultMessage: 'Download all that match' })}</Button>
          </div>
          <ul className="mail-archive-list">
            {state.entries.map((entry) => (
              <li key={entry.id} className="mail-archive-row">
                <div className="mail-archive-main">
                  <span className="mail-archive-subject">{entry.subject || t({ defaultMessage: '(no subject)' })}</span>
                  <span className="muted">
                    {entry.direction === 'out'
                      ? t({ defaultMessage: '{mailbox} to {recipients}' }, { mailbox: entry.mailbox, recipients: entry.recipients.join(', ') })
                      : t({ defaultMessage: '{sender} to {mailbox}' }, { sender: entry.sender || '?', mailbox: entry.mailbox })}
                  </span>
                </div>
                <div className="mail-archive-meta">
                  <span className="mail-archive-direction" data-direction={entry.direction}>{directionText(entry)}</span>
                  <span className="muted">{formatDateTime(entry.archived)}</span>
                  <span className="muted">{formatBytes(entry.size)}</span>
                  <a className="inline-link" href={archivedMessageHref(domain, entry.id)} download>
                    {t({ defaultMessage: 'Download' })}
                    <span className="visually-hidden"> {entry.subject}</span>
                  </a>
                </div>
              </li>
            ))}
          </ul>
          {state.next ? (
            <div className="form-actions">
              <Button disabled={state.more} onClick={() => void more()}>
                {state.more ? t({ defaultMessage: 'Loading…' }) : t({ defaultMessage: 'Show more' })}
              </Button>
            </div>
          ) : null}
        </section>
      ) : null}
    </>
  )
}

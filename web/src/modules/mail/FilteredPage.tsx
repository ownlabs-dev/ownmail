import { Button } from '@ui-sdk/react/button'
import { Field, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { toast } from '@ui-sdk/react/toast'
import { useEffect, useState, type FormEvent } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { formatDateTime } from '../../shared/format/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { useMutation } from '../../shared/query/index.ts'
import { EmptyState, ErrorState, LoadingState, PageHeader, StatusBadge } from '../../shared/ui/index.ts'
import { moveFilteredToInbox, searchFiltered } from './api.ts'
import type { FilteredEntry } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

type State =
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | { status: 'done'; entries: FilteredEntry[]; next?: string; more: boolean }

// FilteredPage lists the mail of a domain that was refused or went to Junk in the last 30 days: when, to and from
// whom, the subject and why, never the content. Mail in Junk can be moved to the inbox, which also teaches the
// mailbox's filter. Every look and every move is recorded in the activity log.
export function FilteredPage({ domain }: { domain: string }) {
  const title = t({ defaultMessage: 'Filtered mail' })
  usePageTitle(`${title} · ${domain}`)
  const [text, setText] = useState('')
  const [query, setQuery] = useState('')
  const [state, setState] = useState<State>({ status: 'loading' })
  const move = useMutation({ mutationFn: (id: string) => moveFilteredToInbox(domain, id) })

  useEffect(() => {
    let live = true
    searchFiltered(domain, query)
      .then((r) => live && setState({ status: 'done', entries: r.entries, next: r.next, more: false }))
      .catch((failure) => live && setState({ status: 'error', message: errorMessage(failure) }))
    return () => {
      live = false
    }
  }, [domain, query])

  function search(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setState({ status: 'loading' })
    setQuery(text.trim())
  }

  async function more() {
    if (state.status !== 'done' || !state.next) return
    setState({ ...state, more: true })
    try {
      const r = await searchFiltered(domain, query, state.next)
      setState({ status: 'done', entries: [...state.entries, ...r.entries], next: r.next, more: false })
    } catch (failure) {
      setState({ status: 'error', message: errorMessage(failure) })
    }
  }

  async function toInbox(entry: FilteredEntry) {
    try {
      const moved = await move.mutateAsync(entry.id)
      if (state.status === 'done') setState({ ...state, entries: state.entries.map((e) => (e.id === moved.id ? moved : e)) })
      toast.success(t({ defaultMessage: 'The message is now in the inbox of {address}.' }, { address: entry.recipient }))
    } catch (failure) {
      toast.error(errorMessage(failure))
    }
  }

  return (
    <>
      <PageHeader
        title={title}
        description={t(
          { defaultMessage: 'Mail to {domain} that was refused or went to Junk in the last 30 days, without its content. Every look is recorded in the activity log.' },
          { domain },
        )}
      />
      <form className="section mail-archive-search" onSubmit={search} role="search">
        <Field name="q">
          <FieldLabel>{t({ defaultMessage: 'Sender, recipient or subject' })}</FieldLabel>
          <Input value={text} maxLength={200} onChange={(e) => setText(e.target.value)} />
        </Field>
        <div className="mail-archive-search-actions">
          <Button type="submit" data-variant="solid">
            {t({ defaultMessage: 'Search' })}
          </Button>
        </div>
      </form>
      {state.status === 'loading' ? <LoadingState label={t({ defaultMessage: 'Loading filtered mail…' })} /> : null}
      {state.status === 'error' ? <ErrorState title={t({ defaultMessage: "Couldn't load the filtered mail" })} message={state.message} onRetry={() => setQuery(`${query}`)} /> : null}
      {state.status === 'done' && state.entries.length === 0 ? (
        <EmptyState title={t({ defaultMessage: 'Nothing found' })} description={t({ defaultMessage: 'No mail to this domain was refused or put in Junk in the last 30 days.' })} />
      ) : null}
      {state.status === 'done' && state.entries.length > 0 ? (
        <section className="section">
          <ul className="mail-archive-list" aria-label={t({ defaultMessage: 'Filtered mail' })}>
            {state.entries.map((entry) => (
              <li key={entry.id} className="mail-archive-row">
                <div className="mail-archive-main">
                  <span className="mail-archive-subject">{entry.subject || t({ defaultMessage: '(no subject)' })}</span>
                  <span className="muted">
                    {t({ defaultMessage: '{sender} to {recipient}' }, { sender: entry.from || entry.sender || t({ defaultMessage: 'an unknown sender' }), recipient: entry.recipient })}
                  </span>
                  <span className="muted mail-filtered-why">{entry.reasons}</span>
                </div>
                <div className="mail-archive-meta">
                  {entry.outcome === 'refused' ? (
                    <StatusBadge tone="warning">{t({ defaultMessage: 'Refused' })}</StatusBadge>
                  ) : entry.moved ? (
                    <StatusBadge tone="positive">{t({ defaultMessage: 'Moved to the inbox' })}</StatusBadge>
                  ) : (
                    <StatusBadge tone="neutral">{t({ defaultMessage: 'In Junk' })}</StatusBadge>
                  )}
                  <span className="muted">{formatDateTime(entry.at)}</span>
                  {entry.movable ? (
                    <Button onClick={() => void toInbox(entry)} disabled={move.isPending}>
                      {t({ defaultMessage: 'Move to inbox' })}
                      <span className="visually-hidden"> {t({ defaultMessage: 'the message {subject}', description: 'Hidden words after a button label, for screen readers' }, { subject: entry.subject })}</span>
                    </Button>
                  ) : null}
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

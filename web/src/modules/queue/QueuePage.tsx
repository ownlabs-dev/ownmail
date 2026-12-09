import { Button } from '@ui-sdk/react/button'
import { Checkbox, CheckboxIndicator } from '@ui-sdk/react/checkbox'
import { Field, FieldLabel } from '@ui-sdk/react/field'
import { toast } from '@ui-sdk/react/toast'
import { useState } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { AREA } from '../../shared/areas/index.ts'
import { formatDateTime } from '../../shared/format/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { currentIntl, t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, wentThrough } from '../../shared/query/index.ts'
import { EmptyState, ErrorState, FormDialog, LoadingState, PageHeader, Section } from '../../shared/ui/index.ts'
import { listQueue, queueKey, removeQueued, retryQueued, retryQueueDomain, type QueuedMessage, type QueueRetried } from './api.ts'
import { destinations, summary } from './queue.ts'

function senderName(message: QueuedMessage): string {
  return message.sender || t({ defaultMessage: 'this mail server (a delivery report)' })
}

function retriedToast(r: QueueRetried) {
  if (r.recipients === 0) toast.success(t({ defaultMessage: 'It is being sent right now.' }))
  else toast.success(t({ defaultMessage: '{count, plural, one {# message is being sent again now.} other {# messages are being sent again now.}}' }, { count: r.messages }))
}

// QueuePage lists the mail waiting to be sent to other servers: from and to whom, since when, how often it was
// tried and what the receiving server answered last, never the content. Messages can be tried again at once, one
// at a time or all to one domain, or removed, telling the sender or not.
export function QueuePage() {
  usePageTitle(AREA.queue)
  const queue = useQuery({ queryKey: queueKey, queryFn: listQueue, meta: { slow: true }, refetchInterval: 30_000 })
  const retryOne = useMutation({ mutationFn: retryQueued, meta: { errorToast: true } })
  const retryDomain = useMutation({ mutationFn: retryQueueDomain, meta: { errorToast: true } })
  const [removing, setRemoving] = useState<QueuedMessage | null>(null)

  async function retry(message: QueuedMessage) {
    const change = retryOne.mutateAsync(message.id)
    if (await wentThrough(change)) retriedToast(await change)
  }

  async function retryTo(domain: string) {
    const change = retryDomain.mutateAsync(domain)
    if (await wentThrough(change)) retriedToast(await change)
  }

  const header = (
    <PageHeader
      title={AREA.queue}
      description={t({
        defaultMessage:
          'Mail that could not be delivered yet. It is tried again by itself for up to 5 days; after that, the sender gets a notice that it was not delivered. The content of the messages is never shown here.',
      })}
    />
  )
  if (queue.status === 'pending') {
    return (
      <>
        {header}
        <LoadingState label={t({ defaultMessage: 'Loading the mail waiting to be sent…' })} />
      </>
    )
  }
  if (queue.status === 'error') {
    return (
      <>
        {header}
        <ErrorState title={t({ defaultMessage: "Couldn't load the mail waiting to be sent" })} message={errorMessage(queue.error)} onRetry={() => queue.refetch()} />
      </>
    )
  }
  const { messages, total } = queue.data
  if (messages.length === 0) {
    return (
      <>
        {header}
        <EmptyState title={t({ defaultMessage: 'Nothing is waiting' })} description={t({ defaultMessage: 'All mail was delivered to the other servers.' })} />
      </>
    )
  }
  const places = destinations(messages)
  const busy = retryOne.isPending || retryDomain.isPending
  return (
    <>
      {header}
      <Section title={t({ defaultMessage: 'Where it should go' })} description={t({ defaultMessage: 'Once the receiving side has fixed a problem, try all its mail again at once.' })}>
        <ul className="queue-list" aria-label={t({ defaultMessage: 'Where it should go' })}>
          {places.map((place) => (
            <li key={place.domain} className="queue-row">
              <div className="queue-main">
                <h3 className="queue-title">{place.domain}</h3>
                <span className="muted">{t({ defaultMessage: '{count, plural, one {# message waiting} other {# messages waiting}}' }, { count: place.messages })}</span>
                {place.lastAnswer ? <span className="muted queue-answer">{place.lastAnswer}</span> : null}
              </div>
              <div className="queue-actions">
                <Button disabled={busy} onClick={() => void retryTo(place.domain)}>
                  {t({ defaultMessage: 'Try all again now' })}
                  <span className="visually-hidden"> {t({ defaultMessage: 'to {domain}', description: 'Hidden words after a button label, for screen readers' }, { domain: place.domain })}</span>
                </Button>
              </div>
            </li>
          ))}
        </ul>
      </Section>
      <Section
        title={t({ defaultMessage: 'Messages' })}
        description={
          total > messages.length
            ? t({ defaultMessage: 'The oldest {shown, number} of {total, number}.' }, { shown: messages.length, total })
            : t({ defaultMessage: '{count, plural, one {# message, the oldest first.} other {# messages, the oldest first.}}' }, { count: total })
        }
      >
        <ul className="queue-list" aria-label={t({ defaultMessage: 'Messages' })}>
          {messages.map((message) => {
            const s = summary(message)
            const to = currentIntl().formatList(message.recipients.map((r) => r.address))
            return (
              <li key={message.id} className="queue-row">
                <div className="queue-main">
                  <h3 className="queue-title">{t({ defaultMessage: 'From {sender}' }, { sender: senderName(message) })}</h3>
                  <span className="muted queue-to">{t({ defaultMessage: 'To {recipients}' }, { recipients: to })}</span>
                  <dl className="queue-facts">
                    <div>
                      <dt>{t({ defaultMessage: 'Waiting since' })}</dt>
                      <dd>{formatDateTime(message.queued)}</dd>
                    </div>
                    <div>
                      <dt>{t({ defaultMessage: 'Tries' })}</dt>
                      <dd>{s.attempts.toLocaleString(currentIntl().locale)}</dd>
                    </div>
                    <div>
                      <dt>{t({ defaultMessage: 'Next try' })}</dt>
                      <dd>{s.nextTry ? formatDateTime(s.nextTry) : '—'}</dd>
                    </div>
                  </dl>
                  <span className="muted queue-answer">
                    {s.lastAnswer
                      ? t({ defaultMessage: 'Last answer: {answer}' }, { answer: s.lastAnswer })
                      : t({ defaultMessage: 'Not tried yet.' })}
                  </span>
                </div>
                <div className="queue-actions">
                  <Button disabled={busy} onClick={() => void retry(message)}>
                    {t({ defaultMessage: 'Try again now' })}
                    <span className="visually-hidden"> {t({ defaultMessage: 'the message from {sender}', description: 'Hidden words after a button label, for screen readers' }, { sender: senderName(message) })}</span>
                  </Button>
                  <Button onClick={() => setRemoving(message)}>
                    {t({ defaultMessage: 'Remove' })}
                    <span className="visually-hidden"> {t({ defaultMessage: 'the message from {sender}', description: 'Hidden words after a button label, for screen readers' }, { sender: senderName(message) })}</span>
                  </Button>
                </div>
              </li>
            )
          })}
        </ul>
      </Section>
      <RemoveDialog message={removing} onClose={() => setRemoving(null)} />
    </>
  )
}

function RemoveDialog({ message, onClose }: { message: QueuedMessage | null; onClose: () => void }) {
  const [shown, setShown] = useState(message)
  if (message && message !== shown) setShown(message)
  const remove = useMutation({ mutationFn: ({ id, bounce }: { id: string; bounce: boolean }) => removeQueued(id, bounce), meta: { errorToast: true } })
  const [tell, setTell] = useState(true)
  const canTell = Boolean(shown?.sender)

  async function confirmRemove() {
    if (!shown) return
    const bounce = canTell && tell
    if (await wentThrough(remove.mutateAsync({ id: shown.id, bounce }))) {
      toast.success(bounce ? t({ defaultMessage: 'The message was removed, and its sender was told.' }) : t({ defaultMessage: 'The message was removed.' }))
      onClose()
    }
  }

  return (
    <FormDialog
      open={message !== null}
      onOpenChange={(open, details) => {
        if (open) return
        if (remove.isPending) details.cancel()
        else onClose()
      }}
      title={t({ defaultMessage: 'Remove this message?' })}
      description={
        shown
          ? t(
              { defaultMessage: 'The message from {sender} to {recipients} is not sent and is deleted from this server. This can’t be undone.' },
              { sender: senderName(shown), recipients: currentIntl().formatList(shown.recipients.map((r) => r.address)) },
            )
          : ''
      }
    >
      {canTell ? (
        <Field className="queue-tell">
          <Checkbox checked={tell} onCheckedChange={(next) => setTell(next === true)}>
            <CheckboxIndicator />
          </Checkbox>
          <FieldLabel>{t({ defaultMessage: 'Tell the sender that it was not delivered' })}</FieldLabel>
        </Field>
      ) : null}
      <div className="form-actions">
        <Button onClick={onClose} disabled={remove.isPending}>
          {t({ defaultMessage: 'Cancel' })}
        </Button>
        <Button data-variant="destructive" disabled={remove.isPending} onClick={() => void confirmRemove()}>
          {remove.isPending ? t({ defaultMessage: 'Removing…' }) : t({ defaultMessage: 'Remove message' })}
        </Button>
      </div>
    </FormDialog>
  )
}

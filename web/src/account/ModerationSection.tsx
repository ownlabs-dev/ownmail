import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { toast } from '@ui-sdk/react/toast'
import { useState } from 'react'
import { formatDateTime } from '../shared/format/index.ts'
import { useMutation, useQuery } from '../shared/query/index.ts'
import { ErrorState, LoadingState, Section } from '../shared/ui/index.ts'
import { accountErrorMessage, discardHeld, heldMessagesKey, loadHeldMessages, loadHeldText, releaseHeld, type HeldMessage } from './api.ts'
import { t } from '../shared/i18n/index.ts'

// ModerationSection lists the mail waiting for the forwarding addresses the person moderates: mail from senders
// the address does not take. Each can be read, let through (it reaches everyone the address delivers to) or
// discarded; the sender is told neither.
export function ModerationSection({ groups }: { groups: string[] }) {
  const list = useQuery({ queryKey: heldMessagesKey, queryFn: loadHeldMessages, refetchInterval: 60_000 })
  const release = useMutation({ mutationFn: releaseHeld })
  const discard = useMutation({ mutationFn: discardHeld })
  const [open, setOpen] = useState<string | null>(null)

  async function letThrough(m: HeldMessage) {
    try {
      await release.mutateAsync(m.id)
      toast.success(t({ defaultMessage: 'The message now goes to {group}.' }, { group: m.group }))
    } catch (failure) {
      toast.error(accountErrorMessage(failure))
    }
  }

  async function drop(m: HeldMessage) {
    const yes = await confirm({
      title: t({ defaultMessage: 'Discard this message?' }),
      description: t({ defaultMessage: 'Nobody at {group} gets it, and the sender is not told.' }, { group: m.group }),
      confirmLabel: t({ defaultMessage: 'Discard message' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    try {
      await discard.mutateAsync(m.id)
      toast.success(t({ defaultMessage: 'The message was discarded.' }))
    } catch (failure) {
      toast.error(accountErrorMessage(failure))
    }
  }

  return (
    <Section
      id="account-moderation"
      title={t({ defaultMessage: 'Waiting for you' })}
      description={t(
        { defaultMessage: 'Mail to {groups} from senders who may not write there waits until you or another moderator let it through. Mail nobody decides on is removed after 7 days.' },
        { groups: groups.join(', ') },
      )}
    >
      {list.isPending ? <LoadingState label={t({ defaultMessage: 'Loading waiting mail…' })} /> : null}
      {list.isError ? <ErrorState title={t({ defaultMessage: "Couldn't load the waiting mail" })} message={accountErrorMessage(list.error)} onRetry={() => list.refetch()} /> : null}
      {list.data && list.data.messages.length === 0 ? <p className="muted">{t({ defaultMessage: 'Nothing waits.' })}</p> : null}
      {list.data && list.data.messages.length > 0 ? (
        <ul className="account-held" aria-label={t({ defaultMessage: 'Waiting mail' })}>
          {list.data.messages.map((m) => (
            <li key={m.id} className="account-held-item">
              <div className="account-held-main">
                <h3>{m.subject || t({ defaultMessage: '(no subject)' })}</h3>
                <p className="muted">
                  {t({ defaultMessage: 'From {from} to {group}, {date}' }, { from: m.from || m.sender, group: m.group, date: formatDateTime(m.received) })}
                </p>
                {open === m.id ? <HeldText id={m.id} /> : null}
              </div>
              <div className="record-actions">
                <Button onClick={() => setOpen(open === m.id ? null : m.id)} aria-expanded={open === m.id}>
                  {open === m.id ? t({ defaultMessage: 'Hide text' }) : t({ defaultMessage: 'Show text' })}
                </Button>
                <Button data-variant="solid" onClick={() => void letThrough(m)}>
                  {t({ defaultMessage: 'Let through' })}
                </Button>
                <Button data-variant="destructive" onClick={() => void drop(m)}>
                  {t({ defaultMessage: 'Discard' })}
                </Button>
              </div>
            </li>
          ))}
        </ul>
      ) : null}
    </Section>
  )
}

function HeldText({ id }: { id: string }) {
  const text = useQuery({ queryKey: [...heldMessagesKey, id], queryFn: () => loadHeldText(id) })
  if (text.isPending) return <LoadingState label={t({ defaultMessage: 'Loading the text…' })} />
  if (text.isError) return <p className="form-error">{accountErrorMessage(text.error)}</p>
  return <pre className="account-held-text">{text.data.text.replace(/\r\n/g, '\n').trim() || t({ defaultMessage: '(no text)' })}</pre>
}

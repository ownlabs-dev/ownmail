import { Button } from '@ui-sdk/react/button'
import { toast } from '@ui-sdk/react/toast'
import type { MouseEvent } from 'react'
import { formatDayOfMonth, formatShortMonth } from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, useQueryClient } from '../../shared/query/index.ts'
import { accountErrorMessage } from '../api.ts'
import { deleteEntry, invitationKey, loadEntry, readInvitation, storeEntry, type Invitation as InvitationData } from '../calendar/api.ts'
import { eventTimes } from '../calendar/dates.ts'
import { answer, withoutMethod } from '../calendar/ical.ts'
import { answerText, eventTitle, whenText } from '../calendar/words.ts'
import { calendarHref, navigate } from '../router.ts'
import { downloadUrl, type BodyPart } from './jmap.ts'

// An invitation in a message (a calendar part, as other programs send it): the event, whether it is in the
// calendar, and answering it. Answering stores the event in the own calendar with the answer, through the calendar
// tree like a calendar program, so the server sends the answer to the organiser.

type Partstat = 'ACCEPTED' | 'TENTATIVE' | 'DECLINED'

async function loadInvitation(accountId: string, part: BodyPart): Promise<{ ics: string; data: InvitationData }> {
  const response = await fetch(downloadUrl(accountId, part.blobId ?? '', part.name || 'invite.ics', 'text/calendar'), { credentials: 'same-origin' })
  if (!response.ok) throw new Error(String(response.status))
  const ics = await response.text()
  return { ics, data: await readInvitation(ics) }
}

// A name for a new calendar entry: the UID where it is plain, else a random one.
function entryName(uid: string): string {
  return /^[A-Za-z0-9._@-]{1,100}$/.test(uid) ? `${uid}.ics` : `${crypto.randomUUID()}.ics`
}

function go(href: string) {
  return (event: MouseEvent) => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(href)
  }
}

export function Invitation({ accountId, part, from, mine }: { accountId: string; part: BodyPart; from: string; mine: boolean }) {
  const client = useQueryClient()
  const key = invitationKey(accountId, part.blobId ?? '')
  const invitation = useQuery({ queryKey: key, queryFn: () => loadInvitation(accountId, part) })
  const refresh = () => client.invalidateQueries({ queryKey: ['account', 'calendar'] })
  const respond = useMutation({
    mutationFn: async (partstat: Partstat | null) => {
      const { ics, data } = invitation.data!
      const own = data.me ? [data.me] : []
      const reply = (text: string) => (partstat && own.length ? answer(text, own, partstat) : text)
      const existing = data.existing
      if (!existing) {
        const href = `${data.target}${encodeURIComponent(entryName(data.uid))}`
        await storeEntry(href, reply(withoutMethod(ics)), null)
        return
      }
      if (data.sequence > existing.sequence) {
        // A newer version of the event: it replaces the stored one first (the answer the organiser asked again
        // for is reset there), then the answer is a change of its own, so it goes to the organiser.
        const entry = await loadEntry(existing.href)
        await storeEntry(existing.href, withoutMethod(ics), entry.etag)
      }
      if (!partstat) return
      const entry = await loadEntry(existing.href)
      await storeEntry(existing.href, reply(entry.ics), entry.etag)
    },
    onSettled: refresh,
  })
  const cancel = useMutation({
    mutationFn: async () => {
      const { ics, data } = invitation.data!
      const existing = data.existing!
      // The cancellation is stored first, so removing the event answers nothing more.
      const entry = await loadEntry(existing.href)
      await storeEntry(existing.href, withoutMethod(ics), entry.etag)
      const after = await loadEntry(existing.href)
      await deleteEntry(existing.href, after.etag)
    },
    onSettled: refresh,
  })

  if (invitation.isPending) return null
  if (invitation.isError) return null
  const { data } = invitation.data
  const e = data.event
  const method = data.method
  const existing = data.existing
  const newer = existing && existing.sequence > data.sequence
  const cancelled = method === 'CANCEL' || e.status === 'CANCELLED'
  const organizer = e.organizer
  // The organiser is someone else than the sender: said, so a forged invitation isn't taken for the organiser's.
  const otherSender = method === 'REQUEST' && organizer && from && organizer.email.toLowerCase() !== from.toLowerCase()
  const answered = existing?.my_answer && existing.my_answer !== 'NEEDS-ACTION' && !(data.sequence > existing.sequence) ? existing.my_answer : ''
  const show = calendarHref({ mode: 'week', date: e.start.slice(0, 10) })
  const busy = respond.isPending || cancel.isPending

  const onAnswer = async (p: Partstat | null) => {
    try {
      await respond.mutateAsync(p)
      toast.success(p ? t({ defaultMessage: 'Your answer was sent.' }) : t({ defaultMessage: 'Added to your calendar.' }))
    } catch (err) {
      toast.error(accountErrorMessage(err))
    }
  }
  const onRemove = async () => {
    try {
      await cancel.mutateAsync()
      toast.success(t({ defaultMessage: 'Removed from your calendar.' }))
    } catch (err) {
      toast.error(accountErrorMessage(err))
    }
  }

  return (
    <section className="mail-invitation" aria-label={t({ defaultMessage: 'Invitation' })} data-cancelled={cancelled || undefined}>
      <div className="mail-invitation-date" aria-hidden="true">
        <span className="mail-invitation-month">{formatShortMonth(eventTimes(e).start)}</span>
        <span className="mail-invitation-day">{formatDayOfMonth(eventTimes(e).start)}</span>
      </div>
      <div className="mail-invitation-main">
        <h3 className="mail-invitation-title">{eventTitle(e)}</h3>
        <p className="mail-invitation-when">
          {whenText(e)}
          {e.recurring ? <span className="muted">{t({ defaultMessage: 'Repeats' })}</span> : null}
        </p>
        {e.location ? <p className="muted">{e.location}</p> : null}
        {organizer && !data.organizer ? (
          <p className="muted">{t({ defaultMessage: 'Organised by {who}' }, { who: organizer.name ? `${organizer.name} <${organizer.email}>` : organizer.email })}</p>
        ) : null}
        {otherSender ? (
          <p className="notice" data-tone="warning">
            {t({ defaultMessage: 'This message comes from {sender}, not from the organiser.' }, { sender: from })}
          </p>
        ) : null}
        {cancelled ? (
          <p className="mail-invitation-state" data-tone="danger">
            {existing && !existing.cancelled ? t({ defaultMessage: 'Cancelled. It is still in your calendar.' }) : t({ defaultMessage: 'Cancelled.' })}
          </p>
        ) : newer ? (
          <p className="mail-invitation-state">{t({ defaultMessage: 'Your calendar has a newer version of this event.' })}</p>
        ) : method === 'REPLY' ? (
          <p className="mail-invitation-state">{t({ defaultMessage: 'An answer to your invitation. It is already in your calendar.' })}</p>
        ) : answered ? (
          <p className="mail-invitation-state">{t({ defaultMessage: 'In your calendar. Your answer: {answer}' }, { answer: answerText(answered) })}</p>
        ) : existing ? (
          <p className="mail-invitation-state">
            {data.sequence > existing.sequence ? t({ defaultMessage: 'The event was changed.' }) : t({ defaultMessage: 'In your calendar.' })}
          </p>
        ) : null}
        <div className="mail-invitation-actions">
          {mine && cancelled && existing && !existing.cancelled ? (
            <Button disabled={busy} onClick={() => void onRemove()}>{t({ defaultMessage: 'Remove from calendar' })}</Button>
          ) : null}
          {mine && !cancelled && !newer && method !== 'REPLY' && !data.organizer && data.me
            ? (['ACCEPTED', 'TENTATIVE', 'DECLINED'] as const).map((p) => (
                <Button key={p} data-variant={answered === p ? 'solid' : undefined} aria-pressed={answered === p} disabled={busy} onClick={() => void onAnswer(p)}>
                  {p === 'ACCEPTED' ? t({ defaultMessage: 'Accept' }) : p === 'TENTATIVE' ? t({ defaultMessage: 'Maybe' }) : t({ defaultMessage: 'Decline' })}
                </Button>
              ))
            : null}
          {mine && !cancelled && !existing && method !== 'REPLY' && !data.me ? (
            <Button disabled={busy} onClick={() => void onAnswer(null)}>{t({ defaultMessage: 'Add to calendar' })}</Button>
          ) : null}
          {existing && !newer && !(cancelled && !existing) ? (
            <a href={show} onClick={go(show)} className="mail-invitation-link">{t({ defaultMessage: 'Show in calendar' })}</a>
          ) : null}
        </div>
      </div>
    </section>
  )
}

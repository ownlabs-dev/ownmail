import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Checkbox, CheckboxIndicator } from '@ui-sdk/react/checkbox'
import { Field, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@ui-sdk/react/select'
import { Textarea } from '@ui-sdk/react/textarea'
import { toast } from '@ui-sdk/react/toast'
import { useEffect, useMemo, useRef, useState, type FormEvent, type MouseEvent } from 'react'
import {
  firstDayOfWeek,
  formatDate,
  formatDayMonth,
  formatLongDate,
  formatMonthYear,
  formatTime,
  formatWeekday,
} from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, useQueryClient } from '../../shared/query/index.ts'
import { AddressPicker, ErrorState, LoadingState } from '../../shared/ui/index.ts'
import { accountErrorMessage, type Me } from '../api.ts'
import { useRecipientSuggestions } from '../contacts/suggestions.ts'
import { Avatar } from '../mail/Avatar.tsx'
import { BackIcon, CloseIcon, PencilIcon, TrashIcon } from '../mail/icons.tsx'
import { calendarHref, navigate, type AccountRoute } from '../router.ts'
import {
  calendarKey,
  deleteEntry,
  loadBusy,
  loadCalendar,
  loadEntry,
  loadRooms,
  roomsKey,
  storeEntry,
  type Busy,
  type Calendar,
  type CalendarEvent,
} from './api.ts'
import { addDays, browserZone, dayKey, eventTimes, localInput, onDay, parseDay, placeDay, step, timed, viewDays, type Mode } from './dates.ts'
import { answer, changeEvent, changeOccurrence, newEvent, newUID, skipOccurrence, type EventFields, type Occurrence, type Repeat } from './ical.ts'
import '../mail/mail.css'
import './calendar.css'

type CalendarRoute = Extract<AccountRoute, { view: 'calendar' }>

const HOUR_PX = 48
const PALETTE = ['#3b82f6', '#16a34a', '#d97706', '#db2777', '#7c3aed', '#0891b2', '#dc2626', '#65a30d']

function go(href: string) {
  return (event: MouseEvent) => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(href)
  }
}

function colorOf(cal: Calendar | undefined, index: number): string {
  const c = cal?.color?.trim()
  if (c && /^#[0-9a-f]{6}([0-9a-f]{2})?$/i.test(c)) return c.slice(0, 7)
  return PALETTE[index % PALETTE.length]
}

function eventTitle(e: CalendarEvent): string {
  return e.summary.trim() || t({ defaultMessage: '(no title)' })
}

// When an event takes place, in words.
function whenText(e: CalendarEvent): string {
  const { start, end } = eventTimes(e)
  if (e.all_day) {
    const last = addDays(end, -1)
    return dayKey(start) === dayKey(last)
      ? t({ defaultMessage: '{date}, all day' }, { date: formatLongDate(start) })
      : t({ defaultMessage: '{from} – {to}' }, { from: formatDate(start), to: formatDate(last) })
  }
  if (dayKey(start) === dayKey(end) || (end.getHours() === 0 && end.getMinutes() === 0 && dayKey(addDays(start, 1)) === dayKey(end))) {
    return t({ defaultMessage: '{date}, {from} – {to}' }, { date: formatLongDate(start), from: formatTime(start), to: formatTime(end) })
  }
  return t({ defaultMessage: '{from} – {to}' }, { from: `${formatDate(start)} ${formatTime(start)}`, to: `${formatDate(end)} ${formatTime(end)}` })
}

function answerText(partstat: string): string {
  switch (partstat) {
    case 'ACCEPTED':
      return t({ defaultMessage: 'Accepted' })
    case 'TENTATIVE':
      return t({ defaultMessage: 'Maybe' })
    case 'DECLINED':
      return t({ defaultMessage: 'Declined' })
  }
  return t({ defaultMessage: 'No answer yet' })
}

export function CalendarApp({ route, me }: { route: CalendarRoute; me: Me }) {
  const firstDay = useMemo(() => firstDayOfWeek(), [])
  const [today] = useState(() => new Date())
  const anchor = route.date ? parseDay(route.date) : today
  const mode: Mode = route.mode
  const days = viewDays(mode, anchor, firstDay)
  const start = days[0]
  const end = addDays(days[days.length - 1], 1)
  const span = useQuery({
    queryKey: calendarKey(start.toISOString(), end.toISOString()),
    queryFn: () => loadCalendar(start, end),
    placeholderData: (previous) => previous,
    refetchInterval: 60000,
  })
  const [hidden, setHidden] = useState<Set<string>>(new Set())
  const date = dayKey(anchor)
  const place = { mode, date }
  const calendars = span.data?.calendars ?? []
  const colors = new Map(calendars.map((c, i) => [c.id, colorOf(c, i)]))
  const events = (span.data?.events ?? []).filter((e) => !hidden.has(e.calendar))
  const open = route.event ? (span.data?.events ?? []).find((e) => e.href === route.event && (route.rid ?? '') === e.recurrence_id) : undefined

  const title =
    mode === 'month'
      ? formatMonthYear(anchor)
      : mode === 'week'
        ? t({ defaultMessage: '{from} – {to}' }, { from: formatDayMonth(days[0]), to: formatDate(days[6]) })
        : formatLongDate(anchor)
  const panel = route.editing !== null || route.event !== undefined

  return (
    <div className={`calendar${panel ? ' calendar-panel-open' : ''}`}>
      <header className="calendar-bar">
        <div className="calendar-bar-left">
          <Button render={<a href={calendarHref({ mode })} onClick={go(calendarHref({ mode }))} />}>{t({ defaultMessage: 'Today' })}</Button>
          <div className="calendar-steps">
            <a href={calendarHref({ mode, date: dayKey(step(mode, anchor, -1)) })} onClick={go(calendarHref({ mode, date: dayKey(step(mode, anchor, -1)) }))}
              className="mail-icon-button" aria-label={t({ defaultMessage: 'Earlier' })} data-tip={t({ defaultMessage: 'Earlier' })}>
              <BackIcon />
            </a>
            <a href={calendarHref({ mode, date: dayKey(step(mode, anchor, 1)) })} onClick={go(calendarHref({ mode, date: dayKey(step(mode, anchor, 1)) }))}
              className="mail-icon-button calendar-next" aria-label={t({ defaultMessage: 'Later' })} data-tip={t({ defaultMessage: 'Later' })}>
              <BackIcon />
            </a>
          </div>
          <h1 className="calendar-title">{title}</h1>
          {span.isFetching ? <span className="spinner" aria-hidden="true" /> : null}
        </div>
        <div className="calendar-bar-right">
          <nav className="calendar-modes" aria-label={t({ defaultMessage: 'View' })}>
            {(['day', 'week', 'month'] as Mode[]).map((m) => (
              <a key={m} href={calendarHref({ mode: m, date })} onClick={go(calendarHref({ mode: m, date }))}
                aria-current={m === mode ? 'page' : undefined}>
                {m === 'day' ? t({ defaultMessage: 'Day' }) : m === 'week' ? t({ defaultMessage: 'Week' }) : t({ defaultMessage: 'Month' })}
              </a>
            ))}
          </nav>
          <Button data-variant="solid" render={<a href={calendarHref(place, 'new')} onClick={go(calendarHref(place, 'new'))} />}>
            <PencilIcon />
            {t({ defaultMessage: 'New event' })}
          </Button>
        </div>
      </header>
      <div className="calendar-body">
        <aside className="calendar-list" aria-label={t({ defaultMessage: 'Calendars' })}>
          <h2 className="mail-account-name">{t({ defaultMessage: 'Calendars' })}</h2>
          <ul>
            {calendars.map((c) => (
              <li key={c.id}>
                <label className="calendar-toggle" ref={(el) => el?.style.setProperty('--event-color', colors.get(c.id) ?? PALETTE[0])}>
                  <Checkbox
                    checked={!hidden.has(c.id)}
                    onCheckedChange={(on) => {
                      const next = new Set(hidden)
                      if (on === true) next.delete(c.id)
                      else next.add(c.id)
                      setHidden(next)
                    }}
                  >
                    <CheckboxIndicator />
                  </Checkbox>
                  <span>{calendarName(c)}</span>
                </label>
                {c.owner ? <span className="muted calendar-owner">{c.owner}</span> : null}
              </li>
            ))}
          </ul>
        </aside>
        <main className="calendar-grid-wrap">
          {span.isPending ? (
            <LoadingState />
          ) : span.isError ? (
            <ErrorState message={accountErrorMessage(span.error)} onRetry={() => span.refetch()} />
          ) : mode === 'month' ? (
            <MonthGrid days={days} anchor={anchor} events={events} colors={colors} />
          ) : (
            <TimeGrid days={days} events={events} colors={colors} mode={mode} />
          )}
          {span.data?.incomplete ? (
            <p className="notice calendar-incomplete">{t({ defaultMessage: 'There are more events than can be shown at once. Choose a shorter span.' })}</p>
          ) : null}
        </main>
        {panel ? (
          <section className="calendar-panel" aria-label={t({ defaultMessage: 'Event' })}>
            {route.editing ? (
              span.isPending ? (
                <LoadingState />
              ) : (
                <EventForm key={`${route.editing}/${route.event ?? ''}/${route.rid ?? ''}`} route={route} me={me} calendars={calendars}
                  event={route.editing === 'edit' ? open : undefined} />
              )
            ) : open ? (
              <EventPanel event={open} calendar={calendars.find((c) => c.id === open.calendar)} me={me} place={place} />
            ) : span.isPending ? (
              <LoadingState />
            ) : (
              <div className="calendar-panel-empty">
                <p>{t({ defaultMessage: "This event isn't there any more." })}</p>
                <Button render={<a href={calendarHref(place)} onClick={go(calendarHref(place))} />}>{t({ defaultMessage: 'Close' })}</Button>
              </div>
            )}
          </section>
        ) : null}
      </div>
    </div>
  )
}

function calendarName(c: Calendar): string {
  if (c.own && c.id === 'own-calendar' && (c.name === 'Calendar' || c.name === 'calendar')) return t({ defaultMessage: 'Your calendar' })
  // The default calendar of another mailbox, as the server names it: "Calendar (<owner>)".
  const other = /^[Cc]alendar \((.+)\)$/.exec(c.name)
  if (!c.own && other) return t({ defaultMessage: 'Calendar of {owner}' }, { owner: other[1] })
  return c.name
}

function eventHref(e: CalendarEvent, place: { mode: Mode; date: string }): string {
  return calendarHref({ ...place, event: e.href, rid: e.recurrence_id || undefined })
}

function EventChip({ e, colors, place, compact }: { e: CalendarEvent; colors: Map<string, string>; place: { mode: Mode; date: string }; compact?: boolean }) {
  const href = eventHref(e, place)
  const { start } = eventTimes(e)
  return (
    <a href={href} onClick={go(href)} className="calendar-chip" data-all-day={e.all_day || undefined} data-declined={e.my_answer === 'DECLINED' || undefined}
      data-pending={e.my_answer === 'NEEDS-ACTION' || undefined}
      ref={(el) => el?.style.setProperty('--event-color', colors.get(e.calendar) ?? PALETTE[0])}>
      {!e.all_day && !compact ? <span className="calendar-chip-time">{formatTime(start)}</span> : null}
      <span className="calendar-chip-title">{eventTitle(e)}</span>
    </a>
  )
}

function MonthGrid({ days, anchor, events, colors }: { days: Date[]; anchor: Date; events: CalendarEvent[]; colors: Map<string, string> }) {
  const [now] = useState(() => new Date())
  const today = dayKey(now)
  return (
    <div className="calendar-month" role="grid" aria-label={formatMonthYear(anchor)}>
      <div className="calendar-month-head" role="row">
        {days.slice(0, 7).map((d) => (
          <div key={d.getDay()} role="columnheader" className="calendar-weekday">{formatWeekday(d)}</div>
        ))}
      </div>
      <div className="calendar-month-body">
        {days.map((d) => {
          const list = events
            .filter((e) => onDay(e, d))
            .sort((a, b) => Number(b.all_day) - Number(a.all_day) || eventTimes(a).start.getTime() - eventTimes(b).start.getTime())
          const key = dayKey(d)
          const place = { mode: 'month' as Mode, date: key }
          const dayHref = calendarHref({ mode: 'day', date: key })
          return (
            <div key={key} role="gridcell" className="calendar-cell" data-other={d.getMonth() !== anchor.getMonth() || undefined}
              data-today={key === today || undefined}>
              <a href={dayHref} onClick={go(dayHref)} className="calendar-daynum" aria-label={formatLongDate(d)}>{d.getDate()}</a>
              {list.slice(0, 3).map((e) => (
                <EventChip key={`${e.href}/${e.recurrence_id}`} e={e} colors={colors} place={place} />
              ))}
              {list.length > 3 ? (
                <a href={dayHref} onClick={go(dayHref)} className="calendar-more">
                  {t({ defaultMessage: '{count, number} more' }, { count: list.length - 3 })}
                </a>
              ) : null}
            </div>
          )
        })}
      </div>
    </div>
  )
}

function TimeGrid({ days, events, colors, mode }: { days: Date[]; events: CalendarEvent[]; colors: Map<string, string>; mode: Mode }) {
  const scroller = useRef<HTMLDivElement>(null)
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), 60000)
    return () => clearInterval(id)
  }, [])
  // Opens at the working day, not at midnight.
  useEffect(() => {
    if (scroller.current) scroller.current.scrollTop = 7 * HOUR_PX
  }, [mode])
  const today = dayKey(now)
  const hours = Array.from({ length: 24 }, (_, h) => h)
  const newAt = (d: Date, minutes: number) => {
    const m = Math.floor(minutes / 30) * 30
    const time = `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`
    navigate(calendarHref({ mode, date: dayKey(d), time }, 'new'))
  }
  return (
    <div className="calendar-time" data-days={days.length}>
      <div className="calendar-time-head">
        <div className="calendar-gutter" />
        {days.map((d) => {
          const key = dayKey(d)
          const href = calendarHref({ mode: 'day', date: key })
          return (
            <a key={key} href={href} onClick={go(href)} className="calendar-dayhead" data-today={key === today || undefined}>
              <span className="calendar-dayhead-name">{formatWeekday(d)}</span>
              <span className="calendar-dayhead-num">{d.getDate()}</span>
            </a>
          )
        })}
      </div>
      <div className="calendar-allday">
        <div className="calendar-gutter calendar-gutter-label">{t({ defaultMessage: 'All day' })}</div>
        {days.map((d) => (
          <div key={dayKey(d)} className="calendar-allday-cell">
            {events
              .filter((e) => !timed(e) && onDay(e, d))
              .map((e) => (
                <EventChip key={`${e.href}/${e.recurrence_id}`} e={e} colors={colors} place={{ mode, date: dayKey(d) }} compact />
              ))}
          </div>
        ))}
      </div>
      <div className="calendar-time-scroll" ref={scroller}>
        <div className="calendar-time-body">
          <div className="calendar-gutter">
            {hours.map((h) => (
              <div key={h} className="calendar-hour-label">{h === 0 ? '' : formatTime(new Date(2000, 0, 1, h))}</div>
            ))}
          </div>
          {days.map((d) => {
            const key = dayKey(d)
            const placed = placeDay(events, d)
            return (
              <div key={key} className="calendar-column"
                onClick={(ev) => {
                  if (ev.target !== ev.currentTarget) return
                  const rect = ev.currentTarget.getBoundingClientRect()
                  newAt(d, ((ev.clientY - rect.top) / HOUR_PX) * 60)
                }}>
                {hours.map((h) => (
                  <div key={h} className="calendar-hour-line" ref={(el) => el?.style.setProperty('top', `${h * HOUR_PX}px`)} />
                ))}
                {key === today ? (
                  <div className="calendar-now" ref={(el) => el?.style.setProperty('top', `${((now.getHours() * 60 + now.getMinutes()) / 60) * HOUR_PX}px`)} />
                ) : null}
                {placed.map((p) => {
                  const e = p.event
                  const href = eventHref(e, { mode, date: key })
                  const { start, end } = eventTimes(e)
                  return (
                    <a key={`${e.href}/${e.recurrence_id}`} href={href} onClick={go(href)} className="calendar-block"
                      data-declined={e.my_answer === 'DECLINED' || undefined} data-pending={e.my_answer === 'NEEDS-ACTION' || undefined}
                      ref={(el) => {
                        if (!el) return
                        el.style.setProperty('--event-color', colors.get(e.calendar) ?? PALETTE[0])
                        el.style.setProperty('top', `${(p.top / 60) * HOUR_PX}px`)
                        el.style.setProperty('height', `${Math.max((p.height / 60) * HOUR_PX - 2, 18)}px`)
                        el.style.setProperty('left', `calc(${(p.column / p.columns) * 100}% + 2px)`)
                        el.style.setProperty('width', `calc(${100 / p.columns}% - 4px)`)
                      }}>
                      <span className="calendar-block-title">{eventTitle(e)}</span>
                      <span className="calendar-block-time">{formatTime(start)} – {formatTime(end)}</span>
                      {e.location ? <span className="calendar-block-time">{e.location}</span> : null}
                    </a>
                  )
                })}
              </div>
            )
          })}
        </div>
      </div>
    </div>
  )
}

function EventPanel({ event: e, calendar, me, place }: { event: CalendarEvent; calendar?: Calendar; me: Me; place: { mode: Mode; date: string } }) {
  const client = useQueryClient()
  const own = [me.address]
  const close = calendarHref(place)
  const respond = useMutation({
    mutationFn: async (partstat: 'ACCEPTED' | 'TENTATIVE' | 'DECLINED') => {
      const entry = await loadEntry(e.href)
      await storeEntry(e.href, answer(entry.ics, own, partstat), entry.etag)
    },
    onSettled: () => client.invalidateQueries({ queryKey: ['account', 'calendar'] }),
  })
  const remove = useMutation({
    mutationFn: async (which: 'one' | 'all') => {
      const entry = await loadEntry(e.href)
      if (which === 'one' && e.recurrence_id) await storeEntry(e.href, skipOccurrence(entry.ics, e.recurrence_id), entry.etag)
      else await deleteEntry(e.href, entry.etag)
    },
    onSettled: () => client.invalidateQueries({ queryKey: ['account', 'calendar'] }),
  })
  const onAnswer = async (p: 'ACCEPTED' | 'TENTATIVE' | 'DECLINED') => {
    try {
      await respond.mutateAsync(p)
      toast.success(t({ defaultMessage: 'Your answer was sent.' }))
    } catch (err) {
      toast.error(accountErrorMessage(err))
    }
  }
  const onDelete = async (which: 'one' | 'all') => {
    const invited = e.attendees.length > 0 && e.editable
    const yes = await confirm({
      title: which === 'one' ? t({ defaultMessage: 'Delete this occurrence?' }) : e.recurring ? t({ defaultMessage: 'Delete all occurrences?' }) : t({ defaultMessage: 'Delete this event?' }),
      description: invited ? t({ defaultMessage: 'The people invited are told that it is cancelled.' }) : undefined,
      confirmLabel: t({ defaultMessage: 'Delete' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    try {
      await remove.mutateAsync(which)
      toast.success(t({ defaultMessage: 'Deleted.' }))
      navigate(close)
    } catch (err) {
      toast.error(accountErrorMessage(err))
    }
  }
  const editHref = calendarHref({ ...place, event: e.href, rid: e.recurrence_id || undefined }, 'edit')
  const others = e.attendees.filter((a) => a.email !== e.organizer?.email)
  return (
    <article className="calendar-event">
      <div className="mail-toolbar" role="toolbar" aria-label={t({ defaultMessage: 'Actions for this event' })}>
        <div className="mail-toolbar-group">
          {e.editable ? (
            <a href={editHref} onClick={go(editHref)} className="mail-icon-button" aria-label={t({ defaultMessage: 'Edit' })} data-tip={t({ defaultMessage: 'Edit' })}>
              <PencilIcon />
            </a>
          ) : null}
          {calendar?.writable ? (
            <button type="button" className="mail-icon-button" data-tone="danger" aria-label={e.recurring ? t({ defaultMessage: 'Delete all occurrences' }) : t({ defaultMessage: 'Delete event' })}
              data-tip={e.recurring ? t({ defaultMessage: 'Delete all occurrences' }) : t({ defaultMessage: 'Delete event' })} onClick={() => void onDelete('all')}>
              <TrashIcon />
            </button>
          ) : null}
        </div>
        <a href={close} onClick={go(close)} className="mail-icon-button calendar-close" aria-label={t({ defaultMessage: 'Close' })} data-tip={t({ defaultMessage: 'Close' })}>
          <CloseIcon />
        </a>
      </div>
      <div className="calendar-event-body">
        <h2 className="calendar-event-title">{eventTitle(e)}</h2>
        <p className="calendar-event-when">{whenText(e)}</p>
        {e.recurring ? <p className="muted">{t({ defaultMessage: 'Repeats' })}</p> : null}
        {e.status === 'CANCELLED' ? <p className="notice" data-tone="danger">{t({ defaultMessage: 'Cancelled' })}</p> : null}
        {calendar ? <p className="muted">{t({ defaultMessage: 'In “{calendar}”' }, { calendar: calendarName(calendar) })}</p> : null}
        {e.my_answer && calendar?.writable ? (
          <div className="calendar-answer">
            <p>{t({ defaultMessage: 'Your answer: {answer}' }, { answer: answerText(e.my_answer) })}</p>
            <div className="calendar-answer-buttons">
              {(['ACCEPTED', 'TENTATIVE', 'DECLINED'] as const).map((p) => (
                <Button key={p} data-variant={e.my_answer === p ? 'solid' : undefined} disabled={respond.isPending} onClick={() => void onAnswer(p)}>
                  {p === 'ACCEPTED' ? t({ defaultMessage: 'Accept' }) : p === 'TENTATIVE' ? t({ defaultMessage: 'Maybe' }) : t({ defaultMessage: 'Decline' })}
                </Button>
              ))}
            </div>
          </div>
        ) : null}
        {e.location ? (
          <div className="calendar-event-field">
            <h3>{t({ defaultMessage: 'Place' })}</h3>
            <p>{e.location}</p>
          </div>
        ) : null}
        {e.organizer || others.length ? (
          <div className="calendar-event-field">
            <h3>{t({ defaultMessage: 'People' })}</h3>
            <ul className="calendar-people">
              {e.organizer ? (
                <li>
                  <Avatar name={e.organizer.name || e.organizer.email} seed={e.organizer.email} />
                  <span>
                    <span className="calendar-person">{e.organizer.name || e.organizer.email}</span>
                    <span className="muted">{t({ defaultMessage: 'Organiser' })}</span>
                  </span>
                </li>
              ) : null}
              {others.map((a) => (
                <li key={a.email}>
                  <Avatar name={a.name || a.email} seed={a.email} />
                  <span>
                    <span className="calendar-person">{a.name || a.email}</span>
                    <span className="muted">{answerText(a.partstat ?? '')}</span>
                  </span>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
        {e.description ? (
          <div className="calendar-event-field">
            <h3>{t({ defaultMessage: 'Notes' })}</h3>
            <p className="calendar-event-text">{e.description}</p>
          </div>
        ) : null}
        {e.recurring && e.recurrence_id && calendar?.writable ? (
          <Button onClick={() => void onDelete('one')}>{t({ defaultMessage: 'Delete only this occurrence' })}</Button>
        ) : null}
      </div>
    </article>
  )
}

function repeatOf(rule: string): Repeat {
  const m = /FREQ=(DAILY|WEEKLY|MONTHLY|YEARLY)/i.exec(rule)
  return m ? (m[1].toLowerCase() as Repeat) : 'none'
}

function EventForm({ route, me, calendars, event }: { route: CalendarRoute; me: Me; calendars: Calendar[]; event?: CalendarEvent }) {
  const client = useQueryClient()
  const writable = calendars.filter((c) => c.writable)
  const suggestions = useRecipientSuggestions()
  const rooms = useQuery({ queryKey: roomsKey, queryFn: loadRooms })
  const [now] = useState(() => new Date())
  const place = { mode: route.mode, date: route.date ?? dayKey(now) }
  const [fields, setFields] = useState<EventFields>(() => {
    if (event) {
      const { start, end } = eventTimes(event)
      return {
        summary: event.summary,
        location: event.location,
        description: event.description,
        allDay: event.all_day,
        start: event.all_day ? dayKey(start) : localInput(start),
        end: event.all_day ? dayKey(addDays(end, -1)) : localInput(end),
        zone: browserZone(),
        repeat: repeatOf(event.rule),
        attendees: event.attendees
          .filter((a) => a.email.toLowerCase() !== me.address.toLowerCase())
          .map((a) => ({ email: a.email, name: a.name, room: a.kind === 'ROOM' || a.kind === 'RESOURCE' })),
        organizer: { email: me.address, name: me.display_name },
      }
    }
    const day = parseDay(place.date)
    const [h, m] = (route.time ?? '09:00').split(':').map(Number)
    const startAt = new Date(day.getFullYear(), day.getMonth(), day.getDate(), h, m)
    return {
      summary: '',
      location: '',
      description: '',
      allDay: false,
      start: localInput(startAt),
      end: localInput(new Date(startAt.getTime() + 3600000)),
      zone: browserZone(),
      repeat: 'none',
      attendees: [],
      organizer: { email: me.address, name: me.display_name },
    }
  })
  // The occurrence's times when the form was opened: changing the whole series moves it by what they moved.
  const [opened] = useState<Occurrence>(() => ({ start: fields.start, end: fields.end }))
  // A repeating event is changed for the open occurrence only, unless "All occurrences" is chosen.
  const series = !!event?.recurring && !!event.recurrence_id
  const [scope, setScope] = useState<'one' | 'all'>('one')
  const onlyThis = series && scope === 'one'
  const [calendarId, setCalendarId] = useState(event?.calendar ?? writable[0]?.id ?? '')
  const [error, setError] = useState<string | null>(null)
  const [pending, setPending] = useState('')
  const set = (patch: Partial<EventFields>) => {
    setFields({ ...fields, ...patch })
    setError(null)
  }
  const roomList = rooms.data ?? []
  const roomAddresses = new Set(roomList.map((r) => r.address.toLowerCase()))
  const people = fields.attendees.map((a) => a.email)
  const save = useMutation({
    mutationFn: async () => {
      const cal = calendars.find((c) => c.id === calendarId)
      if (!cal) throw new Error('no calendar')
      if (event) {
        const entry = await loadEntry(event.href)
        const next = onlyThis ? changeOccurrence(entry.ics, event.recurrence_id, fields) : changeEvent(entry.ics, fields, undefined, series ? opened : undefined)
        await storeEntry(event.href, next, entry.etag)
      } else {
        const uid = newUID()
        await storeEntry(`${cal.href}${encodeURIComponent(uid)}.ics`, newEvent(fields, uid), null)
      }
    },
    onSettled: () => client.invalidateQueries({ queryKey: ['account', 'calendar'] }),
  })
  const back = event ? calendarHref({ ...place, event: event.href, rid: event.recurrence_id || undefined }) : calendarHref(place)

  const onSubmit = async (ev: FormEvent) => {
    ev.preventDefault()
    if (pending.trim()) {
      setError(t({ defaultMessage: 'Finish the address you started typing, or remove it.' }))
      return
    }
    if (fields.end < fields.start) {
      setError(t({ defaultMessage: 'The end is before the start.' }))
      return
    }
    try {
      await save.mutateAsync()
      toast.success(fields.attendees.length ? t({ defaultMessage: 'Saved. The people invited are told.' }) : t({ defaultMessage: 'Saved.' }))
      navigate(calendarHref({ ...place, date: fields.start.slice(0, 10) }))
    } catch (err) {
      setError(accountErrorMessage(err))
    }
  }

  return (
    <form className="calendar-form" onSubmit={onSubmit} noValidate>
      <header className="mail-compose-head">
        <h2>{onlyThis ? t({ defaultMessage: 'Edit this occurrence' }) : event ? t({ defaultMessage: 'Edit event' }) : t({ defaultMessage: 'New event' })}</h2>
        <a href={back} onClick={go(back)} className="mail-icon-button" aria-label={t({ defaultMessage: 'Close' })} data-tip={t({ defaultMessage: 'Close' })}>
          <CloseIcon />
        </a>
      </header>
      <div className="form">
        {series ? (
          <fieldset className="calendar-scope">
            <legend className="visually-hidden">{t({ defaultMessage: 'What to change' })}</legend>
            {(['one', 'all'] as const).map((v) => (
              <label key={v}>
                <input type="radio" name="scope" value={v} checked={scope === v} onChange={() => setScope(v)} />
                <span>{v === 'one' ? t({ defaultMessage: 'This occurrence' }) : t({ defaultMessage: 'All occurrences' })}</span>
              </label>
            ))}
          </fieldset>
        ) : null}
        <Field name="summary">
          <FieldLabel>{t({ defaultMessage: 'Title' })}</FieldLabel>
          <Input value={fields.summary} onValueChange={(summary) => set({ summary })} autoFocus maxLength={500} />
        </Field>
        <label className="calendar-check">
          <Checkbox checked={fields.allDay} onCheckedChange={(on) => {
            const allDay = on === true
            if (allDay) set({ allDay, start: fields.start.slice(0, 10), end: fields.end.slice(0, 10) })
            else set({ allDay, start: `${fields.start.slice(0, 10)}T09:00`, end: `${fields.end.slice(0, 10)}T10:00` })
          }}>
            <CheckboxIndicator />
          </Checkbox>
          {t({ defaultMessage: 'All day' })}
        </label>
        <div className="calendar-form-times">
          <Field name="start">
            <FieldLabel>{t({ defaultMessage: 'Starts' })}</FieldLabel>
            <Input type={fields.allDay ? 'date' : 'datetime-local'} value={fields.start} onValueChange={(start) => {
              // Moving the start moves the end with it.
              const length = new Date(fields.end).getTime() - new Date(fields.start).getTime()
              const next = new Date(new Date(start).getTime() + (Number.isFinite(length) ? length : 3600000))
              set({ start, end: fields.allDay ? dayKey(addDays(parseDay(start), Math.round(length / 86400000) || 0)) : localInput(next) })
            }} />
          </Field>
          <Field name="end">
            <FieldLabel>{t({ defaultMessage: 'Ends' })}</FieldLabel>
            <Input type={fields.allDay ? 'date' : 'datetime-local'} value={fields.end} onValueChange={(end) => set({ end })} />
          </Field>
        </div>
        {onlyThis && event ? null : (
          <div className="calendar-form-times">
            <Field name="repeat">
              <FieldLabel>{t({ defaultMessage: 'Repeats' })}</FieldLabel>
              <Select value={fields.repeat} onValueChange={(v) => v && set({ repeat: v as Repeat })}>
                <SelectTrigger>
                  <SelectValue>{repeatText(fields.repeat)}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {(['none', 'daily', 'weekly', 'monthly', 'yearly'] as Repeat[]).map((r) => (
                    <SelectItem key={r} value={r}>{repeatText(r)}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            {writable.length > 1 && !event ? (
              <Field name="calendar">
                <FieldLabel>{t({ defaultMessage: 'Calendar' })}</FieldLabel>
                <Select value={calendarId} onValueChange={(v) => v && setCalendarId(v)}>
                  <SelectTrigger>
                    <SelectValue>{calendarName(writable.find((c) => c.id === calendarId) ?? writable[0])}</SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {writable.map((c) => (
                      <SelectItem key={c.id} value={c.id}>{calendarName(c)}</SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            ) : null}
          </div>
        )}
        <Field name="location">
          <FieldLabel>{t({ defaultMessage: 'Place' })}</FieldLabel>
          <Input value={fields.location} onValueChange={(location) => set({ location })} maxLength={500} />
        </Field>
        <AddressPicker
          label={t({ defaultMessage: 'Invite people and rooms' })}
          name="attendees"
          value={people}
          onChange={(list) =>
            set({
              attendees: list.map((email) => {
                const old = fields.attendees.find((a) => a.email === email)
                const room = roomList.find((r) => r.address.toLowerCase() === email.toLowerCase())
                return old ?? { email, name: room?.name, room: roomAddresses.has(email.toLowerCase()) }
              }),
            })
          }
          onTextChange={setPending}
          suggestions={[
            ...roomList.map((r) => ({ address: r.address, hint: r.name, name: r.name })),
            ...suggestions,
          ]}
          exclude={[me.address]}
          max={50}
          description={t({ defaultMessage: 'They get an invitation and can answer it; a room is booked when it is free.' })}
        />
        {people.length > 0 && !fields.allDay ? <Availability people={people} day={fields.start.slice(0, 10)} start={fields.start} end={fields.end} /> : null}
        <Field name="description">
          <FieldLabel>{t({ defaultMessage: 'Notes' })}</FieldLabel>
          <Textarea value={fields.description} rows={4} onValueChange={(description) => set({ description })} />
        </Field>
        {error ? <p className="notice" data-tone="danger" role="alert">{error}</p> : null}
        <div className="mail-compose-actions">
          <Button type="submit" data-variant="solid" disabled={save.isPending || writable.length === 0}>
            {save.isPending ? t({ defaultMessage: 'Saving…' }) : people.length ? t({ defaultMessage: 'Save and invite' }) : t({ defaultMessage: 'Save' })}
          </Button>
          <Button render={<a href={back} onClick={go(back)} />}>{t({ defaultMessage: 'Cancel' })}</Button>
        </div>
      </div>
    </form>
  )
}

function repeatText(r: Repeat): string {
  switch (r) {
    case 'daily':
      return t({ defaultMessage: 'Every day' })
    case 'weekly':
      return t({ defaultMessage: 'Every week' })
    case 'monthly':
      return t({ defaultMessage: 'Every month' })
    case 'yearly':
      return t({ defaultMessage: 'Every year' })
  }
  return t({ defaultMessage: 'Does not repeat' })
}

// When the people invited are busy on the day of the event, from 7 to 20 o'clock, with the event marked.
function Availability({ people, day, start, end }: { people: string[]; day: string; start: string; end: string }) {
  const d = parseDay(day)
  const from = new Date(d.getFullYear(), d.getMonth(), d.getDate(), 7)
  const to = new Date(d.getFullYear(), d.getMonth(), d.getDate(), 20)
  const busy = useQuery({
    queryKey: ['account', 'calendar', 'busy', day, ...people],
    queryFn: () => loadBusy(people.slice(0, 20), from, to),
  })
  const span = to.getTime() - from.getTime()
  const pos = (t0: Date) => Math.min(100, Math.max(0, ((t0.getTime() - from.getTime()) / span) * 100))
  const mark = { left: pos(new Date(start)), right: 100 - pos(new Date(end)) }
  return (
    <section className="calendar-availability" aria-label={t({ defaultMessage: 'When they are busy' })}>
      <h3>{t({ defaultMessage: 'When they are busy on {date}' }, { date: formatDate(d) })}</h3>
      {busy.isPending ? (
        <LoadingState />
      ) : busy.isError ? (
        <p className="muted">{accountErrorMessage(busy.error)}</p>
      ) : (
        <ul>
          {busy.data.map((b: Busy) => (
            <li key={b.address}>
              <span className="calendar-availability-name">{b.address}</span>
              {b.known ? (
                <span className="calendar-availability-bar">
                  <span className="calendar-availability-mark" ref={(el) => {
                    el?.style.setProperty('left', `${mark.left}%`)
                    el?.style.setProperty('right', `${mark.right}%`)
                  }} />
                  {b.busy.map((p, i) => (
                    <span key={i} className="calendar-availability-busy" data-tentative={p.tentative || undefined}
                      ref={(el) => {
                        el?.style.setProperty('left', `${pos(new Date(p.start))}%`)
                        el?.style.setProperty('right', `${100 - pos(new Date(p.end))}%`)
                      }} />
                  ))}
                  <span className="visually-hidden">
                    {b.busy.length === 0
                      ? t({ defaultMessage: 'free all day' })
                      : b.busy.map((p) => `${formatTime(new Date(p.start))}–${formatTime(new Date(p.end))}`).join(', ')}
                  </span>
                </span>
              ) : (
                <span className="muted">{t({ defaultMessage: 'Not known' })}</span>
              )}
            </li>
          ))}
        </ul>
      )}
      <p className="muted calendar-availability-scale">
        {formatTime(from)} – {formatTime(to)}
      </p>
    </section>
  )
}

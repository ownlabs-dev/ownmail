import { formatDate, formatLongDate, formatTime } from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import type { CalendarEvent } from './api.ts'
import { addDays, dayKey, eventTimes } from './dates.ts'

// Words for events, shared by the calendar and the invitations shown in the mail.

export function eventTitle(e: CalendarEvent): string {
  return e.summary.trim() || t({ defaultMessage: '(no title)' })
}

// When an event takes place, in words.
export function whenText(e: CalendarEvent): string {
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

export function answerText(partstat: string): string {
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

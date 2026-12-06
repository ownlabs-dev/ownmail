import type { CalendarEvent } from './api.ts'

// Days, weeks and months of the calendar in the browser, in the browser's time zone.

export type Mode = 'month' | 'week' | 'day'

// A day as YYYY-MM-DD in local time.
export function dayKey(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

export function parseDay(key: string): Date {
  const [y, m, d] = key.split('-').map(Number)
  return new Date(y, (m || 1) - 1, d || 1)
}

export function addDays(d: Date, n: number): Date {
  const out = new Date(d)
  out.setDate(out.getDate() + n)
  return out
}

export function startOfWeek(d: Date, firstDay: number): Date {
  const diff = (d.getDay() - firstDay + 7) % 7
  return addDays(new Date(d.getFullYear(), d.getMonth(), d.getDate()), -diff)
}

// The days a view shows: whole weeks for a month, seven days for a week, one day.
export function viewDays(mode: Mode, anchor: Date, firstDay: number): Date[] {
  let start: Date
  let count: number
  if (mode === 'month') {
    start = startOfWeek(new Date(anchor.getFullYear(), anchor.getMonth(), 1), firstDay)
    const last = new Date(anchor.getFullYear(), anchor.getMonth() + 1, 0)
    const end = addDays(startOfWeek(last, firstDay), 7)
    count = Math.round((end.getTime() - start.getTime()) / 86400000)
  } else if (mode === 'week') {
    start = startOfWeek(anchor, firstDay)
    count = 7
  } else {
    start = new Date(anchor.getFullYear(), anchor.getMonth(), anchor.getDate())
    count = 1
  }
  return Array.from({ length: count }, (_, i) => addDays(start, i))
}

// The anchor of the next or previous span.
export function step(mode: Mode, anchor: Date, dir: 1 | -1): Date {
  if (mode === 'month') return new Date(anchor.getFullYear(), anchor.getMonth() + dir, 1)
  return addDays(anchor, mode === 'week' ? 7 * dir : dir)
}

// When an event starts and ends in local time (all-day events at local midnight, the end exclusive).
export function eventTimes(e: CalendarEvent): { start: Date; end: Date } {
  if (e.all_day) return { start: parseDay(e.start), end: parseDay(e.end) }
  return { start: new Date(e.start), end: new Date(e.end) }
}

// Whether an event is shown on a day (local).
export function onDay(e: CalendarEvent, day: Date): boolean {
  const { start, end } = eventTimes(e)
  const dayStart = day.getTime()
  const dayEnd = addDays(day, 1).getTime()
  return start.getTime() < dayEnd && (end.getTime() > dayStart || (end.getTime() === start.getTime() && start.getTime() >= dayStart))
}

// Events shown in a day's column of hours: not all-day, not longer than a day.
export function timed(e: CalendarEvent): boolean {
  if (e.all_day) return false
  const { start, end } = eventTimes(e)
  return end.getTime() - start.getTime() < 86400000
}

export type Placed = { event: CalendarEvent; top: number; height: number; column: number; columns: number }

// Places a day's timed events in its column: top and height in minutes from midnight, side by side where they
// overlap.
export function placeDay(events: CalendarEvent[], day: Date): Placed[] {
  const dayStart = day.getTime()
  const items = events
    .filter((e) => timed(e) && onDay(e, day))
    .map((e) => {
      const { start, end } = eventTimes(e)
      const top = Math.max(0, (start.getTime() - dayStart) / 60000)
      const bottom = Math.min(1440, (end.getTime() - dayStart) / 60000)
      return { event: e, top, height: Math.max(bottom - top, 20) }
    })
    .sort((a, b) => a.top - b.top || b.height - a.height)
  const out: Placed[] = []
  let group: Placed[] = []
  let groupEnd = -1
  const flush = () => {
    const columns = Math.max(1, ...group.map((p) => p.column + 1))
    for (const p of group) p.columns = columns
    out.push(...group)
    group = []
  }
  for (const it of items) {
    if (it.top >= groupEnd && group.length) flush()
    const used = new Set(group.filter((p) => p.top + p.height > it.top).map((p) => p.column))
    let column = 0
    while (used.has(column)) column++
    group.push({ ...it, column, columns: 1 })
    groupEnd = Math.max(groupEnd, it.top + it.height)
  }
  if (group.length) flush()
  return out
}

// A wall-clock time for a form field ("2026-03-02T09:00") from a date.
export function localInput(d: Date): string {
  return `${dayKey(d)}T${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

export function browserZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
}

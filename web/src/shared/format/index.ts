import { t } from '../i18n/index.ts'

// Dates and times follow the browser's locale (a German browser gets 02.12.2028 and 18:00, an
// American one Dec 2, 2028 and 6:00 PM), everywhere in the interface: format them only through
// these helpers, never with a fixed locale. The words around them are in the interface's language
// (src/shared/i18n). Tests pass a locale and a time zone.
export type DateFormatOptions = { locale?: string; timeZone?: string }

const formatters = new Map<string, Intl.DateTimeFormat>()

function formatter(style: Intl.DateTimeFormatOptions, { locale, timeZone }: DateFormatOptions = {}): Intl.DateTimeFormat {
  const key = JSON.stringify([locale ?? '', timeZone ?? '', style])
  let found = formatters.get(key)
  if (!found) {
    found = new Intl.DateTimeFormat(locale, { ...style, timeZone })
    formatters.set(key, found)
  }
  return found
}

// The hour as the locale writes it in a short time (6:00 PM, 18:00, 06:00), for formats that add
// a weekday and so cannot use timeStyle.
function shortTime(options?: DateFormatOptions): Intl.DateTimeFormatOptions {
  const twelve = formatter({ timeStyle: 'short' }, options).resolvedOptions().hour12
  return { hour: twelve ? 'numeric' : '2-digit', minute: '2-digit' }
}

function parse(value: string | Date): Date | null {
  const date = value instanceof Date ? value : new Date(value)
  return Number.isNaN(date.getTime()) ? null : date
}

function format(value: string | Date, style: Intl.DateTimeFormatOptions, options?: DateFormatOptions): string {
  const date = parse(value)
  return date ? formatter(style, options).format(date) : t({ defaultMessage: 'Unknown date' })
}

/** Date and time: "Dec 2, 2028, 6:00 PM", "02.12.2028, 18:00". */
export function formatDateTime(value: string | Date, options?: DateFormatOptions): string {
  return format(value, { dateStyle: 'medium', timeStyle: 'short' }, options)
}

/** The date alone: "Dec 2, 2028", "02.12.2028". */
export function formatDate(value: string | Date, options?: DateFormatOptions): string {
  return format(value, { dateStyle: 'medium' }, options)
}

/** The time alone: "6:00 PM", "18:00". */
export function formatTime(value: string | Date, options?: DateFormatOptions): string {
  return format(value, { timeStyle: 'short' }, options)
}

/** The day's short name: "Tue", "Di.". */
export function formatWeekday(value: string | Date, options?: DateFormatOptions): string {
  return format(value, { weekday: 'short' }, options)
}

/** The day's short name and the time: "Tue 6:00 PM", "Di., 18:00". */
export function formatWeekdayTime(value: string | Date, options?: DateFormatOptions): string {
  return format(value, { weekday: 'short', ...shortTime(options) }, options)
}

/** Month and year: "December 2028", "Dezember 2028". */
export function formatMonthYear(value: string | Date, options?: DateFormatOptions): string {
  return format(value, { month: 'long', year: 'numeric' }, options)
}

/** Day and month, short: "Dec 2", "2. Dez.". */
export function formatDayMonth(value: string | Date, options?: DateFormatOptions): string {
  return format(value, { day: 'numeric', month: 'short' }, options)
}

/** The month's short name: "Dec", "Dez.". */
export function formatShortMonth(value: string | Date, options?: DateFormatOptions): string {
  return format(value, { month: 'short' }, options)
}

/** The day of the month: "2". */
export function formatDayOfMonth(value: string | Date, options?: DateFormatOptions): string {
  return format(value, { day: 'numeric' }, options)
}

/** The full date with the day's name: "Tuesday, December 2, 2028", "Dienstag, 2. Dezember 2028". */
export function formatLongDate(value: string | Date, options?: DateFormatOptions): string {
  return format(value, { dateStyle: 'full' }, options)
}

/** The first day of the week in the browser's locale: 0 Sunday … 6 Saturday. */
export function firstDayOfWeek(locale?: string): number {
  try {
    const loc = new Intl.Locale(locale ?? navigator.language) as Intl.Locale & {
      getWeekInfo?: () => { firstDay: number }
      weekInfo?: { firstDay: number }
    }
    const info = loc.getWeekInfo?.() ?? loc.weekInfo
    if (info) return info.firstDay % 7
  } catch {
    // older browsers: Monday, as in most of the world
  }
  return 1
}

export function isoTimestamp(value: string): string | undefined {
  return parse(value)?.toISOString()
}

const VERSION_ID = /^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})(?:\.(\d{1,3}))?Z(?:-[0-9a-z]+)?$/i

export function parseReleaseDate(id: string): Date | null {
  const match = VERSION_ID.exec(id)
  if (!match) return null
  const [, year, month, day, hour, minute, second, millis] = match
  const date = new Date(
    Date.UTC(
      Number(year),
      Number(month) - 1,
      Number(day),
      Number(hour),
      Number(minute),
      Number(second),
      millis ? Number(millis.padEnd(3, '0')) : 0,
    ),
  )
  return Number.isNaN(date.getTime()) ? null : date
}

export function formatReleaseDate(id: string, options?: DateFormatOptions): string {
  const date = parseReleaseDate(id)
  return date ? formatDateTime(date, options) : t({ defaultMessage: 'Unknown date' })
}

import { t } from '../../shared/i18n/index.ts'
import { AccountError, request, sessionEndedMessage } from '../api.ts'

// The calendar in the browser reads through the mailbox area's API and writes through the mail service's calendar
// tree (/dav/), like calendar programs, with the area's session.

export type Calendar = {
  id: string
  name: string
  color: string
  own: boolean
  writable: boolean
  owner: string
  href: string
}

export type Person = { email: string; name: string; partstat?: string; kind?: string }

export type CalendarEvent = {
  calendar: string
  href: string
  etag: string
  uid: string
  recurrence_id: string
  recurring: boolean
  summary: string
  location: string
  description: string
  // RFC 3339 in UTC, or YYYY-MM-DD for all-day events (the end exclusive).
  start: string
  end: string
  all_day: boolean
  status: string
  rule: string
  organizer: Person | null
  attendees: Person[]
  my_answer: string
  editable: boolean
}

export type CalendarSpan = { calendars: Calendar[]; events: CalendarEvent[]; incomplete: boolean }

export const calendarKey = (start: string, end: string) => ['account', 'calendar', start, end] as const

export async function loadCalendar(start: Date, end: Date): Promise<CalendarSpan> {
  const q = new URLSearchParams({ start: start.toISOString(), end: end.toISOString() })
  const out = await request<CalendarSpan>(`/calendar?${q}`)
  return {
    ...out,
    calendars: out.calendars ?? [],
    events: (out.events ?? []).map((e) => ({ ...e, attendees: e.attendees ?? [] })),
  }
}

export type Busy = { address: string; known: boolean; busy: { start: string; end: string; tentative: boolean }[] }

export async function loadBusy(addresses: string[], start: Date, end: Date): Promise<Busy[]> {
  const q = new URLSearchParams({ start: start.toISOString(), end: end.toISOString() })
  for (const a of addresses) q.append('address', a)
  return (await request<{ people: Busy[] }>(`/calendar/busy?${q}`)).people ?? []
}

export type Room = { address: string; name: string; kind: string; capacity: number }

export const roomsKey = ['account', 'calendar', 'rooms'] as const

export async function loadRooms(): Promise<Room[]> {
  return (await request<{ rooms: Room[] }>('/calendar/rooms')).rooms ?? []
}

function failure(status: number, text: string): AccountError {
  if (status === 401) return new AccountError(401, sessionEndedMessage())
  if (status === 412) {
    return new AccountError(412, t({ defaultMessage: 'This event was changed meanwhile. Open it again to see the changes.' }))
  }
  if (status === 403 && /no-conflict|booking|resource/i.test(text)) {
    return new AccountError(403, t({ defaultMessage: "A room or piece of equipment can't be booked at that time." }))
  }
  if (status === 403) return new AccountError(403, t({ defaultMessage: "You aren't allowed to change this calendar." }))
  if (status === 507) return new AccountError(507, t({ defaultMessage: 'Your mailbox is full.' }))
  if (status === 429) return new AccountError(429, t({ defaultMessage: 'Too many attempts. Wait a moment and try again.' }))
  return new AccountError(status, t({ defaultMessage: "The event couldn't be saved." }))
}

async function dav(method: string, href: string, body?: string, headers: Record<string, string> = {}): Promise<Response> {
  let response: Response
  try {
    response = await fetch(href, {
      method,
      credentials: 'same-origin',
      headers: { 'X-Ownmail-Request': '1', ...headers },
      body,
    })
  } catch {
    throw new AccountError(0, t({ defaultMessage: "Can't reach the mail server. Check your connection and try again." }))
  }
  if (!response.ok) throw failure(response.status, await response.text().catch(() => ''))
  return response
}

// The entry as it is stored, with its ETag.
export async function loadEntry(href: string): Promise<{ ics: string; etag: string }> {
  const response = await dav('GET', href)
  return { ics: await response.text(), etag: (response.headers.get('ETag') ?? '').replace(/^W\//, '') }
}

// Stores an entry: a new one (etag null: only if there is none of that name) or a change of the one with etag.
export async function storeEntry(href: string, ics: string, etag: string | null): Promise<void> {
  await dav('PUT', href, ics, {
    'Content-Type': 'text/calendar; charset=utf-8',
    ...(etag ? { 'If-Match': etag.startsWith('"') ? etag : `"${etag}"` } : { 'If-None-Match': '*' }),
  })
}

export async function deleteEntry(href: string, etag: string): Promise<void> {
  await dav('DELETE', href, undefined, { 'If-Match': etag.startsWith('"') ? etag : `"${etag}"` })
}

// An invitation that came by mail, as the server reads it (POST /account/api/calendar/invitation).
export type Invitation = {
  method: string
  uid: string
  sequence: number
  event: CalendarEvent
  me: string
  organizer: boolean
  existing: { calendar: string; href: string; etag: string; sequence: number; my_answer: string; cancelled: boolean } | null
  target: string
}

export const invitationKey = (accountId: string, blobId: string) => ['account', 'calendar', 'invitation', accountId, blobId] as const

export async function readInvitation(ics: string): Promise<Invitation> {
  return request<Invitation>('/calendar/invitation', { method: 'POST', body: { ics } })
}

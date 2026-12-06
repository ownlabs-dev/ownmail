import { describe, expect, it } from 'vitest'
import { answer, changeEvent, fold, newEvent, skipOccurrence, unfold, type EventFields } from './ical.ts'

const now = new Date('2026-03-01T12:00:00Z')
const base: EventFields = {
  summary: 'Planning; next steps, all',
  location: 'Room 1',
  description: 'Line one\nLine two',
  allDay: false,
  start: '2026-03-02T09:00',
  end: '2026-03-02T10:30',
  zone: 'Europe/Berlin',
  repeat: 'none',
  attendees: [],
  organizer: { email: 'alice@example.org', name: 'Alice' },
}

describe('calendar entries', () => {
  it('writes a new event', () => {
    const ics = newEvent(base, 'u1@ownmail', now)
    const lines = unfold(ics)
    expect(lines).toContain('DTSTART;TZID=Europe/Berlin:20260302T090000')
    expect(lines).toContain('DTEND;TZID=Europe/Berlin:20260302T103000')
    expect(lines).toContain('SUMMARY:Planning\\; next steps\\, all')
    expect(lines).toContain('DESCRIPTION:Line one\\nLine two')
    expect(lines.some((l) => l.startsWith('ORGANIZER'))).toBe(false)
    expect(ics.endsWith('\r\n')).toBe(true)
  })

  it('writes all-day events with an exclusive end', () => {
    const lines = unfold(newEvent({ ...base, allDay: true, start: '2026-03-05', end: '2026-03-06' }, 'u', now))
    expect(lines).toContain('DTSTART;VALUE=DATE:20260305')
    expect(lines).toContain('DTEND;VALUE=DATE:20260307')
  })

  it('invites people and rooms', () => {
    const lines = unfold(newEvent({ ...base, attendees: [{ email: 'bob@example.org' }, { email: 'room@example.org', name: 'Room, big', room: true }] }, 'u', now))
    expect(lines).toContain('ORGANIZER;CN=Alice:mailto:alice@example.org')
    expect(lines.filter((l) => l.startsWith('ATTENDEE'))).toHaveLength(3)
    expect(lines).toContain('ATTENDEE;CN="Room, big";CUTYPE=ROOM;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:room@example.org')
  })

  it('folds long lines without splitting characters', () => {
    const folded = fold(`SUMMARY:${'ü'.repeat(60)}`)
    for (const part of folded.split('\r\n')) expect(new TextEncoder().encode(part).length).toBeLessThanOrEqual(75)
    expect(unfold(folded)[0]).toBe(`SUMMARY:${'ü'.repeat(60)}`)
  })

  const program = [
    'BEGIN:VCALENDAR', 'VERSION:2.0', 'PRODID:other', 'BEGIN:VEVENT', 'UID:s', 'DTSTAMP:20260101T000000Z', 'SEQUENCE:2',
    'DTSTART;TZID=Europe/Berlin:20260302T090000', 'DURATION:PT1H', 'RRULE:FREQ=WEEKLY;BYDAY=MO;COUNT=10', 'SUMMARY:Old',
    'ORGANIZER:mailto:alice@example.org', 'ATTENDEE;PARTSTAT=ACCEPTED:mailto:bob@example.org', 'X-OTHER:keep',
    'BEGIN:VALARM', 'ACTION:DISPLAY', 'TRIGGER:-PT15M', 'END:VALARM', 'END:VEVENT',
    'BEGIN:VEVENT', 'UID:s', 'RECURRENCE-ID;TZID=Europe/Berlin:20260309T090000', 'DTSTART;TZID=Europe/Berlin:20260309T100000',
    'DURATION:PT1H', 'SUMMARY:Moved', 'END:VEVENT', 'END:VCALENDAR', '',
  ].join('\r\n')

  it('changes an event and keeps what it does not show', () => {
    const f: EventFields = { ...base, summary: 'New', repeat: 'weekly', attendees: [{ email: 'bob@example.org' }, { email: 'cat@example.org' }] }
    const lines = unfold(changeEvent(program, f, now))
    expect(lines).toContain('SUMMARY:New')
    expect(lines).toContain('RRULE:FREQ=WEEKLY;BYDAY=MO;COUNT=10')
    expect(lines).toContain('X-OTHER:keep')
    expect(lines).toContain('TRIGGER:-PT15M')
    expect(lines).toContain('SEQUENCE:3')
    expect(lines).toContain('ATTENDEE;PARTSTAT=ACCEPTED:mailto:bob@example.org')
    expect(lines.some((l) => l.includes('mailto:cat@example.org') && l.includes('NEEDS-ACTION'))).toBe(true)
    expect(lines.filter((l) => l === 'BEGIN:VEVENT')).toHaveLength(2)
    expect(lines.some((l) => l.startsWith('DURATION'))).toBe(true) // the override's
    expect(lines.filter((l) => l.startsWith('DURATION'))).toHaveLength(1)
    // No longer repeating: the changed occurrence goes.
    const single = unfold(changeEvent(program, { ...f, repeat: 'none' }, now))
    expect(single.filter((l) => l === 'BEGIN:VEVENT')).toHaveLength(1)
  })

  it('skips one occurrence', () => {
    const lines = unfold(skipOccurrence(program, '20260309T080000Z', now))
    expect(lines).toContain('EXDATE:20260309T080000Z')
    expect(lines.filter((l) => l === 'BEGIN:VEVENT')).toHaveLength(2)
    const lines2 = unfold(skipOccurrence(program, '20260316T080000Z', now))
    expect(lines2).toContain('SEQUENCE:3')
  })

  it('answers an invitation', () => {
    const lines = unfold(answer(program, ['Bob@example.org'], 'DECLINED', now))
    expect(lines).toContain('ATTENDEE;PARTSTAT=DECLINED:mailto:bob@example.org')
    expect(lines).toContain('ORGANIZER:mailto:alice@example.org')
  })
})

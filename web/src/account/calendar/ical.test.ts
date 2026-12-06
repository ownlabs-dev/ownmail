import { describe, expect, it } from 'vitest'
import { answer, changeEvent, changeOccurrence, fold, newEvent, skipOccurrence, unfold, type EventFields } from './ical.ts'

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
    // The changed occurrence of 9 March (named in Berlin time) is that occurrence: it goes with it.
    const lines = unfold(skipOccurrence(program, '20260309T080000Z', now))
    expect(lines).toContain('EXDATE:20260309T080000Z')
    expect(lines.filter((l) => l === 'BEGIN:VEVENT')).toHaveLength(1)
    const lines2 = unfold(skipOccurrence(program, '20260316T080000Z', now))
    expect(lines2).toContain('SEQUENCE:3')
  })

  it('answers an invitation', () => {
    const lines = unfold(answer(program, ['Bob@example.org'], 'DECLINED', now))
    expect(lines).toContain('ATTENDEE;PARTSTAT=DECLINED:mailto:bob@example.org')
    expect(lines).toContain('ORGANIZER:mailto:alice@example.org')
  })

  const occurrence: EventFields = { ...base, summary: 'Just this once', start: '2026-03-16T11:00', end: '2026-03-16T12:00', repeat: 'weekly',
    attendees: [{ email: 'bob@example.org' }] }

  it('changes one occurrence into a changed occurrence of its own', () => {
    const lines = unfold(changeOccurrence(program, '20260316T080000Z', occurrence, now))
    const evs = lines.join('\n').split('BEGIN:VEVENT').slice(1)
    expect(evs).toHaveLength(3)
    const added = evs[1]
    expect(added).toContain('RECURRENCE-ID:20260316T080000Z')
    expect(added).toContain('UID:s')
    expect(added).toContain('SUMMARY:Just this once')
    expect(added).toContain('DTSTART;TZID=Europe/Berlin:20260316T110000')
    expect(added).not.toContain('RRULE')
    expect(added).toContain('SEQUENCE:3')
    expect(added).toContain('X-OTHER:keep')
    expect(added).toContain('TRIGGER:-PT15M')
    // Bob keeps his answer; the series itself is unchanged.
    expect(added).toContain('ATTENDEE;PARTSTAT=ACCEPTED:mailto:bob@example.org')
    expect(evs[0]).toContain('SUMMARY:Old')
    expect(evs[0]).toContain('RRULE:FREQ=WEEKLY;BYDAY=MO;COUNT=10')
    // The alarm stays a part of its own, after the event's lines.
    expect(added.indexOf('BEGIN:VALARM')).toBeGreaterThan(added.indexOf('SUMMARY'))
  })

  it('changes a changed occurrence named in another zone', () => {
    const lines = unfold(changeOccurrence(program, '20260309T080000Z', { ...occurrence, start: '2026-03-09T14:00', end: '2026-03-09T15:00' }, now))
    expect(lines.filter((l) => l === 'BEGIN:VEVENT')).toHaveLength(2)
    expect(lines).toContain('RECURRENCE-ID;TZID=Europe/Berlin:20260309T090000')
    expect(lines).toContain('DTSTART;TZID=Europe/Berlin:20260309T140000')
    expect(lines).not.toContain('SUMMARY:Moved')
    expect(lines).toContain('SEQUENCE:1')
  })

  it('changes one occurrence of an all-day series', () => {
    const allDay = program.replace('DTSTART;TZID=Europe/Berlin:20260302T090000', 'DTSTART;VALUE=DATE:20260302').replace('DURATION:PT1H', 'DURATION:P1D')
    const lines = unfold(changeOccurrence(allDay, '20260316', { ...occurrence, allDay: true, start: '2026-03-17', end: '2026-03-17' }, now))
    expect(lines).toContain('RECURRENCE-ID;VALUE=DATE:20260316')
    expect(lines).toContain('DTSTART;VALUE=DATE:20260317')
  })

  it('moves the series by what its open occurrence moved', () => {
    // Opened on 16 March at 9:00 and moved to 10:30: the series still starts on 2 March, at 10:30.
    const f = { ...occurrence, summary: 'Old', start: '2026-03-16T10:30', end: '2026-03-16T11:00' }
    const lines = unfold(changeEvent(program, f, now, { start: '2026-03-16T09:00', end: '2026-03-16T10:00' }))
    expect(lines).toContain('DTSTART;TZID=Europe/Berlin:20260302T103000')
    expect(lines).toContain('DTEND;TZID=Europe/Berlin:20260302T110000')
    expect(lines.filter((l) => l.startsWith('DTSTART'))).toHaveLength(2)
    // The changed occurrence still names its occurrence of the moved series.
    expect(lines).toContain('RECURRENCE-ID;TZID=Europe/Berlin:20260309T103000')
    const skipped = unfold(changeEvent(skipOccurrence(program, '20260316T080000Z', now), f, now, { start: '2026-03-16T09:00', end: '2026-03-16T10:00' }))
    expect(skipped).toContain('EXDATE:20260316T093000Z')
  })
})

import { describe, expect, it } from 'vitest'
import { unfold } from '../calendar/ical.ts'
import { changeTask, newTask, setDone } from './ical.ts'

const now = new Date('2026-03-01T12:00:00Z')
const program = [
  'BEGIN:VCALENDAR', 'VERSION:2.0', 'PRODID:other', 'BEGIN:VTODO', 'UID:t', 'DTSTAMP:20260101T000000Z',
  'SUMMARY:Old', 'DUE;TZID=Europe/Berlin:20260311T150000', 'X-APPLE-SORT-ORDER:12',
  'BEGIN:VALARM', 'ACTION:DISPLAY', 'TRIGGER:-PT15M', 'END:VALARM', 'END:VTODO', 'END:VCALENDAR', '',
].join('\r\n')

describe('tasks', () => {
  it('writes a new task', () => {
    const lines = unfold(newTask({ summary: 'Milk', description: '', due: '2026-03-10', priority: 1 }, 'u', now))
    expect(lines).toContain('BEGIN:VTODO')
    expect(lines).toContain('DUE;VALUE=DATE:20260310')
    expect(lines).toContain('PRIORITY:1')
    expect(lines).toContain('STATUS:NEEDS-ACTION')
  })

  it('changes a task and keeps what it does not show', () => {
    const lines = unfold(changeTask(program, { summary: 'New', description: 'x', due: '2026-03-11', priority: 0 }, false, now))
    expect(lines).toContain('SUMMARY:New')
    expect(lines).toContain('DUE;TZID=Europe/Berlin:20260311T150000')
    expect(lines).toContain('X-APPLE-SORT-ORDER:12')
    expect(lines).toContain('TRIGGER:-PT15M')
    const moved = unfold(changeTask(program, { summary: 'New', description: '', due: '', priority: 0 }, true, now))
    expect(moved.some((l) => l.startsWith('DUE'))).toBe(false)
  })

  it('marks done and open again', () => {
    const done = setDone(program, true, now)
    expect(unfold(done)).toEqual(expect.arrayContaining(['STATUS:COMPLETED', 'COMPLETED:20260301T120000Z', 'PERCENT-COMPLETE:100']))
    const open = unfold(setDone(done, false, now))
    expect(open).toContain('STATUS:NEEDS-ACTION')
    expect(open.some((l) => l.startsWith('COMPLETED'))).toBe(false)
  })
})

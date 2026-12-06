import { escapeText, join, nameOf, unfold, utcStamp } from '../calendar/ical.ts'

// Writing tasks (VTODO) for the task list in the browser. As for events, a change touches only the lines this page
// shows and keeps the rest (alarms, sub-tasks, fields of other programs).

export type TaskFields = {
  summary: string
  description: string
  // YYYY-MM-DD, or "" for none.
  due: string
  // 1 high, 5 medium, 9 low, 0 none.
  priority: number
}

function dueLine(due: string): string[] {
  return due ? [`DUE;VALUE=DATE:${due.replace(/-/g, '')}`] : []
}

function fieldLines(f: TaskFields): string[] {
  const out = [`SUMMARY:${escapeText(f.summary)}`]
  if (f.description) out.push(`DESCRIPTION:${escapeText(f.description)}`)
  if (f.priority) out.push(`PRIORITY:${f.priority}`)
  return out
}

export function newTask(f: TaskFields, uid: string, now = new Date()): string {
  return join([
    'BEGIN:VCALENDAR',
    'VERSION:2.0',
    'PRODID:-//OwnMail//Tasks in the browser//EN',
    'BEGIN:VTODO',
    `UID:${uid}`,
    `DTSTAMP:${utcStamp(now)}`,
    `CREATED:${utcStamp(now)}`,
    'STATUS:NEEDS-ACTION',
    ...dueLine(f.due),
    ...fieldLines(f),
    'END:VTODO',
    'END:VCALENDAR',
  ])
}

// The first task of an entry (not a changed occurrence).
function taskBlock(lines: string[]): { start: number; end: number } {
  let depth = 0
  let start = -1
  for (let i = 0; i < lines.length; i++) {
    const u = lines[i].toUpperCase()
    if (u.startsWith('BEGIN:')) {
      if (depth === 1 && u === 'BEGIN:VTODO') start = i
      depth++
    } else if (u.startsWith('END:')) {
      depth--
      if (depth === 1 && u === 'END:VTODO' && start >= 0) {
        const body = lines.slice(start, i)
        if (!body.some((l) => nameOf(l) === 'RECURRENCE-ID')) return { start, end: i }
        start = -1
      }
    }
  }
  throw new Error('no task')
}

// Rewrites the task's own lines: drop names, add lines, count SEQUENCE up.
function rewrite(ics: string, drop: Set<string>, add: (old: string[]) => string[], now: Date): string {
  const lines = unfold(ics)
  const { start, end } = taskBlock(lines)
  const body = lines.slice(start + 1, end)
  let sequence = 0
  const kept: string[] = []
  const old: string[] = []
  for (const l of body) {
    const name = nameOf(l)
    if (name === 'SEQUENCE') {
      sequence = Number(l.slice(l.indexOf(':') + 1)) || 0
      continue
    }
    if (name === 'DTSTAMP' || name === 'LAST-MODIFIED') continue
    if (drop.has(name)) {
      old.push(l)
      continue
    }
    kept.push(l)
  }
  const next = [...kept, `DTSTAMP:${utcStamp(now)}`, `LAST-MODIFIED:${utcStamp(now)}`, `SEQUENCE:${sequence + 1}`, ...add(old)]
  return join([...lines.slice(0, start + 1), ...next, ...lines.slice(end)])
}

// Changes title, notes, due date and priority. A due date the page didn't change stays as it was written (also a
// time of day).
export function changeTask(ics: string, f: TaskFields, dueChanged: boolean, now = new Date()): string {
  const drop = new Set(['SUMMARY', 'DESCRIPTION', 'PRIORITY', ...(dueChanged ? ['DUE'] : [])])
  return rewrite(ics, drop, () => [...(dueChanged ? dueLine(f.due) : []), ...fieldLines(f)], now)
}

// Marks a task done or open again.
export function setDone(ics: string, done: boolean, now = new Date()): string {
  const drop = new Set(['STATUS', 'COMPLETED', 'PERCENT-COMPLETE'])
  return rewrite(
    ics,
    drop,
    () => (done ? ['STATUS:COMPLETED', `COMPLETED:${utcStamp(now)}`, 'PERCENT-COMPLETE:100'] : ['STATUS:NEEDS-ACTION']),
    now,
  )
}

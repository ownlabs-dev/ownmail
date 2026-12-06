// Writing calendar entries for the calendar in the browser. New events are written whole; changes to existing ones
// touch only the lines this page shows and keep everything else as the program that made it wrote it (alarms,
// time zones, fields of its own). The server checks every entry and sends invitations, answers and bookings.

// Lines as they are stored: unfolded, without line ends.
export function unfold(ics: string): string[] {
  return ics.replace(/\r\n/g, '\n').replace(/\n[ \t]/g, '').split('\n').filter((l) => l !== '')
}

// Folds a line at 75 octets, as iCalendar wants (never inside a character).
export function fold(line: string): string {
  const enc = new TextEncoder()
  if (enc.encode(line).length <= 75) return line
  const out: string[] = []
  let cur = ''
  let size = 0
  for (const ch of line) {
    const n = enc.encode(ch).length
    if (size + n > (out.length === 0 ? 75 : 74)) {
      out.push(cur)
      cur = ''
      size = 0
    }
    cur += ch
    size += n
  }
  out.push(cur)
  return out.join('\r\n ')
}

export function join(lines: string[]): string {
  return lines.map(fold).join('\r\n') + '\r\n'
}

export function escapeText(s: string): string {
  return s.replace(/\\/g, '\\\\').replace(/;/g, '\\;').replace(/,/g, '\\,').replace(/\r?\n/g, '\\n')
}

function escapeParam(s: string): string {
  const clean = s.replace(/["\r\n]/g, '')
  return /[;:,]/.test(clean) ? `"${clean}"` : clean
}

// The name of a line ("DTSTART" of "DTSTART;TZID=…:…").
export function nameOf(line: string): string {
  const m = /^[A-Za-z0-9-]+/.exec(line)
  return m ? m[0].toUpperCase() : ''
}

function pad(n: number, w = 2): string {
  return String(n).padStart(w, '0')
}

// A UTC date-time as iCalendar writes it.
export function utcStamp(d: Date): string {
  return `${d.getUTCFullYear()}${pad(d.getUTCMonth() + 1)}${pad(d.getUTCDate())}T${pad(d.getUTCHours())}${pad(d.getUTCMinutes())}${pad(d.getUTCSeconds())}Z`
}

// A local wall-clock time ("2026-03-02T09:00") as iCalendar writes it with a TZID.
function localStamp(local: string): string {
  const [date, time = '00:00'] = local.split('T')
  return `${date.replace(/-/g, '')}T${time.replace(/:/g, '').padEnd(6, '0').slice(0, 6)}`
}

function dateStamp(date: string): string {
  return date.replace(/-/g, '')
}

export type Repeat = 'none' | 'daily' | 'weekly' | 'monthly' | 'yearly'

export type EventFields = {
  summary: string
  location: string
  description: string
  allDay: boolean
  // All day: dates (YYYY-MM-DD), the end the last day; else local wall-clock times (YYYY-MM-DDTHH:MM) in zone.
  start: string
  end: string
  zone: string
  repeat: Repeat
  // People and rooms invited; empty: an event of one's own.
  attendees: { email: string; name?: string; room?: boolean }[]
  organizer: { email: string; name?: string }
}

function addDays(date: string, days: number): string {
  const d = new Date(`${date}T12:00:00Z`)
  d.setUTCDate(d.getUTCDate() + days)
  return d.toISOString().slice(0, 10)
}

// The lines of an event's times, rule and people.
function fieldLines(f: EventFields, keepRule: string | null): string[] {
  const out: string[] = []
  if (f.allDay) {
    out.push(`DTSTART;VALUE=DATE:${dateStamp(f.start)}`)
    out.push(`DTEND;VALUE=DATE:${dateStamp(addDays(f.end, 1))}`)
  } else {
    out.push(`DTSTART;TZID=${f.zone}:${localStamp(f.start)}`)
    out.push(`DTEND;TZID=${f.zone}:${localStamp(f.end)}`)
  }
  if (f.repeat !== 'none') {
    const freq = f.repeat.toUpperCase()
    // A rule of another program stays as it is while its frequency is kept.
    out.push(keepRule && new RegExp(`FREQ=${freq}(;|$)`).test(keepRule) ? `RRULE:${keepRule}` : `RRULE:FREQ=${freq}`)
  }
  out.push(`SUMMARY:${escapeText(f.summary)}`)
  if (f.location) out.push(`LOCATION:${escapeText(f.location)}`)
  if (f.description) out.push(`DESCRIPTION:${escapeText(f.description)}`)
  if (f.attendees.length > 0) {
    const org = f.organizer.name ? `;CN=${escapeParam(f.organizer.name)}` : ''
    out.push(`ORGANIZER${org}:mailto:${f.organizer.email}`)
    out.push(`ATTENDEE;CN=${escapeParam(f.organizer.name || f.organizer.email)};ROLE=CHAIR;PARTSTAT=ACCEPTED:mailto:${f.organizer.email}`)
    for (const a of f.attendees) {
      if (a.email.toLowerCase() === f.organizer.email.toLowerCase()) continue
      const cn = a.name ? `;CN=${escapeParam(a.name)}` : ''
      const kind = a.room ? ';CUTYPE=ROOM' : ';CUTYPE=INDIVIDUAL'
      out.push(`ATTENDEE${cn}${kind};ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:${a.email}`)
    }
  }
  return out
}

export function newUID(): string {
  const bytes = new Uint8Array(16)
  crypto.getRandomValues(bytes)
  return `${Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')}@ownmail`
}

// A new event, whole.
export function newEvent(f: EventFields, uid: string, now = new Date()): string {
  return join([
    'BEGIN:VCALENDAR',
    'VERSION:2.0',
    'PRODID:-//OwnMail//Calendar in the browser//EN',
    'BEGIN:VEVENT',
    `UID:${uid}`,
    `DTSTAMP:${utcStamp(now)}`,
    `CREATED:${utcStamp(now)}`,
    ...fieldLines(f, null),
    'END:VEVENT',
    'END:VCALENDAR',
  ])
}

// The VEVENT blocks of a calendar entry, by their place in its lines.
function events(lines: string[]): { start: number; end: number; recurrenceID: string | null }[] {
  const out: { start: number; end: number; recurrenceID: string | null }[] = []
  let depth = 0
  let cur: { start: number; recurrenceID: string | null } | null = null
  lines.forEach((l, i) => {
    const u = l.toUpperCase()
    if (u.startsWith('BEGIN:')) {
      if (depth === 1 && u === 'BEGIN:VEVENT') cur = { start: i, recurrenceID: null }
      depth++
    } else if (u.startsWith('END:')) {
      depth--
      if (depth === 1 && u === 'END:VEVENT' && cur) {
        out.push({ ...cur, end: i })
        cur = null
      }
    } else if (cur && depth === 2 && nameOf(l) === 'RECURRENCE-ID') {
      cur.recurrenceID = l.slice(l.indexOf(':') + 1)
    }
  })
  return out
}

// The lines of a field that this page writes in an event; all others stay.
const OWN_FIELDS = new Set(['DTSTART', 'DTEND', 'DURATION', 'RRULE', 'SUMMARY', 'LOCATION', 'DESCRIPTION', 'ORGANIZER', 'ATTENDEE'])

function ruleOf(lines: string[], ev: { start: number; end: number }): string | null {
  for (let i = ev.start; i < ev.end; i++) {
    if (nameOf(lines[i]) === 'RRULE') return lines[i].slice(lines[i].indexOf(':') + 1)
  }
  return null
}

// Changes an existing event: the series (the master). Times, title, place, text, repetition and people are
// replaced; people already invited keep their line (and so their answer); SEQUENCE counts up so that invited people
// take the change; everything else stays. A series that no longer repeats loses its changed occurrences.
export function changeEvent(ics: string, f: EventFields, now = new Date()): string {
  const lines = unfold(ics)
  const evs = events(lines)
  const master = evs.find((e) => e.recurrenceID === null) ?? evs[0]
  if (!master) throw new Error('no event')
  const body = lines.slice(master.start + 1, master.end)
  const rule = ruleOf(lines, master)
  let sequence = 0
  const kept: string[] = []
  const invited = new Map<string, string>()
  let organizer: string | null = null
  for (const l of body) {
    const name = nameOf(l)
    if (name === 'SEQUENCE') {
      sequence = Number(l.slice(l.indexOf(':') + 1)) || 0
      continue
    }
    if (name === 'DTSTAMP' || name === 'LAST-MODIFIED') continue
    if (name === 'ATTENDEE') {
      invited.set(l.slice(attendeeValueAt(l) + 1).replace(/^mailto:/i, '').toLowerCase(), l)
      continue
    }
    if (name === 'ORGANIZER') {
      organizer = l
      continue
    }
    if (!OWN_FIELDS.has(name)) kept.push(l)
  }
  const fields = fieldLines(f, rule).map((l) => {
    const name = nameOf(l)
    if (name === 'ORGANIZER' && organizer) return organizer
    if (name !== 'ATTENDEE') return l
    const email = l.slice(attendeeValueAt(l) + 1).replace(/^mailto:/i, '').toLowerCase()
    return invited.get(email) ?? l
  })
  const next = [...kept, `DTSTAMP:${utcStamp(now)}`, `LAST-MODIFIED:${utcStamp(now)}`, `SEQUENCE:${sequence + 1}`, ...fields]
  const out = [...lines.slice(0, master.start + 1), ...next, ...lines.slice(master.end)]
  return join(f.repeat === 'none' ? dropOverrides(out) : out)
}

function dropOverrides(lines: string[]): string[] {
  const evs = events(lines).filter((e) => e.recurrenceID !== null)
  const drop = new Set<number>()
  for (const e of evs) for (let i = e.start; i <= e.end; i++) drop.add(i)
  return lines.filter((_, i) => !drop.has(i))
}

// Leaves out one occurrence of a series (EXDATE on the master; a changed occurrence of it goes too).
export function skipOccurrence(ics: string, recurrenceID: string, now = new Date()): string {
  let lines = unfold(ics)
  const override = events(lines).find((e) => e.recurrenceID !== null && sameInstant(e.recurrenceID, recurrenceID))
  if (override) lines = lines.filter((_, i) => i < override.start || i > override.end)
  const master = events(lines).find((e) => e.recurrenceID === null)
  if (!master) throw new Error('no series')
  const exdate = /^\d{8}$/.test(recurrenceID) ? `EXDATE;VALUE=DATE:${recurrenceID}` : `EXDATE:${recurrenceID}`
  const at = master.end
  const out = [...lines.slice(0, at), exdate, ...lines.slice(at)]
  return join(bump(out, master.start, now))
}

function sameInstant(a: string, b: string): boolean {
  return a.replace(/[^0-9TZ]/g, '').slice(0, 15) === b.replace(/[^0-9TZ]/g, '').slice(0, 15) || a === b
}

// Counts SEQUENCE up and stamps the master event.
function bump(lines: string[], start: number, now: Date): string[] {
  const end = lines.findIndex((l, i) => i > start && l.toUpperCase() === 'END:VEVENT')
  let sequence = 0
  const out: string[] = []
  lines.forEach((l, i) => {
    if (i > start && i < end) {
      const name = nameOf(l)
      if (name === 'SEQUENCE') {
        sequence = Number(l.slice(l.indexOf(':') + 1)) || 0
        return
      }
      if (name === 'DTSTAMP') return
    }
    out.push(l)
    if (i === start) out.push('__STAMP__')
  })
  return out.flatMap((l) => (l === '__STAMP__' ? [`DTSTAMP:${utcStamp(now)}`, `SEQUENCE:${sequence + 1}`] : [l]))
}

// Answers an invitation: the PARTSTAT of the person's own ATTENDEE lines in every event of the entry (the series
// and its changed occurrences). The server sends the answer to the organiser.
export function answer(ics: string, own: string[], partstat: 'ACCEPTED' | 'TENTATIVE' | 'DECLINED', now = new Date()): string {
  const mine = new Set(own.map((a) => a.toLowerCase()))
  const lines = unfold(ics).map((l) => {
    const u = nameOf(l)
    if (u === 'DTSTAMP') return `DTSTAMP:${utcStamp(now)}`
    if (u !== 'ATTENDEE') return l
    const colon = attendeeValueAt(l)
    const value = l.slice(colon + 1).replace(/^mailto:/i, '').toLowerCase()
    if (!mine.has(value)) return l
    let params = l.slice('ATTENDEE'.length, colon)
    params = params.replace(/;PARTSTAT=[^;:]*/i, '').replace(/;RSVP=[^;:]*/i, '')
    return `ATTENDEE${params};PARTSTAT=${partstat}${l.slice(colon)}`
  })
  return join(lines)
}

// Where the value of an ATTENDEE line starts: the first ":" outside quotes.
function attendeeValueAt(line: string): number {
  let quoted = false
  for (let i = 0; i < line.length; i++) {
    const c = line[i]
    if (c === '"') quoted = !quoted
    else if (c === ':' && !quoted) return i
  }
  return line.length
}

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
      cur.recurrenceID = instantOf(l)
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

// The times an occurrence had when the form was opened, as the form writes them (dates, or local times).
export type Occurrence = { start: string; end: string }

// Rewrites the lines of one event (the series or a changed occurrence): times, title, place, text, repetition and
// people are replaced; people already invited keep their line (and so their answer); SEQUENCE counts up so that
// invited people take the change; everything else stays (alarms, fields of other programs, RECURRENCE-ID).
function rewriteEvent(body: string[], f: EventFields, rule: string | null, now: Date, times?: (old: string | null) => string[] | null): string[] {
  let sequence = 0
  const kept: string[] = []
  const invited = new Map<string, string>()
  let organizer: string | null = null
  let oldStart: string | null = null
  let depth = 0
  for (const l of body) {
    const u = l.toUpperCase()
    // Lines of nested parts (alarms) stay as they are.
    if (u.startsWith('BEGIN:')) depth++
    if (depth > 0) {
      kept.push(l)
      if (u.startsWith('END:')) depth--
      continue
    }
    const name = nameOf(l)
    if (name === 'SEQUENCE') {
      sequence = Number(l.slice(l.indexOf(':') + 1)) || 0
      continue
    }
    if (name === 'DTSTAMP' || name === 'LAST-MODIFIED') continue
    if (name === 'DTSTART') oldStart = l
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
  const shifted = times?.(oldStart) ?? null
  const fields = fieldLines(f, rule).flatMap((l) => {
    const name = nameOf(l)
    if (shifted && name === 'DTSTART') return shifted
    if (shifted && name === 'DTEND') return []
    if (name === 'ORGANIZER' && organizer) return [organizer]
    if (name !== 'ATTENDEE') return [l]
    const email = l.slice(attendeeValueAt(l) + 1).replace(/^mailto:/i, '').toLowerCase()
    return [invited.get(email) ?? l]
  })
  // Alarms and other nested parts go last, after the event's own lines.
  const own = kept.filter((_, i) => !inNested(kept, i))
  const nested = kept.filter((_, i) => inNested(kept, i))
  return [...own, `DTSTAMP:${utcStamp(now)}`, `LAST-MODIFIED:${utcStamp(now)}`, `SEQUENCE:${sequence + 1}`, ...fields, ...nested]
}

function inNested(lines: string[], at: number): boolean {
  let depth = 0
  for (let i = 0; i <= at; i++) {
    const u = lines[i].toUpperCase()
    if (u.startsWith('BEGIN:')) depth++
    if (i === at) return depth > 0
    if (u.startsWith('END:')) depth--
  }
  return false
}

// A time as written in a DTSTART line, read as a wall clock (its zone kept aside): milliseconds, and how to write
// a wall clock back in the same form.
function stampOf(line: string): { at: number; date: boolean; write: (at: number) => string } | null {
  const colon = line.lastIndexOf(':')
  const params = line.slice('DTSTART'.length, colon)
  const m = /^(\d{4})(\d{2})(\d{2})(?:T(\d{2})(\d{2})(\d{2})(Z?))?$/.exec(line.slice(colon + 1).trim())
  if (!m) return null
  const date = m[4] === undefined
  const at = Date.UTC(+m[1], +m[2] - 1, +m[3], +(m[4] ?? 0), +(m[5] ?? 0), +(m[6] ?? 0))
  const z = m[7] ?? ''
  const write = (t: number) => {
    const d = new Date(t)
    const day = `${d.getUTCFullYear()}${pad(d.getUTCMonth() + 1)}${pad(d.getUTCDate())}`
    return date ? day : `${day}T${pad(d.getUTCHours())}${pad(d.getUTCMinutes())}${pad(d.getUTCSeconds())}${z}`
  }
  return { at, date, write: (t) => `DTSTART${params}:${write(t)}` }
}

// A form time (YYYY-MM-DD or YYYY-MM-DDTHH:MM) as a wall clock in milliseconds.
function wallClock(v: string): number {
  const [d, time = '00:00'] = v.split('T')
  const [y, mo, da] = d.split('-').map(Number)
  const [h, mi] = time.split(':').map(Number)
  return Date.UTC(y, mo - 1, da, h, mi)
}

// Changes an existing event: the series (the master), or the event itself when it doesn't repeat. Changed from one
// occurrence of a series, the move of its start is applied to the series' own start (the series doesn't begin at
// the occurrence that was open). A series that no longer repeats loses its changed occurrences.
export function changeEvent(ics: string, f: EventFields, now = new Date(), from?: Occurrence): string {
  const lines = unfold(ics)
  const evs = events(lines)
  const master = evs.find((e) => e.recurrenceID === null) ?? evs[0]
  if (!master) throw new Error('no event')
  const rule = ruleOf(lines, master)
  const times =
    from && rule && f.repeat !== 'none'
      ? (old: string | null) => {
          const s = old ? stampOf(old) : null
          if (!s || s.date !== f.allDay) return null
          const moved = s.at + (wallClock(f.start) - wallClock(from.start))
          if (f.allDay) {
            const days = Math.round((wallClock(f.end) - wallClock(f.start)) / 86400000) + 1
            return [s.write(moved), `DTEND;VALUE=DATE:${new Date(moved + days * 86400000).toISOString().slice(0, 10).replace(/-/g, '')}`]
          }
          return [s.write(moved), `DTEND${s.write(moved + Math.max(60000, wallClock(f.end) - wallClock(f.start))).slice('DTSTART'.length)}`]
        }
      : undefined
  const next = rewriteEvent(lines.slice(master.start + 1, master.end), f, rule, now, times)
  let out = [...lines.slice(0, master.start + 1), ...next, ...lines.slice(master.end)]
  // The occurrences left out (EXDATE) and the changed ones (RECURRENCE-ID) name occurrences by their start: when
  // the series moves, they move with it, or they would name occurrences that no longer exist.
  const moved = times ? wallClock(f.start) - wallClock(from!.start) : 0
  if (moved !== 0) {
    let depth = 0
    out = out.map((l) => {
      const u = l.toUpperCase()
      if (u.startsWith('BEGIN:')) depth++
      else if (u.startsWith('END:')) depth--
      const name = nameOf(l)
      return depth === 2 && (name === 'EXDATE' || name === 'RECURRENCE-ID') ? shiftTimes(l, moved) : l
    })
  }
  return join(f.repeat === 'none' ? dropOverrides(out) : out)
}

// Moves the times of a line (one or more, comma-separated, in the form they are written) by a wall-clock span;
// whole days for dates.
function shiftTimes(line: string, by: number): string {
  const colon = attendeeValueAt(line)
  const values = line.slice(colon + 1).split(',').map((v) => {
    const s = stampOf(`DTSTART:${v.trim()}`)
    if (!s) return v
    const span = s.date ? Math.round(by / 86400000) * 86400000 : by
    return s.write(s.at + span).slice('DTSTART:'.length)
  })
  return `${line.slice(0, colon)}:${values.join(',')}`
}

// Changes one occurrence of a series: its changed occurrence (RECURRENCE-ID) when there is one, else a new one made
// from the series (without its repetition), added to the entry. The series stays as it is.
export function changeOccurrence(ics: string, recurrenceID: string, f: EventFields, now = new Date()): string {
  const lines = unfold(ics)
  const evs = events(lines)
  const one = { ...f, repeat: 'none' as const }
  const override = evs.find((e) => e.recurrenceID !== null && sameInstant(e.recurrenceID, recurrenceID))
  if (override) {
    const next = rewriteEvent(lines.slice(override.start + 1, override.end), one, null, now)
    return join([...lines.slice(0, override.start + 1), ...next, ...lines.slice(override.end)])
  }
  const master = evs.find((e) => e.recurrenceID === null)
  if (!master) throw new Error('no series')
  const body = lines.slice(master.start + 1, master.end).filter((l) => !['RDATE', 'EXDATE', 'EXRULE', 'CREATED'].includes(nameOf(l)))
  const rid = /^\d{8}$/.test(recurrenceID) ? `RECURRENCE-ID;VALUE=DATE:${recurrenceID}` : `RECURRENCE-ID:${recurrenceID}`
  const block = ['BEGIN:VEVENT', rid, ...rewriteEvent(body, one, null, now), 'END:VEVENT']
  return join([...lines.slice(0, master.end + 1), ...block, ...lines.slice(master.end + 1)])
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

// The occurrence a RECURRENCE-ID line names, as the server names occurrences: a UTC date-time
// (YYYYMMDDTHHMMSSZ), or a date for all-day series. A time with a TZID is converted from that zone; a zone the
// browser doesn't know, or a floating time, is read as UTC.
function instantOf(line: string): string {
  const colon = attendeeValueAt(line)
  const value = line.slice(colon + 1).trim()
  const m = /^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})(Z?)$/.exec(value)
  if (!m) return value
  if (m[7]) return value
  const wall = Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +m[6])
  const zone = /;TZID=("?)([^;:"]+)\1/i.exec(line.slice(0, colon))?.[2]
  return utcStamp(new Date(zone ? zonedToUTC(wall, zone) : wall))
}

// A wall-clock time in a zone (milliseconds as if UTC) as the real instant.
function zonedToUTC(wall: number, zone: string): number {
  let parts: Intl.DateTimeFormat
  try {
    parts = new Intl.DateTimeFormat('en-US', { timeZone: zone, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric' })
  } catch {
    return wall
  }
  const offset = (at: number) => {
    const p = Object.fromEntries(parts.formatToParts(new Date(at)).map((x) => [x.type, x.value]))
    return Date.UTC(+p.year, +p.month - 1, +p.day, +p.hour, +p.minute, +p.second) - at
  }
  const first = wall - offset(wall)
  return wall - offset(first)
}

function sameInstant(a: string, b: string): boolean {
  return a === b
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

// An invitation as it came by mail, as a calendar entry: the same without its METHOD (an entry has none).
export function withoutMethod(ics: string): string {
  return join(unfold(ics).filter((l, i, all) => !(nameOf(l) === 'METHOD' && all.slice(0, i).filter((x) => /^BEGIN:/i.test(x)).length === 1)))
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

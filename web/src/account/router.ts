import { useMemo, useSyncExternalStore } from 'react'

// The mailbox area's own pages live in the path (the server answers every page path with this app):
// "/" is the account page, its groups are anchors on it ("/#account-rules"), and a filter rule has a page of
// its own at "/rules/new" or "/rules/<position>", with "?mailbox=" for a mailbox the person manages. Two-factor
// sign-in is set up at "/two-factor".

export type AccountRoute =
  | { view: 'account' }
  // index is the rule's place in the list (0-based), null for a new rule.
  | { view: 'rule'; index: number | null; mailbox?: string }
  | { view: 'two-factor' }
  // The mail program: "/mail", "/mail/<account>/<folder>" and "/mail/<account>/<folder>/<message>", with
  // "?q=" for a search.
  | { view: 'mail'; account?: string; mailbox?: string; email?: string; search: string }
  // Writing a message: "/mail/compose?account=…" and one of reply=<id> (with all=1 for everyone),
  // forward=<id> or draft=<id>.
  | { view: 'compose'; account?: string; mailbox?: string; reply?: string; all: boolean; forward?: string; draft?: string; to?: string }
  // Contacts: "/contacts" with "?q=" for a search, "/contacts/<book>/<contact>" for one, "/contacts/<book>/<contact>/edit"
  // to change it and "/contacts/<book>/new" for a new one.
  | { view: 'contacts'; book?: string; contact?: string; edit: boolean; search: string }
  // Tasks: "/tasks" with "?list=<id>" and "&task=<href>" for an open one; notes: "/notes" and "/notes/<id>"
  // ("new" for a new one).
  | { view: 'tasks'; list?: string; task?: string }
  | { view: 'notes'; note?: string; search: string }
  // The calendar: "/calendar?mode=month|week|day&date=YYYY-MM-DD", with "&event=<href>&rid=<occurrence>" for an open
  // event; "/calendar/new" (with "&time=HH:MM") and "/calendar/edit" to write one.
  | {
      view: 'calendar'
      mode: 'month' | 'week' | 'day'
      date?: string
      event?: string
      rid?: string
      editing: 'new' | 'edit' | null
      time?: string
    }

export const RULES_GROUP = 'account-rules'
export const SIGN_IN_GROUP = 'account-sign-in'
export const TWO_FACTOR_PATH = '/two-factor'
// The list of filter rules inside that group.
export const FILTERS_SECTION = 'account-filters'

export function parseAccountRoute(pathname: string, search: string): AccountRoute {
  const parts = pathname.split('/').filter(Boolean)
  if (parts.length === 1 && parts[0] === 'two-factor') return { view: 'two-factor' }
  if (parts[0] === 'tasks' && parts.length === 1) {
    const q = new URLSearchParams(search)
    const task = q.get('task') ?? ''
    return { view: 'tasks', list: q.get('list') || undefined, task: task.startsWith('/dav/') ? task : undefined }
  }
  if (parts[0] === 'notes' && parts.length <= 2) {
    let note: string | undefined
    try {
      note = parts[1] ? decodeURIComponent(parts[1]) : undefined
    } catch {
      note = undefined
    }
    return { view: 'notes', note, search: new URLSearchParams(search).get('q') ?? '' }
  }
  if (parts[0] === 'calendar' && parts.length <= 2) {
    const q = new URLSearchParams(search)
    const m = q.get('mode')
    const date = q.get('date') ?? ''
    const time = q.get('time') ?? ''
    const event = q.get('event') ?? ''
    return {
      view: 'calendar',
      mode: m === 'month' || m === 'day' ? m : 'week',
      date: /^\d{4}-\d{2}-\d{2}$/.test(date) ? date : undefined,
      event: event.startsWith('/dav/') ? event : undefined,
      rid: q.get('rid') || undefined,
      editing: parts[1] === 'new' ? 'new' : parts[1] === 'edit' ? 'edit' : null,
      time: /^\d{2}:\d{2}$/.test(time) ? time : undefined,
    }
  }
  if (parts[0] === 'contacts' && parts.length <= 4) {
    const decode = (part: string | undefined) => {
      if (part === undefined) return undefined
      try {
        return decodeURIComponent(part)
      } catch {
        return undefined
      }
    }
    const edit = parts.length === 4 && parts[3] === 'edit'
    if (parts.length === 4 && !edit) return { view: 'contacts', edit: false, search: '' }
    return {
      view: 'contacts',
      book: decode(parts[1]),
      contact: decode(parts[2]),
      edit: edit || parts[2] === 'new',
      search: new URLSearchParams(search).get('q') ?? '',
    }
  }
  if (parts[0] === 'mail') {
    const query = new URLSearchParams(search)
    const value = (key: string) => query.get(key)?.trim() || undefined
    if (parts.length === 2 && parts[1] === 'compose') {
      return {
        view: 'compose',
        account: value('account'),
        mailbox: value('in'),
        reply: value('reply'),
        all: query.get('all') === '1',
        forward: value('forward'),
        draft: value('draft'),
        to: value('to'),
      }
    }
    if (parts.length <= 4) {
      const decode = (part: string) => {
        try {
          return decodeURIComponent(part)
        } catch {
          return undefined
        }
      }
      const [, account, mailbox, email] = parts.map(decode)
      return { view: 'mail', account, mailbox, email, search: query.get('q') ?? '' }
    }
  }
  if (parts.length === 2 && parts[0] === 'rules') {
    const mailbox = new URLSearchParams(search).get('mailbox')?.trim() || undefined
    if (parts[1] === 'new') return { view: 'rule', index: null, mailbox }
    if (/^[1-9][0-9]{0,2}$/.test(parts[1])) return { view: 'rule', index: Number(parts[1]) - 1, mailbox }
  }
  return { view: 'account' }
}

// The address of a rule's page: its place in the list counted from 1, or "new".
export function ruleHref(index: number | null, mailbox?: string): string {
  const path = `/rules/${index === null ? 'new' : index + 1}`
  return mailbox ? `${path}?${new URLSearchParams({ mailbox })}` : path
}

export const rulesGroupHref = `/#${RULES_GROUP}`

// What a page opened from the account page carries in its history entry.
type PageState = { fromAccount: true; replace?: boolean }
// What the account page's own entry keeps while a page is open: the mailbox whose rules were shown.
type AccountState = { mailbox?: string }

// The current history entry's state; nothing when rendered outside a browser (tests).
function historyState(): unknown {
  return typeof window === 'undefined' ? null : window.history.state
}

function pageState(): PageState | null {
  const state = historyState()
  return state && typeof state === 'object' && (state as PageState).fromAccount === true ? (state as PageState) : null
}

// Whether the account page allowed replacing the filters from a mail program before it opened this page.
export function replaceAllowed(): boolean {
  return pageState()?.replace === true
}

const changed = 'ownmail:route'

function announce() {
  window.dispatchEvent(new Event(changed))
}

function subscribe(onChange: () => void) {
  window.addEventListener('popstate', onChange)
  window.addEventListener(changed, onChange)
  return () => {
    window.removeEventListener('popstate', onChange)
    window.removeEventListener(changed, onChange)
  }
}

const snapshot = () => window.location.pathname + window.location.search
// Rendering on the server (tests) shows the account page.
const serverSnapshot = () => '/'

export function useAccountRoute(): AccountRoute {
  const where = useSyncExternalStore(subscribe, snapshot, serverSnapshot)
  return useMemo(() => {
    const at = where.indexOf('?')
    return at === -1 ? parseAccountRoute(where, '') : parseAccountRoute(where.slice(0, at), where.slice(at))
  }, [where])
}

// The mailbox whose rules the account page showed before a page was opened from it ('' for the person's own).
export function chosenMailbox(): string {
  const state = historyState()
  const mailbox = state && typeof state === 'object' ? (state as AccountState).mailbox : undefined
  return typeof mailbox === 'string' ? mailbox : ''
}

// Opens a page from a group of the account page. The account page's entry first gets the group's anchor, so
// going back (the browser's or Cancel) returns to that group.
export function openPage(
  href: string,
  group: string,
  extra: { replace?: boolean; mailbox?: string; focus?: string } = {},
) {
  window.history.replaceState({ mailbox: extra.mailbox } satisfies AccountState, '', `/#${group}`)
  window.history.pushState({ fromAccount: true, replace: extra.replace } satisfies PageState, '', href)
  rememberGroup(extra.focus)
  announce()
}

// Leaves a page: back to where it was opened from, or, for a page opened by its address, to the group.
export function leavePage(group: string, mailbox?: string) {
  // Opened from the account page, openPage already said where the focus goes back to.
  if (!pending) rememberGroup()
  if (pageState()) {
    window.history.back()
    return
  }
  window.history.replaceState({ mailbox } satisfies AccountState, '', `/#${group}`)
  announce()
}

// After leaving a page, the account page brings back the place it was opened from: the list of rules in view
// and the focus on what opened the page (a selector), or on the list's heading. The rules load after the page,
// so this is done by whichever comes last: the account page or the loaded list.
let pending: { focus?: string } | null = null
// Set while the list did it in the same commit as the account page, whose effect runs after the list's.
let justRevealed = false

function rememberGroup(focus?: string) {
  pending = { focus }
}

export function revealRules(fromList = false) {
  const list = document.getElementById(FILTERS_SECTION)
  if (!pending || !list) return
  const { focus } = pending
  pending = null
  showGroup(FILTERS_SECTION)
  const heading = list.querySelector<HTMLElement>('h2, h3')
  const target = (focus ? list.querySelector<HTMLElement>(focus) : null) ?? heading
  if (target === heading && heading) heading.tabIndex = -1
  target?.focus({ preventScroll: true })
  if (fromList) {
    justRevealed = true
    queueMicrotask(() => {
      justRevealed = false
    })
  }
}

// The account page shows the group named in its address; back from a rule's page, the list of rules (now if it
// is already there, else revealRules does it once it has loaded).
export function revealGroup(group: string | null) {
  if (justRevealed || !group) return
  showGroup(group)
  if (group === RULES_GROUP) revealRules()
}

// The group named by the address's anchor ("#account-rules"), if any.
export function groupInAddress(): string | null {
  const id = window.location.hash.replace(/^#/, '')
  return /^account-[a-z-]+$/.test(id) ? id : null
}

// Brings a group into view and keeps it there for a moment while parts above it finish loading (calendars,
// the rules), unless the person scrolls or acts first.
let unpin: (() => void) | null = null

export function showGroup(id: string) {
  unpin?.()
  const target = () => document.getElementById(id)
  target()?.scrollIntoView({ block: 'start' })
  if (typeof ResizeObserver === 'undefined') return
  const observer = new ResizeObserver(() => target()?.scrollIntoView({ block: 'start' }))
  observer.observe(document.body)
  const events = ['wheel', 'touchstart', 'keydown', 'pointerdown'] as const
  const timer = window.setTimeout(() => unpin?.(), 2000)
  const stop = () => {
    observer.disconnect()
    window.clearTimeout(timer)
    for (const name of events) window.removeEventListener(name, stop, true)
    if (unpin === stop) unpin = null
  }
  for (const name of events) window.addEventListener(name, stop, { capture: true, passive: true })
  unpin = stop
}

// Goes to a page of the mailbox area by its address (the mail program's pages).
export function navigate(href: string, replace = false) {
  if (replace) window.history.replaceState(null, '', href)
  else window.history.pushState(null, '', href)
  announce()
}

// The address of a place in the mail program.
export function mailHref(account?: string, mailbox?: string, email?: string, search = ''): string {
  const parts = ['mail', account, mailbox, email].filter((p): p is string => !!p).map(encodeURIComponent)
  const q = search.trim() ? `?${new URLSearchParams({ q: search.trim() })}` : ''
  return `/${parts.join('/')}${q}`
}

// Writing a message keeps the folder it was started from ("in") beside it.
export function composeHref(
  account: string | undefined,
  extra: { mailbox?: string; reply?: string; all?: boolean; forward?: string; draft?: string; to?: string } = {},
): string {
  const q = new URLSearchParams(account ? { account } : {})
  if (extra.mailbox) q.set('in', extra.mailbox)
  if (extra.reply) q.set('reply', extra.reply)
  if (extra.all) q.set('all', '1')
  if (extra.forward) q.set('forward', extra.forward)
  if (extra.draft) q.set('draft', extra.draft)
  if (extra.to) q.set('to', extra.to)
  return `/mail/compose?${q}`
}

// The address of a place among the contacts.
export function contactsHref(book?: string, contact?: string, edit = false, search = ''): string {
  const parts = ['contacts', book, contact, edit && contact !== 'new' ? 'edit' : undefined]
    .filter((p): p is string => !!p)
    .map(encodeURIComponent)
  const q = search.trim() ? `?${new URLSearchParams({ q: search.trim() })}` : ''
  return `/${parts.join('/')}${q}`
}

// The address of a place in the calendar.
export function calendarHref(
  place: { mode?: 'month' | 'week' | 'day'; date?: string; event?: string; rid?: string; time?: string },
  editing: 'new' | 'edit' | null = null,
): string {
  const q = new URLSearchParams()
  if (place.mode) q.set('mode', place.mode)
  if (place.date) q.set('date', place.date)
  if (place.event) q.set('event', place.event)
  if (place.rid) q.set('rid', place.rid)
  if (place.time) q.set('time', place.time)
  const path = editing ? `/calendar/${editing}` : '/calendar'
  const qs = q.toString()
  return qs ? `${path}?${qs}` : path
}

export function tasksHref(list?: string, task?: string): string {
  const q = new URLSearchParams()
  if (list) q.set('list', list)
  if (task) q.set('task', task)
  const qs = q.toString()
  return qs ? `/tasks?${qs}` : '/tasks'
}

export function notesHref(note?: string, search = ''): string {
  const q = search.trim() ? `?${new URLSearchParams({ q: search.trim() })}` : ''
  return `/notes${note ? `/${encodeURIComponent(note)}` : ''}${q}`
}

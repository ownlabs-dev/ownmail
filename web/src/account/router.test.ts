import { describe, expect, it } from 'vitest'
import { calendarHref, composeHref, contactsHref, mailHref, parseAccountRoute, ruleHref } from './router.ts'

describe('the addresses of the mailbox area', () => {
  it('opens the account page for its own address, its groups and anything unknown', () => {
    expect(parseAccountRoute('/', '')).toEqual({ view: 'account' })
    expect(parseAccountRoute('/rules', '')).toEqual({ view: 'account' })
    expect(parseAccountRoute('/rules/0', '')).toEqual({ view: 'account' })
    expect(parseAccountRoute('/rules/abc', '')).toEqual({ view: 'account' })
    expect(parseAccountRoute('/rules/1/more', '')).toEqual({ view: 'account' })
    expect(parseAccountRoute('/somewhere', '')).toEqual({ view: 'account' })
  })

  it('opens the page of a new rule or of a rule by its place, for another mailbox too', () => {
    expect(parseAccountRoute('/rules/new', '')).toEqual({ view: 'rule', index: null, mailbox: undefined })
    expect(parseAccountRoute('/rules/3', '')).toEqual({ view: 'rule', index: 2, mailbox: undefined })
    expect(parseAccountRoute('/rules/1', '?mailbox=team%40example.com')).toEqual({
      view: 'rule',
      index: 0,
      mailbox: 'team@example.com',
    })
  })

  it('writes the addresses it reads', () => {
    expect(ruleHref(null)).toBe('/rules/new')
    expect(ruleHref(4)).toBe('/rules/5')
    expect(ruleHref(0, 'team@example.com')).toBe('/rules/1?mailbox=team%40example.com')
    const [path, search] = ruleHref(0, 'team@example.com').split('?')
    expect(parseAccountRoute(path, `?${search}`)).toEqual({ view: 'rule', index: 0, mailbox: 'team@example.com' })
  })
})

describe('mail routes', () => {
  it('reads the places of the mail program', () => {
    expect(parseAccountRoute('/mail', '')).toEqual({ view: 'mail', account: undefined, mailbox: undefined, email: undefined, search: '' })
    expect(parseAccountRoute('/mail/acc/fbox/eone', '?q=hello')).toEqual({ view: 'mail', account: 'acc', mailbox: 'fbox', email: 'eone', search: 'hello' })
    expect(parseAccountRoute('/mail/compose', '?account=acc&reply=e1&all=1')).toEqual({
      view: 'compose', account: 'acc', mailbox: undefined, reply: 'e1', all: true, forward: undefined, draft: undefined, to: undefined,
    })
    expect(parseAccountRoute('/mail/%E0%A4%A', '').view).toBe('mail')
    expect(mailHref('acc', 'fbox', undefined, ' hi ')).toBe('/mail/acc/fbox?q=hi')
    expect(composeHref('acc', { forward: 'e1' })).toBe('/mail/compose?account=acc&forward=e1')
  })
})

describe('contact routes', () => {
  it('reads the places of the contacts', () => {
    expect(parseAccountRoute('/contacts', '?q=ann')).toEqual({ view: 'contacts', book: undefined, contact: undefined, edit: false, search: 'ann' })
    expect(parseAccountRoute('/contacts/own-contacts/a.vcf', '')).toMatchObject({ book: 'own-contacts', contact: 'a.vcf', edit: false })
    expect(parseAccountRoute('/contacts/own-contacts/a.vcf/edit', '')).toMatchObject({ contact: 'a.vcf', edit: true })
    expect(parseAccountRoute('/contacts/own-contacts/new', '')).toMatchObject({ contact: 'new', edit: true })
    expect(contactsHref('own-contacts', 'a.vcf', true)).toBe('/contacts/own-contacts/a.vcf/edit')
    expect(contactsHref('own-contacts', 'new', true)).toBe('/contacts/own-contacts/new')
  })
})

describe('calendar routes', () => {
  it('reads the places of the calendar', () => {
    expect(parseAccountRoute('/calendar', '')).toMatchObject({ view: 'calendar', mode: 'week', editing: null })
    expect(parseAccountRoute('/calendar', '?mode=month&date=2026-03-02&event=/dav/calendars/a/b/c.ics&rid=x')).toMatchObject({
      mode: 'month', date: '2026-03-02', event: '/dav/calendars/a/b/c.ics', rid: 'x',
    })
    // Only events of the calendar tree.
    expect(parseAccountRoute('/calendar', '?event=https://evil.test/x').view === 'calendar' && parseAccountRoute('/calendar', '?event=https://evil.test/x')).toMatchObject({ event: undefined })
    expect(parseAccountRoute('/calendar/new', '?date=2026-03-02&time=09:30')).toMatchObject({ editing: 'new', time: '09:30' })
    expect(calendarHref({ mode: 'day', date: '2026-03-02' }, 'new')).toBe('/calendar/new?mode=day&date=2026-03-02')
  })
})

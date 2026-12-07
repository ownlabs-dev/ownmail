import { describe, expect, it } from 'vitest'
import { parseRoute } from '../../shared/routing/index.ts'
import { familyRows, familyStatus, familySummary, overviewSummary, STATUS_TEXT } from './sidebar.ts'

const family = { domain: 'example.com', active: true, mailboxes: 2, aliases: 2 }

const mailboxes = [
  { id: 'm2', domain: 'example.com', local_part: 'sales', display_name: '', kind: 'shared' as const, quota_bytes: 0, usage: null },
  {
    id: 'm1',
    domain: 'example.com',
    local_part: 'anna',
    display_name: 'Anna Berg',
    kind: 'personal' as const,
    quota_bytes: 0,
    usage: { used_bytes: 0, messages: 0, blocked: true, blocked_reason: 'limit', blocked_at: null },
  },
]

const aliases = [
  { id: 'a2', address: '*@example.com', domain: 'example.com', local_part: '*', catch_all: true, targets: ['anna@example.com'] },
  { id: 'a1', address: 'info@example.com', domain: 'example.com', local_part: 'info', catch_all: false, targets: ['anna@example.com', 'x@other.org'] },
]

describe('a domain as a family', () => {
  it('works once its mail records point here', () => {
    expect(familyStatus({ active: true })).toBe('ok')
    expect(familyStatus({ active: false })).toBe('attention')
    expect(STATUS_TEXT.attention).toBe('waits for its mail records')
  })

  it('sums up its addresses and those of the server', () => {
    expect(familySummary({ mailboxes: 1, aliases: 0 })).toBe('1 mailbox · 0 forwarding addresses')
    expect(overviewSummary([family, { mailboxes: 1, aliases: 1 }])).toBe('2 domains · 3 mailboxes · 3 forwarding addresses')
    expect(overviewSummary([])).toBe('0 domains · 0 mailboxes · 0 forwarding addresses')
  })
})

describe('the rows of a domain', () => {
  it('lists its pages, then its mailboxes and forwarding by address', () => {
    const rows = familyRows(family, mailboxes, aliases)
    expect(rows.map((row) => [row.section ?? '', row.label, row.href])).toEqual([
      ['', 'Addresses', '#/domains/example.com'],
      ['', 'DNS records', '#/domains/example.com/dns'],
      ['', 'Filtered mail', '#/domains/example.com/filtered'],
      ['', 'Settings', '#/domains/example.com/settings'],
      ['Mailboxes', 'anna@', '#/domains/example.com/mailboxes/anna'],
      ['Mailboxes', 'sales@', '#/domains/example.com/mailboxes/sales'],
      ['Forwarding', 'info@', '#/domains/example.com/forwarding/info@example.com'],
      ['Forwarding', 'All other addresses', '#/domains/example.com/forwarding/*@example.com'],
    ])
  })

  it('shows names, kinds, targets and what needs attention', () => {
    const rows = familyRows({ ...family, active: false }, mailboxes, aliases)
    const byKey = Object.fromEntries(rows.map((row) => [row.key, row]))
    expect(byKey.addresses.detail).toBe('4')
    expect(byKey.dns.status).toBe('attention')
    expect(byKey['mailbox:m1'].hint).toBe('Anna Berg')
    expect(byKey['mailbox:m1'].status).toBe('attention')
    expect(byKey['mailbox:m2'].hint).toBe('Shared')
    expect(byKey['mailbox:m2'].status).toBeUndefined()
    expect(byKey['forwarding:a1'].hint).toBe('To anna@example.com, x@other.org')
    expect(familyRows(family, null, null).map((row) => row.key)).toEqual(['addresses', 'dns', 'filtered', 'settings'])
  })

  it('marks mailboxes that are full or nearly full', () => {
    const usage = { messages: 1, blocked: false, blocked_reason: '', blocked_at: null }
    const boxes = [
      { ...mailboxes[0], id: 'n', local_part: 'nearly', quota_bytes: 1000, usage: { ...usage, used_bytes: 950, nearly_full: true } },
      { ...mailboxes[0], id: 'f', local_part: 'full', quota_bytes: 1000, usage: { ...usage, used_bytes: 1000, nearly_full: true } },
      { ...mailboxes[0], id: 'r', local_part: 'room', quota_bytes: 1000, usage: { ...usage, used_bytes: 100, nearly_full: false } },
      { ...mailboxes[0], id: 'u', local_part: 'unlimited', quota_bytes: 0, usage: { ...usage, used_bytes: 5000 } },
      { ...mailboxes[1], id: 'b', local_part: 'both', quota_bytes: 1000, usage: { ...usage, blocked: true, used_bytes: 990, nearly_full: true } },
    ]
    const byKey = Object.fromEntries(familyRows(family, boxes, []).map((row) => [row.key, row]))
    expect([byKey['mailbox:n'].status, byKey['mailbox:n'].statusText]).toEqual(['attention', 'Nearly full'])
    expect([byKey['mailbox:f'].status, byKey['mailbox:f'].statusText]).toEqual(['attention', 'Full'])
    expect(byKey['mailbox:r'].status).toBeUndefined()
    expect(byKey['mailbox:u'].status).toBeUndefined()
    // Not being able to send matters more: it is what the row says.
    expect(byKey['mailbox:b'].statusText).toBe("Can't send")
  })

  it('marks the row of the open page', () => {
    const rows = familyRows(family, mailboxes, aliases)
    const current = (hash: string) => rows.find((row) => row.isCurrent(parseRoute(hash)))?.key ?? null
    expect(current('#/domains/example.com')).toBe('addresses')
    expect(current('#/domains/example.com?forwarding=a1')).toBe('addresses')
    expect(current('#/domains/example.com/dns')).toBe('dns')
    expect(current('#/domains/example.com/mailboxes/anna')).toBe('mailbox:m1')
    expect(current('#/domains/example.com/mailboxes/anna/import')).toBe('mailbox:m1')
    expect(current('#/domains/example.com/mailboxes/anna/connect?created=1')).toBe('mailbox:m1')
    expect(current('#/domains/example.com/forwarding/info@example.com')).toBe('forwarding:a1')
    expect(current('#/domains/example.com/forwarding/*@example.com')).toBe('forwarding:a2')
    expect(current('#/domains/example.com/forwarding/new')).toBeNull()
    expect(current('#/domains/other.org')).toBeNull()
  })
})

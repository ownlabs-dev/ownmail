import { describe, expect, it } from 'vitest'
import { modules } from '../../modules/registry.ts'
import { parseRoute } from '../../shared/routing/index.ts'
import { accountInitials, ALL, currentRow, familyFromRoute, hueOf, initialsOf, overviewRows, railEntries, selectTile } from './selection.ts'

const domains = ['example.com', 'shop.de']
const overview = overviewRows(modules)

function tileFor(hash: string, previous = ALL) {
  return selectTile(parseRoute(hash), domains, overview, previous)
}

describe('route to selection', () => {
  it('opens the domain a domain page names, in any case', () => {
    expect(tileFor('#/domains/example.com')).toBe('example.com')
    expect(tileFor('#/domains/Shop.DE/dns')).toBe('shop.de')
    expect(tileFor('#/domains/shop.de/mailboxes/info')).toBe('shop.de')
    expect(familyFromRoute(parseRoute('#/domains'))).toBeNull()
  })

  it('keeps an unknown domain as it is, so its page can say it is not here', () => {
    expect(tileFor('#/domains/unknown.org')).toBe('unknown.org')
  })

  it('selects "All" for the start page and the areas of the overview', () => {
    expect(tileFor('#/', 'shop.de')).toBe(ALL)
    expect(tileFor('#/domains', 'shop.de')).toBe(ALL)
    expect(tileFor('#/domains?new=1', 'shop.de')).toBe(ALL)
    expect(tileFor('#/organisations', 'shop.de')).toBe(ALL)
  })

  it('keeps the open domain for server pages, while it exists', () => {
    expect(tileFor('#/settings', 'shop.de')).toBe('shop.de')
    expect(tileFor('#/backups', 'gone.org')).toBe(ALL)
    expect(tileFor('#/tokens')).toBe(ALL)
  })
})

describe('the overview column', () => {
  it('lists the start page and the areas of the main group', () => {
    expect(overview.map((row) => [row.label, row.href])).toEqual([
      ['Overview', '#/'],
      ['Domains', '#/domains'],
      ['Organisations', '#/organisations'],
      ['Outgoing mail', '#/queue'],
    ])
  })

  it('marks the row of the current page, but not for a domain page', () => {
    expect(currentRow(overview, parseRoute('#/'))).toBe('overview')
    expect(currentRow(overview, parseRoute('#/domains'))).toBe('overview:domains')
    expect(currentRow(overview, parseRoute('#/organisations'))).toBe('overview:organisations')
    expect(currentRow(overview, parseRoute('#/domains/example.com'))).toBeNull()
    expect(currentRow(overview, parseRoute('#/settings'))).toBeNull()
  })
})

describe('rail entries', () => {
  it('shows the server group at the bottom of the rail, in the order of the registry', () => {
    expect(railEntries(modules, null).map((entry) => [entry.label, entry.href])).toEqual([
      ['Server status', '#/status'],
      ['Activity', '#/activity'],
      ['Settings', '#/settings'],
      ['Backups', '#/backups'],
      ['Administrators', '#/admins'],
      ['Access tokens', '#/tokens'],
    ])
  })

  it('marks the open area', () => {
    const entries = railEntries(modules, 'backups')
    expect(entries.filter((entry) => entry.current).map((entry) => entry.key)).toEqual(['backups'])
    expect(railEntries(modules, 'domains').some((entry) => entry.current)).toBe(false)
  })
})

describe('tile faces', () => {
  it('takes two letters of the domain name', () => {
    expect(initialsOf('example.com')).toBe('Ex')
    expect(initialsOf('42-shop.de')).toBe('42')
    expect(initialsOf('--.de')).toBe('--')
  })

  it('gives a domain always the same of six colours', () => {
    expect(hueOf('example.com')).toBe(hueOf('example.com'))
    for (const domain of ['a.de', 'b.de', 'example.com', 'shop.de']) {
      expect(hueOf(domain)).toBeGreaterThanOrEqual(0)
      expect(hueOf(domain)).toBeLessThan(6)
    }
  })

  it('takes the initials of an administrator', () => {
    expect(accountInitials('anna.berg@example.com')).toBe('AB')
    expect(accountInitials('max@example.com')).toBe('MA')
    expect(accountInitials('')).toBe('?')
  })
})

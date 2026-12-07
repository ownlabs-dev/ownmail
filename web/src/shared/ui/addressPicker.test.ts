import { describe, expect, it } from 'vitest'
import { addAddresses, asDomain, isAddress, limitMessage, matchSuggestions, splitAddresses, uniqueSuggestions } from './addressPicker.ts'

describe('address picker', () => {
  it('splits typed or pasted text into addresses', () => {
    expect(splitAddresses(' a@example.com, b@example.org;c@example.net\nd@example.de ')).toEqual([
      'a@example.com',
      'b@example.org',
      'c@example.net',
      'd@example.de',
    ])
    expect(splitAddresses(' ,; ')).toEqual([])
  })

  it('knows a complete address', () => {
    expect(isAddress('anna@example.com')).toBe(true)
    expect(isAddress(' anna@example.com ')).toBe(true)
    expect(isAddress('anna')).toBe(false)
    expect(isAddress('anna@example')).toBe(false)
    expect(isAddress('<anna@example.com>')).toBe(false)
  })

  it('adds addresses lowercased, in order and once', () => {
    expect(addAddresses(['a@example.com'], 'B@Example.org, a@example.com b@example.org', 5)).toEqual({
      value: ['a@example.com', 'b@example.org'],
      rest: '',
      error: null,
    })
  })

  it('keeps what is not an address in the field, with a message', () => {
    expect(addAddresses([], 'a@example.com anna c@example.com', 5)).toEqual({
      value: ['a@example.com'],
      rest: 'anna c@example.com',
      error: '“anna” is not a complete e-mail address. Write it like anna@example.com.',
    })
  })

  it('stops at the limit', () => {
    expect(addAddresses(['a@example.com'], 'b@example.com c@example.com', 2)).toEqual({
      value: ['a@example.com', 'b@example.com'],
      rest: 'c@example.com',
      error: 'Add at most 2 addresses.',
    })
    expect(limitMessage(1)).toBe('Only one address fits here. Remove it first to choose another.')
    // An address already there doesn't count against the limit.
    expect(addAddresses(['a@example.com'], 'A@example.com', 1).error).toBeNull()
  })

  it('suggests by address or name, leaving out excluded ones', () => {
    const all = [
      { address: 'anna@example.com', hint: 'Mailbox' },
      { address: 'bob@example.com', hint: 'Anna’s assistant', name: 'Anna’s assistant' },
      { address: 'sales@example.com', hint: 'Forwarding' },
    ]
    expect(matchSuggestions(all, 'ANNA').map((entry) => entry.address)).toEqual(['anna@example.com', 'bob@example.com'])
    expect(matchSuggestions(all, '', ['Sales@example.com']).map((entry) => entry.address)).toEqual([
      'anna@example.com',
      'bob@example.com',
    ])
    expect(matchSuggestions(all, 'nobody')).toEqual([])
    // The kind of an address is not something to search for.
    expect(matchSuggestions(all, 'box').map((entry) => entry.address)).toEqual([])
  })

  it('lists each address once, sorted', () => {
    expect(
      uniqueSuggestions([
        { address: 'B@example.com', hint: 'Mailbox' },
        { address: 'a@example.com', hint: 'Forwarding' },
        { address: 'b@example.com', hint: 'Forwarding' },
        { address: ' ', hint: 'x' },
      ]),
    ).toEqual([
      { address: 'a@example.com', hint: 'Forwarding' },
      { address: 'b@example.com', hint: 'Mailbox' },
    ])
  })

  it('takes domains where they are allowed', () => {
    expect(asDomain('@Partner.COM')).toBe('partner.com')
    expect(asDomain('partner')).toBeNull()
    expect(asDomain('-bad.com')).toBeNull()
    expect(addAddresses([], 'ceo@partner.com @Supplier.de', 5, true)).toEqual({ value: ['ceo@partner.com', 'supplier.de'], rest: '', error: null })
    expect(addAddresses([], 'supplier.de', 5).error).toContain('is not a complete e-mail address')
    expect(addAddresses([], 'nonsense', 5, true).error).toContain('neither an e-mail address nor a domain')
  })
})

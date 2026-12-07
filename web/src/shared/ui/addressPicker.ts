import { t } from '../i18n/index.ts'

// What the address picker (AddressPicker.tsx) does with typed or pasted text, kept apart from the component so
// it can be tested on its own.

// An address someone can pick, with a short hint ("Mailbox", a person's name) shown below it. Typing finds it
// by its address or by name, never by a hint that describes its kind.
export type AddressSuggestion = { address: string; hint: string; name?: string }

const ADDRESS = /^[^\s@<>"]+@[^\s@<>"]+\.[^\s@<>"]+$/

// Keys that turn the typed text into an address (Enter is handled by the picker, since it also chooses a
// suggestion).
export const SEPARATOR_KEYS = new Set([',', ';'])

export function isAddress(value: string): boolean {
  return ADDRESS.test(value.trim())
}

const DOMAIN = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$/

// A domain standing for every address of it: "example.com" (a leading "@" is dropped).
export function asDomain(value: string): string | null {
  const domain = value.trim().toLowerCase().replace(/^@/, '')
  return DOMAIN.test(domain) ? domain : null
}

export function splitAddresses(text: string): string[] {
  return text
    .split(/[\s,;]+/)
    .map((part) => part.trim())
    .filter(Boolean)
}

export function limitMessage(max: number): string {
  return max === 1
    ? t({ defaultMessage: 'Only one address fits here. Remove it first to choose another.' })
    : t({ defaultMessage: 'Add at most {max} addresses.' }, { max })
}

export function notAnAddressMessage(text: string, domains = false): string {
  return domains
    ? t({ defaultMessage: '“{text}” is neither an e-mail address nor a domain. Write it like anna@example.com or example.com.' }, { text })
    : t({ defaultMessage: '“{text}” is not a complete e-mail address. Write it like anna@example.com.' }, { text })
}

export type AddResult = {
  value: string[]
  // The text left in the field: from the first part that couldn't be added.
  rest: string
  error: string | null
}

// Adds every address in the text (separated by spaces, commas or semicolons) in order, lowercased and
// without duplicates. With domains, a domain (every address of it) counts too. Stops at the first part that
// isn't one or doesn't fit, and leaves it and what follows in the field.
export function addAddresses(current: string[], text: string, max: number, domains = false): AddResult {
  const value = [...current]
  const parts = splitAddresses(text)
  for (let index = 0; index < parts.length; index++) {
    const part = parts[index]
    const address = isAddress(part) ? part.toLowerCase() : domains ? asDomain(part) : null
    if (!address) return { value, rest: parts.slice(index).join(' '), error: notAnAddressMessage(part, domains) }
    if (value.includes(address)) continue
    if (value.length >= max) return { value, rest: parts.slice(index).join(' '), error: limitMessage(max) }
    value.push(address)
  }
  return { value, rest: '', error: null }
}

// The suggestions that match the typed text, by address or name, leaving out the excluded addresses.
export function matchSuggestions(
  suggestions: readonly AddressSuggestion[],
  query: string,
  exclude: readonly string[] = [],
): AddressSuggestion[] {
  const needle = query.trim().toLowerCase()
  const skip = new Set(exclude.map((address) => address.toLowerCase()))
  return suggestions.filter(
    (entry) =>
      !skip.has(entry.address.toLowerCase()) &&
      (!needle || entry.address.toLowerCase().includes(needle) || (entry.name ?? '').toLowerCase().includes(needle)),
  )
}

// One entry per address, sorted, the first hint winning.
export function uniqueSuggestions(entries: readonly AddressSuggestion[]): AddressSuggestion[] {
  const seen = new Map<string, AddressSuggestion>()
  for (const entry of entries) {
    const address = entry.address.trim().toLowerCase()
    if (address && !seen.has(address)) seen.set(address, { ...entry, address })
  }
  return [...seen.values()].sort((a, b) => a.address.localeCompare(b.address))
}

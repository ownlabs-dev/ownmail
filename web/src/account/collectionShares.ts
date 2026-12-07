// Texts and checks for sharing calendars and address books (CollectionShareDialog, CalendarsSection).
import { validatePersonAddress } from '../shared/sharing/index.ts'
import type { CollectionShare, ReceivedCollection, ShareAccess } from './api.ts'
import { t } from '../shared/i18n/index.ts'

export const ACCESSES: readonly ShareAccess[] = ['read', 'read-write']

export const accessLabel = (access: ShareAccess): string =>
  access === 'read-write' ? t({ defaultMessage: 'Can view and change' }) : t({ defaultMessage: 'Can view' })

// One line about who a calendar or address book is shared with.
export function sharedWithText(shares: readonly CollectionShare[]): string {
  if (shares.length === 0) return t({ defaultMessage: 'Only you' })
  if (shares.length === 1) return t({ defaultMessage: 'Shared with {name}' }, { name: shareName(shares[0]) })
  return t({ defaultMessage: 'Shared with {count} people' }, { count: shares.length })
}

export function shareName(share: Pick<CollectionShare, 'address' | 'display_name' | 'group'>): string {
  if (!share.address) return t({ defaultMessage: 'A removed mailbox' })
  if (share.group) return t({ defaultMessage: '{address} (everyone it delivers to)' }, { address: share.address })
  return share.display_name ? `${share.display_name} (${share.address})` : share.address
}

export const notInEffectHint = () =>
  t({ defaultMessage: 'Not in effect: this mailbox is no longer one of your organisation’s people. It works again if that changes.' })

// Why an address can't be added to the list, or null.
export function addShareError(value: string, own: string, list: readonly Pick<CollectionShare, 'address'>[]): string | null {
  const problem = validatePersonAddress(value)
  if (problem) return problem
  const address = value.trim().toLowerCase()
  if (address === own.toLowerCase()) return t({ defaultMessage: 'Enter the address of someone else.' })
  if (list.some((share) => share.address.toLowerCase() === address)) return t({ defaultMessage: '{address} is in the list already.' }, { address })
  return null
}

// Where the person finds a received calendar or address book, and who it is from.
export function receivedFromText(item: Pick<ReceivedCollection, 'owner_address' | 'owner_display_name'>): string {
  return item.owner_display_name
    ? t({ defaultMessage: 'From {name} ({address})' }, { name: item.owner_display_name, address: item.owner_address })
    : t({ defaultMessage: 'From {address}' }, { address: item.owner_address })
}

// The people to suggest: not the person, not those in the list already.
export function suggestions<T extends { address: string }>(people: readonly T[], own: string, list: readonly { address: string }[]): T[] {
  const taken = new Set([own.toLowerCase(), ...list.map((share) => share.address.toLowerCase())])
  return people.filter((person) => !taken.has(person.address.toLowerCase()))
}

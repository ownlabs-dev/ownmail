import { request } from '../api.ts'

// Contacts in the browser: the contacts of the mailbox's own address books and of those shared with it, through
// the mailbox area's API (/account/api/contacts). They are the same cards contacts programs see.

export type ContactLabel = 'home' | 'work' | 'mobile' | 'other'

export type ContactValue = { label: ContactLabel; value: string }

export type ContactAddress = {
  label: ContactLabel
  street: string
  city: string
  postal: string
  region: string
  country: string
}

export type Contact = {
  book: string
  id: string
  etag: string
  name: string
  given: string
  family: string
  org: string
  title: string
  note: string
  birthday: string
  emails: ContactValue[]
  phones: ContactValue[]
  addresses: ContactAddress[]
}

export type AddressBook = {
  id: string
  name: string
  own: boolean
  writable: boolean
  // The address of whoever shared it ("" for the own).
  owner: string
  // The own address book's name, for its upload and download.
  collection?: string
}

export type ContactList = { books: AddressBook[]; contacts: Contact[]; max_file_bytes: number }

export const contactsKey = ['account', 'contacts'] as const

export async function loadContacts(): Promise<ContactList> {
  const list = await request<ContactList>('/contacts')
  return {
    ...list,
    books: list.books ?? [],
    contacts: (list.contacts ?? []).map((c) => ({
      ...c,
      emails: c.emails ?? [],
      phones: c.phones ?? [],
      addresses: c.addresses ?? [],
    })),
  }
}

// Saves a contact: id "new" makes one. The ETag the page saw keeps a change made meanwhile elsewhere.
export function saveContact(book: string, id: string, contact: Contact): Promise<Contact> {
  return request<Contact>(`/contacts/${encodeURIComponent(book)}/${encodeURIComponent(id)}`, {
    method: 'PUT',
    body: contact,
    headers: id === 'new' || !contact.etag ? undefined : { 'If-Match': contact.etag },
  })
}

export function deleteContact(contact: Contact): Promise<void> {
  return request<void>(`/contacts/${encodeURIComponent(contact.book)}/${encodeURIComponent(contact.id)}`, {
    method: 'DELETE',
    headers: { 'If-Match': contact.etag },
  })
}

export function emptyContact(book: string): Contact {
  return {
    book,
    id: 'new',
    etag: '',
    name: '',
    given: '',
    family: '',
    org: '',
    title: '',
    note: '',
    birthday: '',
    emails: [],
    phones: [],
    addresses: [],
  }
}

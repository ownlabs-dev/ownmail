import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Field, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { Menu, MenuContent, MenuItem, MenuTrigger } from '@ui-sdk/react/menu'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@ui-sdk/react/select'
import { Textarea } from '@ui-sdk/react/textarea'
import { toast } from '@ui-sdk/react/toast'
import { useMemo, useRef, useState, type FormEvent, type MouseEvent } from 'react'
import { formatDate } from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, wentThrough } from '../../shared/query/index.ts'
import { EmptyState, ErrorState, LoadingState } from '../../shared/ui/index.ts'
import { accountErrorMessage, exportURL, importFile, loadSharePeople } from '../api.ts'
import { sharePeopleKey } from '../queries.ts'
import { composeHref, contactsHref, navigate, type AccountRoute } from '../router.ts'
import { Avatar } from '../mail/Avatar.tsx'
import { CloseIcon, PencilIcon, PhoneIcon, SearchIcon, TrashIcon } from '../mail/icons.tsx'
import '../mail/mail.css'
import './contacts.css'
import {
  contactsKey,
  deleteContact,
  emptyContact,
  loadContacts,
  saveContact,
  type AddressBook,
  type Contact,
  type ContactAddress,
  type ContactLabel,
  type ContactValue,
} from './api.ts'

type ContactsRoute = Extract<AccountRoute, { view: 'contacts' }>

// The organisation's people, shown as an address book of its own that nobody changes here.
const DIRECTORY = 'directory'

function go(href: string) {
  return (event: MouseEvent) => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(href)
  }
}

function labelText(label: ContactLabel): string {
  switch (label) {
    case 'home':
      return t({ defaultMessage: 'Home', description: 'Kind of an address or number of a contact' })
    case 'work':
      return t({ defaultMessage: 'Work', description: 'Kind of an address or number of a contact' })
    case 'mobile':
      return t({ defaultMessage: 'Mobile', description: 'Kind of a phone number of a contact' })
  }
  return t({ defaultMessage: 'Other', description: 'Kind of an address or number of a contact' })
}

// The name of an address book; the one every mailbox has gets a name in the interface's language.
function bookName(b: AddressBook): string {
  return b.own && b.collection === 'contacts' && b.name === 'Contacts' ? t({ defaultMessage: 'Your contacts' }) : b.name
}

function displayName(c: Contact): string {
  return c.name || [c.given, c.family].filter(Boolean).join(' ') || c.org || c.emails[0]?.value || t({ defaultMessage: '(no name)' })
}

// The key a contact is sorted and grouped by: the family name when there is one.
function sortKey(c: Contact): string {
  return (c.family || displayName(c)).toLocaleLowerCase()
}

function matches(c: Contact, search: string): boolean {
  const q = search.trim().toLocaleLowerCase()
  if (!q) return true
  return [c.name, c.given, c.family, c.org, c.title, ...c.emails.map((e) => e.value), ...c.phones.map((p) => p.value)]
    .some((v) => v.toLocaleLowerCase().includes(q))
}

export function ContactsApp({ route }: { route: ContactsRoute }) {
  const contacts = useQuery({ queryKey: contactsKey, queryFn: loadContacts })
  const people = useQuery({ queryKey: sharePeopleKey, queryFn: loadSharePeople })
  if (contacts.isPending) return <LoadingState />
  if (contacts.isError) return <ErrorState message={accountErrorMessage(contacts.error)} onRetry={() => contacts.refetch()} />

  // The directory as contacts: read only, a name and an address.
  const directory: Contact[] = (people.data ?? []).map((p) => ({
    ...emptyContact(DIRECTORY),
    id: p.address,
    name: p.display_name || p.address,
    emails: [{ label: 'work', value: p.address }],
  }))
  const books: AddressBook[] = [
    ...contacts.data.books,
    ...(directory.length ? [{ id: DIRECTORY, name: t({ defaultMessage: 'Your organisation' }), own: false, writable: false, owner: '' }] : []),
  ]
  const all = [...contacts.data.contacts, ...directory]
  const open = route.contact && route.contact !== 'new' ? all.find((c) => c.book === route.book && c.id === route.contact) : undefined
  const ownBook = contacts.data.books.find((b) => b.own)
  return (
    <div className={`mail contacts${route.contact ? ' mail-reading' : ''}`}>
      <ContactList books={books} contacts={all} route={route} ownBook={ownBook} maxFile={contacts.data.max_file_bytes} />
      <section className="mail-reader" aria-label={t({ defaultMessage: 'Contact' })}>
        {route.edit && route.book ? (
          <ContactForm key={`${route.book}/${route.contact}`} book={books.find((b) => b.id === route.book)}
            contact={route.contact === 'new' ? emptyContact(route.book) : open} search={route.search} />
        ) : open ? (
          <ContactCard contact={open} book={books.find((b) => b.id === open.book)} search={route.search} />
        ) : route.contact ? (
          <EmptyState title={t({ defaultMessage: "This contact isn't there any more" })} />
        ) : (
          <EmptyState title={t({ defaultMessage: 'No contact open' })} description={t({ defaultMessage: 'Choose a contact from the list.' })} />
        )}
      </section>
    </div>
  )
}

function ContactList({ books, contacts, route, ownBook, maxFile }: {
  books: AddressBook[]; contacts: Contact[]; route: ContactsRoute; ownBook?: AddressBook; maxFile: number
}) {
  const [text, setText] = useState(route.search)
  const [shown, setShown] = useState<string>('all')
  const fileInput = useRef<HTMLInputElement>(null)
  const upload = useMutation({
    mutationFn: (file: File) => importFile({ kind: 'addressbook', name: ownBook?.collection ?? '' }, file),
  })
  const visible = useMemo(
    () =>
      contacts
        .filter((c) => (shown === 'all' ? true : c.book === shown) && matches(c, text))
        .sort((a, b) => sortKey(a).localeCompare(sortKey(b))),
    [contacts, shown, text],
  )
  const groups = useMemo(() => {
    const out: { letter: string; list: Contact[] }[] = []
    for (const c of visible) {
      const first = sortKey(c).charAt(0).toLocaleUpperCase()
      const letter = /\p{L}/u.test(first) ? first : '#'
      const last = out[out.length - 1]
      if (last?.letter === letter) last.list.push(c)
      else out.push({ letter, list: [c] })
    }
    return out
  }, [visible])

  const onFile = async (file: File | undefined) => {
    if (fileInput.current) fileInput.current.value = ''
    if (!file) return
    if (file.size > maxFile) {
      toast.error(t({ defaultMessage: 'The file is too large.' }))
      return
    }
    try {
      const res = await upload.mutateAsync(file)
      toast.success(
        t({ defaultMessage: '{added, plural, one {# contact added} other {# contacts added}}, {replaced, number} replaced.' }, {
          added: res.added,
          replaced: res.replaced,
        }),
      )
    } catch (err) {
      toast.error(accountErrorMessage(err))
    }
  }

  const newHref = ownBook ? contactsHref(ownBook.id, 'new') : ''
  const submit = (event: FormEvent) => event.preventDefault()
  return (
    <section className="mail-list contacts-list" aria-label={t({ defaultMessage: 'Contacts' })}>
      <header className="mail-list-head">
        <div className="contacts-head">
          <h1 className="mail-title">{t({ defaultMessage: 'Contacts' })}</h1>
          <div className="contacts-head-actions">
            {ownBook ? (
              <Button data-variant="solid" render={<a href={newHref} onClick={go(newHref)} />}>
                <PencilIcon />
                {t({ defaultMessage: 'New contact' })}
              </Button>
            ) : null}
            {ownBook?.collection ? (
              <Menu>
                <MenuTrigger render={<Button />}>{t({ defaultMessage: 'More', description: 'Button opening a menu of more actions' })}</MenuTrigger>
                <MenuContent align="end">
                  <MenuItem onSelect={() => fileInput.current?.click()}>{t({ defaultMessage: 'Add contacts from a file' })}</MenuItem>
                  <MenuItem render={<a href={exportURL({ kind: 'addressbook', name: ownBook.collection })} download />}>
                    {t({ defaultMessage: 'Download all contacts' })}
                  </MenuItem>
                </MenuContent>
              </Menu>
            ) : null}
            <input ref={fileInput} type="file" accept=".vcf,text/vcard,text/x-vcard" hidden onChange={(e) => void onFile(e.target.files?.[0])} />
          </div>
        </div>
        <form role="search" className="mail-search" onSubmit={submit}>
          <SearchIcon />
          <Input type="search" value={text} onValueChange={setText} aria-label={t({ defaultMessage: 'Search contacts' })}
            placeholder={t({ defaultMessage: 'Search' })} />
        </form>
        {books.length > 1 ? (
          <Select value={shown} onValueChange={(v) => setShown(v ?? 'all')}>
            <SelectTrigger aria-label={t({ defaultMessage: 'Address book' })}>
              <SelectValue>{shown === 'all' ? t({ defaultMessage: 'All address books' }) : bookName(books.find((b) => b.id === shown) ?? books[0])}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t({ defaultMessage: 'All address books' })}</SelectItem>
              {books.map((b) => (
                <SelectItem key={b.id} value={b.id}>{bookName(b)}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : null}
      </header>
      {visible.length === 0 ? (
        <EmptyState title={text ? t({ defaultMessage: 'Nothing found' }) : t({ defaultMessage: 'No contacts yet' })}
          description={text ? undefined : t({ defaultMessage: 'Add a contact, or add contacts from a file of another program.' })} />
      ) : (
        groups.map((g) => (
          <div key={g.letter} className="contacts-group">
            <h2 className="contacts-letter">{g.letter}</h2>
            <ul className="mail-messages">
              {g.list.map((c) => {
                const href = contactsHref(c.book, c.id, false, text)
                const current = c.book === route.book && c.id === route.contact
                return (
                  <li key={`${c.book}/${c.id}`}>
                    <a href={href} onClick={go(href)} className="contacts-row" aria-current={current ? 'true' : undefined}>
                      <Avatar name={displayName(c)} seed={c.emails[0]?.value} />
                      <span className="contacts-row-text">
                        <span className="contacts-row-name">{displayName(c)}</span>
                        <span className="contacts-row-detail">{[c.org, c.emails[0]?.value, c.phones[0]?.value].find((x) => x && x !== displayName(c)) ?? ''}</span>
                      </span>
                    </a>
                  </li>
                )
              })}
            </ul>
          </div>
        ))
      )}
    </section>
  )
}

function ContactCard({ contact: c, book, search }: { contact: Contact; book?: AddressBook; search: string }) {
  const remove = useMutation({ mutationFn: deleteContact, meta: { errorToast: (e: unknown) => accountErrorMessage(e) } })
  const writable = !!book?.writable
  const onDelete = async () => {
    const yes = await confirm({
      title: t({ defaultMessage: 'Delete {name}?' }, { name: displayName(c) }),
      description: t({ defaultMessage: 'The contact is deleted on all your devices.' }),
      confirmLabel: t({ defaultMessage: 'Delete contact' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (yes && (await wentThrough(remove.mutateAsync(c)))) {
      toast.success(t({ defaultMessage: '{name} was deleted.' }, { name: displayName(c) }))
      navigate(contactsHref(undefined, undefined, false, search))
    }
  }
  const back = contactsHref(undefined, undefined, false, search)
  const edit = contactsHref(c.book, c.id, true, search)
  const role = [c.title, c.org].filter(Boolean).join(' · ')
  return (
    <article className="contact-card">
      <div className="mail-toolbar" role="toolbar" aria-label={t({ defaultMessage: 'Actions for this contact' })}>
        <span className="mail-back">
          <a href={back} onClick={go(back)} className="mail-icon-button" aria-label={t({ defaultMessage: 'Back to the list' })}
            data-tip={t({ defaultMessage: 'Back to the list' })}>
            <CloseIcon />
          </a>
        </span>
        {writable ? (
          <div className="mail-toolbar-group">
            <a href={edit} onClick={go(edit)} className="mail-icon-button" aria-label={t({ defaultMessage: 'Edit' })} data-tip={t({ defaultMessage: 'Edit' })}>
              <PencilIcon />
            </a>
            <button type="button" className="mail-icon-button" data-tone="danger" aria-label={t({ defaultMessage: 'Delete contact' })}
              data-tip={t({ defaultMessage: 'Delete contact' })} onClick={() => void onDelete()}>
              <TrashIcon />
            </button>
          </div>
        ) : null}
      </div>
      <header className="contact-head">
        <Avatar name={displayName(c)} seed={c.emails[0]?.value} size="large" />
        <div>
          <h2 className="contact-name">{displayName(c)}</h2>
          {role ? <p className="muted contact-role">{role}</p> : null}
          {book ? (
            <p className="muted contact-book">
              {book.owner
                ? t({ defaultMessage: 'In “{book}” of {owner}' }, { book: bookName(book), owner: book.owner })
                : t({ defaultMessage: 'In “{book}”' }, { book: bookName(book) })}
            </p>
          ) : null}
        </div>
      </header>
      {c.emails[0] || c.phones[0] ? (
        <div className="contact-actions">
          {c.emails[0] ? (
            <Button render={<a href={composeHref(undefined, { to: c.emails[0].value })} onClick={go(composeHref(undefined, { to: c.emails[0].value }))} />}>
              <PencilIcon />
              {t({ defaultMessage: 'Write e-mail' })}
            </Button>
          ) : null}
          {c.phones[0] ? (
            <Button render={<a href={`tel:${c.phones[0].value.replace(/[^\d+]/g, '')}`} />}>
              <PhoneIcon />
              {t({ defaultMessage: 'Call' })}
            </Button>
          ) : null}
        </div>
      ) : null}
      <dl className="contact-fields">
        {c.emails.map((e, i) => {
          const write = composeHref(undefined, { to: e.value })
          return (
            <div key={`e${i}`}>
              <dt>{t({ defaultMessage: 'E-mail ({kind})' }, { kind: labelText(e.label) })}</dt>
              <dd>
                <a href={write} onClick={go(write)}>{e.value}</a>
              </dd>
            </div>
          )
        })}
        {c.phones.map((p, i) => (
          <div key={`p${i}`}>
            <dt>{t({ defaultMessage: 'Phone ({kind})' }, { kind: labelText(p.label) })}</dt>
            <dd>
              <a href={`tel:${p.value.replace(/[^\d+]/g, '')}`}>{p.value}</a>
            </dd>
          </div>
        ))}
        {c.addresses.map((a, i) => (
          <div key={`a${i}`}>
            <dt>{t({ defaultMessage: 'Address ({kind})' }, { kind: labelText(a.label) })}</dt>
            <dd className="contact-address">{[a.street, [a.postal, a.city].filter(Boolean).join(' '), a.region, a.country].filter(Boolean).join('\n')}</dd>
          </div>
        ))}
        {c.birthday ? (
          <div>
            <dt>{t({ defaultMessage: 'Birthday' })}</dt>
            <dd>{formatDate(`${c.birthday}T12:00:00`)}</dd>
          </div>
        ) : null}
        {c.note ? (
          <div>
            <dt>{t({ defaultMessage: 'Note' })}</dt>
            <dd className="contact-note">{c.note}</dd>
          </div>
        ) : null}
      </dl>
    </article>
  )
}

const LABELS: ContactLabel[] = ['home', 'work', 'mobile', 'other']

function LabelSelect({ value, onChange, name, mobile = true }: { value: ContactLabel; onChange: (v: ContactLabel) => void; name: string; mobile?: boolean }) {
  return (
    <Select value={value} onValueChange={(v) => v && onChange(v as ContactLabel)}>
      <SelectTrigger className="contact-label" aria-label={name}>
        <SelectValue>{labelText(value)}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        {LABELS.filter((l) => mobile || l !== 'mobile').map((l) => (
          <SelectItem key={l} value={l}>{labelText(l)}</SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function ContactForm({ book, contact, search }: { book?: AddressBook; contact?: Contact; search: string }) {
  const [c, setC] = useState<Contact | undefined>(contact)
  const [error, setError] = useState<string | null>(null)
  const save = useMutation({ mutationFn: (x: Contact) => saveContact(x.book, x.id, x) })
  if (!book || !c) return <EmptyState title={t({ defaultMessage: "This contact isn't there any more" })} />
  if (!book.writable) return <EmptyState title={t({ defaultMessage: 'You may only read this address book.' })} />
  const set = (patch: Partial<Contact>) => {
    setC({ ...c, ...patch })
    setError(null)
  }
  const back = c.id === 'new' ? contactsHref(undefined, undefined, false, search) : contactsHref(c.book, c.id, false, search)
  const onSubmit = async (event: FormEvent) => {
    event.preventDefault()
    try {
      const saved = await save.mutateAsync(c)
      toast.success(t({ defaultMessage: '{name} was saved.' }, { name: displayName(saved) }))
      navigate(contactsHref(saved.book, saved.id, false, search), true)
    } catch (err) {
      setError(accountErrorMessage(err))
    }
  }
  const values = (key: 'emails' | 'phones', label: string, add: string, type: string, mobile: boolean) => (
    <fieldset className="contact-values">
      <legend>{label}</legend>
      {c[key].map((v: ContactValue, i: number) => (
        <div key={i} className="contact-value">
          <LabelSelect value={v.label} name={t({ defaultMessage: 'Kind of {field}' }, { field: label })} mobile={mobile}
            onChange={(l) => set({ [key]: c[key].map((x, j) => (j === i ? { ...x, label: l } : x)) })} />
          <Input type={type} value={v.value} aria-label={label}
            onValueChange={(value) => set({ [key]: c[key].map((x, j) => (j === i ? { ...x, value } : x)) })} />
          <button type="button" className="mail-icon-button" aria-label={t({ defaultMessage: 'Remove' })}
            onClick={() => set({ [key]: c[key].filter((_, j) => j !== i) })}>
            <CloseIcon />
          </button>
        </div>
      ))}
      <div>
        <Button onClick={() => set({ [key]: [...c[key], { label: key === 'phones' ? 'mobile' : 'home', value: '' }] })}>{add}</Button>
      </div>
    </fieldset>
  )
  const addressField = (i: number, k: keyof Omit<ContactAddress, 'label'>, label: string) => (
    <Input value={c.addresses[i][k]} aria-label={label} placeholder={label}
      onValueChange={(value) => set({ addresses: c.addresses.map((x, j) => (j === i ? { ...x, [k]: value } : x)) })} />
  )
  return (
    <form className="mail-compose-page contact-form" onSubmit={onSubmit} noValidate>
      <header className="mail-compose-head">
        <h2>{c.id === 'new' ? t({ defaultMessage: 'New contact' }) : t({ defaultMessage: 'Edit contact' })}</h2>
        <a href={back} onClick={go(back)} className="mail-icon-button" aria-label={t({ defaultMessage: 'Close' })} data-tip={t({ defaultMessage: 'Close' })}>
          <CloseIcon />
        </a>
      </header>
      <div className="form">
        <div className="contact-row2">
          <Field name="given">
            <FieldLabel>{t({ defaultMessage: 'First name' })}</FieldLabel>
            <Input value={c.given} onValueChange={(given) => set({ given, name: '' })} autoFocus />
          </Field>
          <Field name="family">
            <FieldLabel>{t({ defaultMessage: 'Last name' })}</FieldLabel>
            <Input value={c.family} onValueChange={(family) => set({ family, name: '' })} />
          </Field>
        </div>
        <div className="contact-row2">
          <Field name="org">
            <FieldLabel>{t({ defaultMessage: 'Company' })}</FieldLabel>
            <Input value={c.org} onValueChange={(org) => set({ org })} />
          </Field>
          <Field name="title">
            <FieldLabel>{t({ defaultMessage: 'Job title' })}</FieldLabel>
            <Input value={c.title} onValueChange={(title) => set({ title })} />
          </Field>
        </div>
        {values('emails', t({ defaultMessage: 'E-mail addresses' }), t({ defaultMessage: 'Add e-mail address' }), 'email', false)}
        {values('phones', t({ defaultMessage: 'Phone numbers' }), t({ defaultMessage: 'Add phone number' }), 'tel', true)}
        <fieldset className="contact-values">
          <legend>{t({ defaultMessage: 'Addresses' })}</legend>
          {c.addresses.map((a, i) => (
            <div key={i} className="contact-address-edit">
              <div className="contact-value">
                <LabelSelect value={a.label} name={t({ defaultMessage: 'Kind of address' })} mobile={false}
                  onChange={(l) => set({ addresses: c.addresses.map((x, j) => (j === i ? { ...x, label: l } : x)) })} />
                {addressField(i, 'street', t({ defaultMessage: 'Street' }))}
                <button type="button" className="mail-icon-button" aria-label={t({ defaultMessage: 'Remove' })}
                  onClick={() => set({ addresses: c.addresses.filter((_, j) => j !== i) })}>
                  <CloseIcon />
                </button>
              </div>
              <div className="contact-address-lines">
                {addressField(i, 'postal', t({ defaultMessage: 'Postal code' }))}
                {addressField(i, 'city', t({ defaultMessage: 'City' }))}
                {addressField(i, 'region', t({ defaultMessage: 'Region' }))}
                {addressField(i, 'country', t({ defaultMessage: 'Country' }))}
              </div>
            </div>
          ))}
          <div>
            <Button onClick={() => set({ addresses: [...c.addresses, { label: 'home', street: '', city: '', postal: '', region: '', country: '' }] })}>
              {t({ defaultMessage: 'Add address' })}
            </Button>
          </div>
        </fieldset>
        <Field name="birthday">
          <FieldLabel>{t({ defaultMessage: 'Birthday' })}</FieldLabel>
          <Input type="date" value={c.birthday} onValueChange={(birthday) => set({ birthday })} />
        </Field>
        <Field name="note">
          <FieldLabel>{t({ defaultMessage: 'Note' })}</FieldLabel>
          <Textarea value={c.note} rows={4} onValueChange={(note) => set({ note })} />
        </Field>
        {error ? <p className="notice" data-tone="danger" role="alert">{error}</p> : null}
        <div className="mail-compose-actions">
          <Button type="submit" data-variant="solid" disabled={save.isPending}>
            {save.isPending ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save' })}
          </Button>
          <Button render={<a href={back} onClick={go(back)} />}>{t({ defaultMessage: 'Cancel' })}</Button>
        </div>
      </div>
    </form>
  )
}

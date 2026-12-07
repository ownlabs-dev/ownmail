import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldLabel } from '@ui-sdk/react/field'
import { Switch, SwitchThumb } from '@ui-sdk/react/switch'
import { toast } from '@ui-sdk/react/toast'
import { useRef, useState } from 'react'
import { useMutation, useQuery, wentThrough } from '../shared/query/index.ts'
import { copyText, Section, StatusBadge } from '../shared/ui/index.ts'
import {
  accountErrorMessage,
  exportURL,
  importFile,
  isSessionEnded,
  loadCollections,
  loadReceivedCollections,
  loadSharePeople,
  removeReceivedCollection,
  setCollectionShares,
  setFreeBusyShown,
  setInvitationMail,
  type ClientSettings,
  type Collection,
  type Collections,
  type Me,
  type ReceivedCollection,
} from './api.ts'
import { CollectionShareDialog, type ShareInput } from './CollectionShareDialog.tsx'
import { accessLabel, receivedFromText, sharedWithText } from './collectionShares.ts'
import { collectionsKey, receivedCollectionsKey, sharePeopleKey } from './queries.ts'
import { calendarRows, entriesText, importedText, importFileError } from './rules.ts'
import { inSentence, t } from '../shared/i18n/index.ts'

// Calendars and address books: the settings for calendar and contacts programs, whether others in the
// organisation see when the person is busy, whether invitations from the organisation also come by mail, the
// upload and download of each calendar and address book, who each one is shared with, and those others shared
// with the person.
export function CalendarsSection({
  client,
  address,
  appPasswordsOnly,
  freeBusyShown,
  notifyInvitations,
  onChange,
}: {
  client: ClientSettings
  address: string
  appPasswordsOnly: boolean
  freeBusyShown: boolean
  notifyInvitations: boolean
  onChange: (me: Me) => void
}) {
  const collections = useQuery({ queryKey: collectionsKey, queryFn: loadCollections })
  const received = useQuery({ queryKey: receivedCollectionsKey, queryFn: loadReceivedCollections })
  const data: Collections | null = collections.data ?? null
  // A session that ended leads back to signing in (AccountScreen); nothing to say here.
  const error = collections.isError && !isSessionEnded(collections.error) ? accountErrorMessage(collections.error) : ''
  const [busy, setBusy] = useState<string | null>(null)
  const fileInput = useRef<HTMLInputElement>(null)
  const target = useRef<Collection | null>(null)
  const [sharing, setSharing] = useState<{ open: boolean; collection: Collection | null }>({ open: false, collection: null })
  const people = useQuery({ queryKey: sharePeopleKey, queryFn: loadSharePeople, enabled: sharing.open })
  const addFile = useMutation({
    mutationFn: ({ collection, file }: { collection: Collection; file: File }) => importFile(collection, file),
    // The variables hold the file: not kept once it is sent.
    gcTime: 0,
    // A session that ended leads back to signing in; nothing to say then.
    meta: { errorToast: (err) => (isSessionEnded(err) ? null : accountErrorMessage(err)) },
  })
  const saveShares = useMutation({
    mutationFn: ({ collection, shares }: { collection: Collection; shares: ShareInput[] }) =>
      setCollectionShares(collection, shares),
  })
  // A switch: its failure is a toast (a session that ended leads back to signing in).
  const busyTimes = useMutation({
    mutationFn: setFreeBusyShown,
    meta: { errorToast: (err) => (isSessionEnded(err) ? null : accountErrorMessage(err)) },
  })
  const invitationMail = useMutation({
    mutationFn: setInvitationMail,
    meta: { errorToast: (err) => (isSessionEnded(err) ? null : accountErrorMessage(err)) },
  })
  const removeReceived = useMutation({
    mutationFn: (item: ReceivedCollection) => removeReceivedCollection(item.id),
    // A session that ended leads back to signing in; nothing to say then.
    meta: { errorToast: (err) => (isSessionEnded(err) ? null : accountErrorMessage(err)) },
  })

  const rows = calendarRows(client, address, appPasswordsOnly)
  if (rows.length === 0) return null

  function choose(collection: Collection) {
    target.current = collection
    const input = fileInput.current
    if (!input) return
    input.accept = collection.kind === 'calendar' ? '.ics,text/calendar' : '.vcf,text/vcard'
    input.value = ''
    input.click()
  }

  async function upload(file: File) {
    const collection = target.current
    if (!collection || !data) return
    const problem = importFileError(file, collection.kind, data.max_file_bytes)
    if (problem) {
      toast.error(problem)
      return
    }
    setBusy(collection.kind + '/' + collection.name)
    const adding = addFile.mutateAsync({ collection, file })
    if (await wentThrough(adding)) toast.success(`${collection.display_name}: ${importedText(await adding, collection.kind)}`)
    setBusy(null)
  }

  // Failures show in the dialog (CollectionShareForm).
  async function share(collection: Collection, shares: ShareInput[]) {
    await saveShares.mutateAsync({ collection, shares })
    setSharing((current) => ({ ...current, open: false }))
    toast.success(
      shares.length === 0
        ? t({ defaultMessage: '{display_name} is no longer shared.' }, { display_name: collection.display_name })
        : t({ defaultMessage: 'Who sees {display_name} was saved.' }, { display_name: collection.display_name }),
    )
  }

  async function showBusy(next: boolean) {
    const saving = busyTimes.mutateAsync(next)
    if (!(await wentThrough(saving))) return
    onChange(await saving)
    toast.success(
      next
        ? t({ defaultMessage: 'Others in your organisation can see when you’re busy again.' })
        : t({ defaultMessage: 'Others in your organisation no longer see when you’re busy.' }),
    )
  }

  async function mailInvitations(next: boolean) {
    const saving = invitationMail.mutateAsync(next)
    if (!(await wentThrough(saving))) return
    onChange(await saving)
    toast.success(
      next
        ? t({ defaultMessage: 'You’ll get a message again when an invitation reaches your calendar.' })
        : t({ defaultMessage: 'Invitations now only appear in your calendar, without a message.' }),
    )
  }

  async function leave(item: ReceivedCollection) {
    const yes = await confirm({
      title: t({ defaultMessage: 'Remove {display_name} from your list?' }, { display_name: item.display_name }),
      description:
        item.kind === 'addressbook'
          ? t({ defaultMessage: 'The address book disappears from your programs. It stays with {owner_address}, who can share it with you again.' }, { owner_address: item.owner_address })
          : t({ defaultMessage: 'The calendar disappears from your programs. It stays with {owner_address}, who can share it with you again.' }, { owner_address: item.owner_address }),
      confirmLabel: t({ defaultMessage: 'Remove from list' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    if (await wentThrough(removeReceived.mutateAsync(item))) {
      toast.success(t({ defaultMessage: '{display_name} was removed from your list.' }, { display_name: item.display_name }))
    }
  }

  const calendars = data?.collections.filter((c) => c.kind === 'calendar') ?? []
  const books = data?.collections.filter((c) => c.kind === 'addressbook') ?? []
  const receivedItems = received.data ?? []

  return (
    <Section
      title={t({ defaultMessage: 'Calendars and contacts' })}
      description={t({ defaultMessage: 'Your calendars and address books stay in sync on your phones and computers. Add this account in a calendar or contacts program with these settings.' })}
    >
      <dl className="account-client">
        {rows.map((row) => (
          <div key={row.label}>
            <dt>{row.label}</dt>
            <dd>
              {row.copy ? <code>{row.value}</code> : <span>{row.value}</span>}
              {row.copy ? (
                <Button className="copy-button" onClick={() => copyText(row.value)}>
                  {t({ defaultMessage: 'Copy' })}<span className="visually-hidden"> {inSentence(row.label)}</span>
                </Button>
              ) : null}
            </dd>
          </div>
        ))}
      </dl>
      <p className="muted account-calendars-note">
        {t({ defaultMessage: 'On an iPhone, iPad or Mac, the setup for Apple devices above adds calendars and contacts as well. Most other programs only need your e-mail address and password and find the rest by themselves.' })}
      </p>
      <Field className="account-choice account-busy-times">
        <Switch
          checked={freeBusyShown}
          disabled={busyTimes.isPending}
          onCheckedChange={(next) => void showBusy(next === true)}
        >
          <SwitchThumb />
        </Switch>
        <div className="choice-text">
          <FieldLabel>{t({ defaultMessage: 'Others in my organisation can see when I’m busy' })}</FieldLabel>
          <FieldDescription>
            {t({ defaultMessage: 'When they invite you, their calendar program shows the times you’re busy, never what you’re doing. Turn it off to keep even the times to yourself.' })}
          </FieldDescription>
        </div>
      </Field>
      <Field className="account-choice account-invitation-mail">
        <Switch
          checked={notifyInvitations}
          disabled={invitationMail.isPending}
          onCheckedChange={(next) => void mailInvitations(next === true)}
        >
          <SwitchThumb />
        </Switch>
        <div className="choice-text">
          <FieldLabel>{t({ defaultMessage: 'Tell me by mail about invitations from my organisation' })}</FieldLabel>
          <FieldDescription>
            {t({ defaultMessage: 'Invitations, changes and cancellations from people in your organisation go straight into your calendar. This sends you a short message as well, so you notice them.' })}
          </FieldDescription>
        </div>
      </Field>
      <input
        ref={fileInput}
        type="file"
        hidden
        aria-hidden="true"
        tabIndex={-1}
        onChange={(event) => {
          const file = event.target.files?.[0]
          if (file) void upload(file)
        }}
      />
      {error ? <p className="notice">{error}</p> : null}
      {data ? (
        <div className="account-collections">
          <CollectionList
            title={t({ defaultMessage: 'Calendars' })}
            items={calendars}
            busy={busy}
            onImport={choose}
            onShare={(collection) => setSharing({ open: true, collection })}
          />
          <CollectionList
            title={t({ defaultMessage: 'Address books' })}
            items={books}
            busy={busy}
            onImport={choose}
            onShare={(collection) => setSharing({ open: true, collection })}
          />
          <ReceivedList items={receivedItems} onRemove={leave} />
        </div>
      ) : error ? null : (
        <p className="muted">{t({ defaultMessage: 'Loading your calendars and address books…' })}</p>
      )}
      <CollectionShareDialog
        open={sharing.open}
        own={address}
        collection={sharing.collection}
        people={people.data ?? []}
        onOpenChange={(open) => setSharing((current) => ({ ...current, open }))}
        onSubmit={share}
      />
    </Section>
  )
}

function CollectionList({
  title,
  items,
  busy,
  onImport,
  onShare,
}: {
  title: string
  items: Collection[]
  busy: string | null
  onImport: (collection: Collection) => void
  onShare: (collection: Collection) => void
}) {
  if (items.length === 0) return null
  return (
    <div className="account-collection-group">
      <h4 className="account-collection-title">{title}</h4>
      <ul aria-label={title}>
        {items.map((c) => {
          const key = c.kind + '/' + c.name
          const importing = busy === key
          const inactive = c.shares.some((share) => !share.active)
          return (
            <li className="account-app" key={key}>
              <div className="account-app-main">
                <strong className="account-collection-name">
                  {c.color ? <span className="account-swatch" style={{ background: c.color.slice(0, 7) }} aria-hidden="true" /> : null}
                  {c.display_name}
                </strong>
                <span className="muted">
                  {entriesText(c)} · {sharedWithText(c.shares)}
                </span>
                {inactive ? <StatusBadge tone="warning">{t({ defaultMessage: 'Some sharing not in effect' })}</StatusBadge> : null}
              </div>
              <div className="account-collection-actions">
                <Button disabled={busy !== null} onClick={() => onShare(c)}>
                  {t({ defaultMessage: 'Share' })}<span className="visually-hidden"> {c.display_name}</span>
                </Button>
                <Button disabled={busy !== null} onClick={() => onImport(c)}>
                  {importing ? t({ defaultMessage: 'Importing…' }) : t({ defaultMessage: 'Import file' })}
                  <span className="visually-hidden"> into {c.display_name}</span>
                </Button>
                <Button className="account-download" render={<a href={exportURL(c)} download />}>
                  {t({ defaultMessage: 'Download' })}<span className="visually-hidden"> {c.display_name}</span>
                </Button>
              </div>
            </li>
          )
        })}
      </ul>
    </div>
  )
}

function ReceivedList({
  items,
  onRemove,
}: {
  items: ReceivedCollection[]
  onRemove: (item: ReceivedCollection) => Promise<void>
}) {
  if (items.length === 0) return null
  const title = t({ defaultMessage: 'Shared with you' })
  return (
    <div className="account-collection-group">
      <h4 className="account-collection-title">{title}</h4>
      <ul aria-label={title}>
        {items.map((item) => (
          <li className="account-app" key={item.id}>
            <div className="account-app-main">
              <strong className="account-collection-name">
                {item.color ? <span className="account-swatch" style={{ background: item.color.slice(0, 7) }} aria-hidden="true" /> : null}
                {item.display_name}
              </strong>
              <span className="muted">
                {receivedFromText(item)} · {accessLabel(item.access)}
              </span>
            </div>
            <div className="account-collection-actions">
              {item.from_group ? (
                <span className="muted">{t({ defaultMessage: 'Shared with a forwarding address you are in' })}</span>
              ) : (
                <Button data-variant="destructive" pendingAnnouncement={t({ defaultMessage: 'Removing' })} onClick={() => onRemove(item)}>
                  {t({ defaultMessage: 'Remove from my list' })}<span className="visually-hidden"> {item.display_name}</span>
                </Button>
              )}
            </div>
          </li>
        ))}
      </ul>
    </div>
  )
}

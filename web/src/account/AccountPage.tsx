import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldLabel } from '@ui-sdk/react/field'
import { Meter, MeterIndicator, MeterTrack } from '@ui-sdk/react/meter'
import { Switch, SwitchThumb } from '@ui-sdk/react/switch'
import { toast } from '@ui-sdk/react/toast'
import { lazy, Suspense, useEffect, useState, type MouseEvent, type ReactNode } from 'react'
import { BrandMark } from '../app/Brand.tsx'
import { formatDateTime } from '../shared/format/index.ts'
import { useMutation, wentThrough } from '../shared/query/index.ts'
import { rightsText, withGrant, withoutGrant } from '../shared/sharing/index.ts'
import { copyText, LoadingState, scrollToSection, Section, SectionLevel, StatusBadge } from '../shared/ui/index.ts'
import { AccountFilters } from './AccountFilters.tsx'
import { AIProgramsSection } from './AIProgramsSection.tsx'
import {
  ChangePasswordDialog,
  CreateAppPasswordDialog,
  NewAppPasswordDialog,
  ShareDialog,
  type CreatedAppPassword,
  type PasswordChange,
} from './AccountDialogs.tsx'
import { CalendarsSection } from './CalendarsSection.tsx'
import { DisplayName } from './DisplayName.tsx'
import { FilterRulePage } from './FilterRulePage.tsx'
import { TwoFactorPage, TwoFactorSection } from './TwoFactorPage.tsx'
import { groupInAddress, navigate, revealGroup, useAccountRoute } from './router.ts'
import { managedMailboxes } from './filters.ts'
import {
  accountErrorMessage,
  APPLE_SETUP_URL,
  changePassword,
  createAppPassword,
  isSessionEnded,
  loadMe,
  revokeAppPassword,
  setAppPasswordsOnly,
  setDelegations,
  setDisplayName,
  setMailLanguage,
  signOut,
  type AppPassword,
  type Delegate,
  type Me,
} from './api.ts'
import {
  accessKindText,
  appPasswordUse,
  clientRows,
  folderText,
  messagesText,
  passwordChangedNotice,
  storageNotice,
  usageShare,
  usageText,
} from './rules.ts'
import { LanguageSwitch, inSentence, t, useKeepLanguage } from '../shared/i18n/index.ts'

type Dialog = 'password' | 'app' | null

// The mail program loads only when it is opened.
const MailApp = lazy(() => import('./mail/MailApp.tsx').then((m) => ({ default: m.MailApp })))
const CalendarApp = lazy(() => import('./calendar/CalendarApp.tsx').then((m) => ({ default: m.CalendarApp })))
const TasksApp = lazy(() => import('./tasks/TasksApp.tsx').then((m) => ({ default: m.TasksApp })))
const NotesApp = lazy(() => import('./notes/NotesApp.tsx').then((m) => ({ default: m.NotesApp })))
const ContactsApp = lazy(() => import('./contacts/ContactsApp.tsx').then((m) => ({ default: m.ContactsApp })))

// A link between the mail program and the account page, without loading the page again.
function areaLink(href: string) {
  return (event: MouseEvent) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(href)
  }
}

const accountGroups = () => [
  { id: 'account-mail', label: t({ defaultMessage: 'Mail' }) },
  { id: 'account-sign-in', label: t({ defaultMessage: 'Sign-in and devices' }) },
  { id: 'account-sharing', label: t({ defaultMessage: 'Sharing' }) },
  { id: 'account-rules', label: t({ defaultMessage: 'Rules' }) },
]

function Group({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  const titleId = `${id}-title`
  return (
    <section id={id} className="account-group" aria-labelledby={titleId}>
      <h2 id={titleId} className="account-group-title" tabIndex={-1}>
        {title}
      </h2>
      <SectionLevel level={3}>{children}</SectionLevel>
    </section>
  )
}

// The toast for a failed request, unless the session ended (the sign-in screen takes over then).
const failureText = (error: unknown) => (isSessionEnded(error) ? null : accountErrorMessage(error))

function failed(error: unknown) {
  const text = failureText(error)
  if (text !== null) toast.error(text)
}

export function AccountPage({
  host,
  me,
  onChange,
  onSignedOut,
}: {
  host: string
  me: Me
  onChange: (me: Me) => void
  onSignedOut: () => void
}) {
  const [dialog, setDialog] = useState<Dialog>(null)
  const [created, setCreated] = useState<CreatedAppPassword | null>(null)
  const [switching, setSwitching] = useState(false)
  const [signingOut, setSigningOut] = useState(false)
  const [sharing, setSharing] = useState<{ open: boolean; existing: Delegate | null }>({ open: false, existing: null })
  const saveDisplayName = useMutation({ mutationFn: setDisplayName })
  // The language chosen here is the one of the mails the mail service writes to the person.
  useKeepLanguage(me.language, setMailLanguage)
  // Sends the current and the new password: not kept after the answer.
  const newPassword = useMutation({
    mutationFn: ({ current, password, revokeAppPasswords }: PasswordChange) =>
      changePassword(current, password, revokeAppPasswords),
    gcTime: 0,
  })
  // The answer holds the new app password: shown from state, not kept here.
  const newAppPassword = useMutation({ mutationFn: createAppPassword, gcTime: 0 })
  const revokeApp = useMutation({ mutationFn: revokeAppPassword, meta: { errorToast: failureText } })
  const onlyAppPasswords = useMutation({ mutationFn: setAppPasswordsOnly, meta: { errorToast: failureText } })
  const saveDelegations = useMutation({ mutationFn: setDelegations })
  // Stopping to share comes from a confirmation, not the form, so its failure is a toast.
  const stopSharing = useMutation({ mutationFn: setDelegations, meta: { errorToast: failureText } })
  // Signing out changes nothing shown: the page goes back to signing in and forgets the loaded data.
  const endSession = useMutation({ mutationFn: signOut, meta: { changesNoData: true } })
  const share = usageShare(me)
  const storage = storageNotice(me)
  const route = useAccountRoute()
  const onAccount = route.view === 'account'
  const inMail = route.view === 'mail' || route.view === 'compose'
  const inContacts = route.view === 'contacts'
  const inCalendar = route.view === 'calendar'
  const inTasks = route.view === 'tasks'
  const inNotes = route.view === 'notes'
  const inApp = inMail || inContacts || inCalendar || inTasks || inNotes

  // A page of its own starts at the top; the account page shows the group named in the address
  // ("/#account-rules"), or, back from a rule's page, the list of rules.
  useEffect(() => {
    if (!onAccount) {
      window.scrollTo(0, 0)
      return
    }
    revealGroup(groupInAddress())
  }, [onAccount, route])
  const close = (open: boolean) => {
    if (!open) setDialog(null)
  }

  async function saveName(name: string) {
    onChange(await saveDisplayName.mutateAsync(name))
    toast.success(name ? `Your name is now “${name}”.` : t({ defaultMessage: 'Your mail is now sent without a name.' }))
  }

  async function savePassword(change: PasswordChange) {
    const { warning, ...next } = await newPassword.mutateAsync(change)
    onChange(next)
    setDialog(null)
    const notice = passwordChangedNotice(change.revokeAppPasswords, warning)
    if (notice.kind === 'warning') toast.warning(notice.text)
    else toast.success(notice.text)
  }

  async function addAppPassword(name: string) {
    const result = await newAppPassword.mutateAsync(name)
    setDialog(null)
    setCreated({ address: me.address, name: result.app_password.name, password: result.password })
    try {
      onChange(await loadMe())
    } catch (error) {
      failed(error)
    }
  }

  async function revoke(app: AppPassword) {
    const last = me.app_passwords_only && me.app_passwords.length === 1
    const yes = await confirm({
      title: t({ defaultMessage: 'Delete the app password “{name}”?' }, { name: app.name }),
      description: last
        ? t({
            defaultMessage:
              "Mail programs using it are signed out at once and can't sign in with it again. It is your last one: until you create a new one, no mail program can sign in to your mailbox.",
          })
        : t({ defaultMessage: "Mail programs using it are signed out at once and can't sign in with it again." }),
      confirmLabel: t({ defaultMessage: 'Delete app password' }),
      cancelLabel: t({ defaultMessage: 'Keep it' }),
    })
    if (!yes) return
    if (!(await wentThrough(revokeApp.mutateAsync(app.id)))) return
    toast.success(t({ defaultMessage: 'The app password “{name}” was deleted.' }, { name: app.name }))
    try {
      onChange(await loadMe())
    } catch (error) {
      failed(error)
    }
  }

  async function setOnly(next: boolean) {
    if (next) {
      const yes = await confirm({
        title: t({ defaultMessage: 'Allow only app passwords in mail programs?' }),
        description:
          me.app_passwords.length === 0
            ? t({ defaultMessage: 'You have no app passwords yet. Every mail program and phone signed in with your mailbox password stops working until you create an app password and enter it there. This page keeps working with your mailbox password.' })
            : t({ defaultMessage: 'Mail programs and phones signed in with your mailbox password stop working until you enter one of your app passwords there. This page keeps working with your mailbox password.' }),
        confirmLabel: t({ defaultMessage: 'Allow only app passwords' }),
        cancelLabel: t({ defaultMessage: 'Cancel' }),
      })
      if (!yes) return
    }
    setSwitching(true)
    const saving = onlyAppPasswords.mutateAsync(next)
    if (await wentThrough(saving)) {
      onChange(await saving)
      toast.success(
        next
          ? t({ defaultMessage: 'Mail programs now sign in with app passwords only.' })
          : t({ defaultMessage: 'Mail programs can sign in with your mailbox password again.' }),
      )
    }
    setSwitching(false)
  }

  // The server takes the whole list each time.
  async function saveShare(address: string, rights: string[]) {
    const changing = sharing.existing !== null
    onChange(await saveDelegations.mutateAsync(withGrant(me.shared_with, address, rights)))
    setSharing((current) => ({ ...current, open: false }))
    toast.success(changing ? t({ defaultMessage: 'What {address} may do was changed.' }, { address }) : t({ defaultMessage: 'Your mailbox is now shared with {address}.' }, { address }))
  }

  async function unshare(person: Delegate) {
    const yes = await confirm({
      title: t({ defaultMessage: 'Stop sharing with {address}?' }, { address: person.address }),
      description: t({ defaultMessage: '{address} can no longer use your mailbox. It disappears from their mail program.' }, { address: person.address }),
      confirmLabel: t({ defaultMessage: 'Stop sharing' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    const saving = stopSharing.mutateAsync(withoutGrant(me.shared_with, person.address))
    if (!(await wentThrough(saving))) return
    onChange(await saving)
    toast.success(t({ defaultMessage: 'Your mailbox is no longer shared with {address}.' }, { address: person.address }))
  }

  async function leave() {
    setSigningOut(true)
    try {
      await endSession.mutateAsync()
    } catch {
      // Signed out on this device either way: the cookie is gone or the session ended.
    }
    onSignedOut()
  }

  return (
    <div className="account">
      <header className="account-top">
        <span className="brand">
          <BrandMark />
          {host}
        </span>
        <nav className="mail-nav" aria-label={t({ defaultMessage: 'Mailbox' })}>
          <Button render={<a href="/mail" onClick={areaLink('/mail')} aria-current={inMail ? 'page' : undefined} />}>
            {t({ defaultMessage: 'Mail' })}
          </Button>
          <Button render={<a href="/calendar" onClick={areaLink('/calendar')} aria-current={inCalendar ? 'page' : undefined} />}>
            {t({ defaultMessage: 'Calendar' })}
          </Button>
          <Button render={<a href="/contacts" onClick={areaLink('/contacts')} aria-current={inContacts ? 'page' : undefined} />}>
            {t({ defaultMessage: 'Contacts' })}
          </Button>
          <Button render={<a href="/tasks" onClick={areaLink('/tasks')} aria-current={inTasks ? 'page' : undefined} />}>
            {t({ defaultMessage: 'Tasks' })}
          </Button>
          <Button render={<a href="/notes" onClick={areaLink('/notes')} aria-current={inNotes ? 'page' : undefined} />}>
            {t({ defaultMessage: 'Notes' })}
          </Button>
          <Button render={<a href="/" onClick={areaLink('/')} aria-current={inApp ? undefined : 'page'} />}>
            {t({ defaultMessage: 'Account' })}
          </Button>
        </nav>
        <div className="account-top-actions">
          <LanguageSwitch />
          <Button onClick={leave} disabled={signingOut}>
            {signingOut ? t({ defaultMessage: 'Signing out…' }) : t({ defaultMessage: 'Sign out' })}
          </Button>
        </div>
      </header>
      <main className={inApp ? 'mail-main' : 'account-main'}>
        {route.view === 'mail' || route.view === 'compose' ? (
          <Suspense fallback={<LoadingState />}>
            <MailApp route={route} me={me} />
          </Suspense>
        ) : route.view === 'calendar' ? (
          <Suspense fallback={<LoadingState />}>
            <CalendarApp route={route} me={me} />
          </Suspense>
        ) : route.view === 'tasks' ? (
          <Suspense fallback={<LoadingState />}>
            <TasksApp route={route} />
          </Suspense>
        ) : route.view === 'notes' ? (
          <Suspense fallback={<LoadingState />}>
            <NotesApp route={route} me={me} />
          </Suspense>
        ) : route.view === 'contacts' ? (
          <Suspense fallback={<LoadingState />}>
            <ContactsApp route={route} />
          </Suspense>
        ) : route.view === 'rule' ? (
          <FilterRulePage key={`${route.mailbox ?? ''}/${route.index ?? 'new'}`} index={route.index} mailbox={route.mailbox} />
        ) : route.view === 'two-factor' ? (
          <TwoFactorPage />
        ) : (
        <>
        <header className="page-header">
          <div className="page-header-row">
            <div className="page-header-text">
              <h1 className="account-address">{me.address}</h1>
              <dl className="account-summary">
                <div>
                  <dt>{t({ defaultMessage: 'Name' })}</dt>
                  <dd>
                    <DisplayName current={me.display_name} onSubmit={saveName} />
                  </dd>
                </div>
                <div>
                  <dt>{t({ defaultMessage: 'Storage' })}</dt>
                  <dd className="account-usage">
                    {share !== null ? (
                      <Meter value={Math.round(share * 100)} aria-label={t({ defaultMessage: 'Storage used' })}>
                        <MeterTrack>
                          <MeterIndicator />
                        </MeterTrack>
                      </Meter>
                    ) : null}
                    <span>{usageText(me)}</span>
                    <span className="muted">{messagesText(me.messages)}</span>
                  </dd>
                </div>
              </dl>
            </div>
          </div>
          {storage ? (
            <p className="notice account-notice account-storage-notice" role="status">
              {storage}
            </p>
          ) : null}
        </header>

        <nav className="account-nav" aria-label={t({ defaultMessage: 'On this page' })}>
          {accountGroups().map((group) => (
            <a
              key={group.id}
              href={`#${group.id}`}
              onClick={(event) => {
                event.preventDefault()
                scrollToSection(group.id)
                // Keyboard and screen reader users continue from the group, not from the link.
                document.getElementById(`${group.id}-title`)?.focus({ preventScroll: true })
              }}
            >
              {group.label}
            </a>
          ))}
        </nav>

        <Group id="account-mail" title={t({ defaultMessage: 'Mail' })}>
        <Section
          title={t({ defaultMessage: 'Settings for mail programs' })}
          description={t({ defaultMessage: 'Enter these in a mail program or on a phone to read and send your mail.' })}
        >
          <dl className="account-client">
            {clientRows(me.client, me.address, me.app_passwords_only).map((row) => (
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
          <div className="account-apple">
            <p className="muted">
              {t({ defaultMessage: 'On an iPhone, iPad or Mac, download the setup and open it; it asks for the password when you install it.' })}
              {me.client.dav_url ? ' ' + t({ defaultMessage: 'It sets up your calendars and contacts too.' }) : ''}
            </p>
            <Button className="account-download" render={<a href={APPLE_SETUP_URL} download />}>
              {t({ defaultMessage: 'Download setup for Apple devices' })}
            </Button>
          </div>
        </Section>

        <CalendarsSection
          client={me.client}
          address={me.address}
          appPasswordsOnly={me.app_passwords_only}
          freeBusyShown={me.free_busy_shown}
          notifyInvitations={me.notify_invitations}
          onChange={onChange}
        />
        </Group>

        <Group id="account-sign-in" title={t({ defaultMessage: 'Sign-in and devices' })}>
        <Section
          title={t({ defaultMessage: 'Password' })}
          description={t({ defaultMessage: "The password you sign in with here and, unless you allow only app passwords, in mail programs. Choose one you don't use anywhere else." })}
        >
          <div className="record-actions">
            <Button onClick={() => setDialog('password')}>{t({ defaultMessage: 'Change password' })}</Button>
          </div>
        </Section>

        <TwoFactorSection />

        <Section
          title={t({ defaultMessage: 'App passwords' })}
          description={t({ defaultMessage: 'A password of its own for each phone or mail program. A lost device is locked out by revoking its app password, without changing the others or your mailbox password.' })}
        >
          <div className="account-apps">
            {me.app_passwords_available ? null : (
              <p className="notice">{t({ defaultMessage: "App passwords can't be created on this server yet. Ask the people who manage it." })}</p>
            )}
            <Field className="account-choice">
              <Switch
                checked={me.app_passwords_only}
                disabled={switching}
                onCheckedChange={(next) => void setOnly(next === true)}
              >
                <SwitchThumb />
              </Switch>
              <div className="choice-text">
                <FieldLabel>{t({ defaultMessage: 'Only allow mail programs with app passwords' })}</FieldLabel>
                <FieldDescription>
                  {t({ defaultMessage: "Your mailbox password then no longer works in mail programs and on phones, only here. Someone who learns it can't read your mail in a mail program." })}
                </FieldDescription>
              </div>
            </Field>
            {me.app_passwords.length === 0 ? (
              <p className="muted account-empty">
                {t({ defaultMessage: 'No app passwords yet. Create one for each phone or mail program, so you can sign out one device on its own.' })}
              </p>
            ) : (
              <ul aria-label={t({ defaultMessage: 'Your app passwords' })}>
                {me.app_passwords.map((app) => (
                  <li className="account-app" key={app.id}>
                    <div className="account-app-main">
                      <strong>{app.name}</strong>
                      <ul className="record-facts">
                        <li>{t({ defaultMessage: 'Created {when}' }, { when: formatDateTime(app.created_at) })}</li>
                        <li>{appPasswordUse(app, me.uses_known_days, formatDateTime)}</li>
                      </ul>
                    </div>
                    <Button data-variant="destructive" pendingAnnouncement={t({ defaultMessage: 'Deleting' })} onClick={() => revoke(app)}>
                      {t({ defaultMessage: 'Delete' })}<span className="visually-hidden"> {app.name}</span>
                    </Button>
                  </li>
                ))}
              </ul>
            )}
            {me.app_passwords_available ? (
              <div className="record-actions">
                <Button onClick={() => setDialog('app')}>{t({ defaultMessage: 'Add app password' })}</Button>
              </div>
            ) : null}
          </div>
        </Section>

        <AIProgramsSection
          ai={me.ai_programs}
          onCreateAppPassword={me.app_passwords_available ? () => setDialog('app') : undefined}
        />
        </Group>

        <Group id="account-sharing" title={t({ defaultMessage: 'Sharing' })}>
        <Section
          title={t({ defaultMessage: 'Your mailbox is shared with' })}
          description={t({ defaultMessage: 'People of your organisation who may use your mailbox with their own sign-in, for example an assistant. It shows up in their mail program next to their own.' })}
          actions={
            me.shared_with.length > 0 ? (
              <Button onClick={() => setSharing({ open: true, existing: null })}>{t({ defaultMessage: 'Share with someone' })}</Button>
            ) : null
          }
        >
          {me.shared_with.length === 0 ? (
            <div className="account-sharing-empty">
              <p className="muted account-empty">{t({ defaultMessage: 'Nobody. Only you can use your mailbox.' })}</p>
              <div className="record-actions">
                <Button onClick={() => setSharing({ open: true, existing: null })}>{t({ defaultMessage: 'Share with someone' })}</Button>
              </div>
            </div>
          ) : (
            <ul className="access-list" aria-label={t({ defaultMessage: 'People your mailbox is shared with' })}>
              {me.shared_with.map((person) => (
                <li className="access-item" key={person.address}>
                  <div className="access-item-main">
                    <strong>{person.address}</strong>
                    <ul className="record-facts">
                      {person.display_name ? <li>{person.display_name}</li> : null}
                      <li>{rightsText(person.rights)}</li>
                    </ul>
                  </div>
                  <div className="record-actions">
                    <Button onClick={() => setSharing({ open: true, existing: person })}>
                      {t({ defaultMessage: 'Change' })}<span className="visually-hidden"> {t({ defaultMessage: 'what {address} may do' }, { address: person.address })}</span>
                    </Button>
                    <Button data-variant="destructive" pendingAnnouncement={t({ defaultMessage: 'Removing' })} onClick={() => unshare(person)}>
                      {t({ defaultMessage: 'Remove' })}<span className="visually-hidden"> {person.address}</span>
                    </Button>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </Section>

        <Section
          title={t({ defaultMessage: 'You have access to' })}
          description={t({ defaultMessage: 'Other mailboxes you may use with your own sign-in, besides your own.' })}
        >
          {me.access.length === 0 ? (
            <p className="muted account-empty">
              {t({ defaultMessage: 'No other mailboxes. The people who manage your mail can give you access to a shared mailbox, and others can share their mailbox with you.' })}
            </p>
          ) : (
            <ul className="access-list" aria-label={t({ defaultMessage: 'Mailboxes you have access to' })}>
              {me.access.map((access) => (
                <li className="access-item" key={access.address}>
                  <div className="access-item-main">
                    <strong>
                      {access.address}
                      {access.shared ? <StatusBadge tone="neutral">{t({ defaultMessage: 'Shared' })}</StatusBadge> : null}
                    </strong>
                    <ul className="record-facts">
                      {access.display_name ? <li>{access.display_name}</li> : null}
                      <li>{accessKindText(access)}</li>
                      <li>{rightsText(access.rights)}</li>
                    </ul>
                    <p className="muted account-folder">{folderText(access)}</p>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </Section>
        </Group>

        <Group id="account-rules" title={t({ defaultMessage: 'Rules' })}>
          <AccountFilters managed={managedMailboxes(me.access)} />
        </Group>

        <footer className="account-footer muted">{t({ defaultMessage: 'The people who manage this server can reset your password.' })}</footer>
        </>
        )}
      </main>

      <ChangePasswordDialog
        open={dialog === 'password'}
        hasAppPasswords={me.app_passwords.length > 0}
        onOpenChange={close}
        onSubmit={savePassword}
      />
      <CreateAppPasswordDialog open={dialog === 'app'} onOpenChange={close} onSubmit={addAppPassword} />
      <NewAppPasswordDialog created={created} onClose={() => setCreated(null)} />
      <ShareDialog
        open={sharing.open}
        own={me.address}
        existing={sharing.existing}
        onOpenChange={(open) => setSharing((current) => ({ ...current, open }))}
        onSubmit={saveShare}
      />
    </div>
  )
}

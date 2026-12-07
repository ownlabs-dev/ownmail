import { Button } from '@ui-sdk/react/button'
import { Meter, MeterIndicator, MeterTrack } from '@ui-sdk/react/meter'
import { toast } from '@ui-sdk/react/toast'
import { useState } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { AREA } from '../../shared/areas/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { useMutation, useQuery } from '../../shared/query/index.ts'
import { hrefFor, navigate, navigateTo } from '../../shared/routing/index.ts'
import {
  ArrowLeftIcon,
  EmptyState,
  ErrorState,
  LoadingState,
  PageHeader,
  RowActions,
  Section,
  StatusBadge,
  type MoreAction,
} from '../../shared/ui/index.ts'
import { mayUseAI } from './aiAccess.ts'
import { appleProfileHref, getMailDomain, listMailboxes, updateMailbox } from './api.ts'
import { BookingSection } from './BookingSection.tsx'
import { InlineText } from './InlineText.tsx'
import { LearnedSection } from './LearnedSection.tsx'
import { connectHref, importHref } from './links.ts'
import { MailboxAISwitch } from './MailboxAISwitch.tsx'
import { MailboxAppPasswords } from './MailboxAppPasswords.tsx'
import { MailboxBackupSwitch } from './MailboxBackupSwitch.tsx'
import { saved, useMailboxActions, type MailboxActions } from './mailboxActions.tsx'
import { MailboxImports } from './MailboxImports.tsx'
import { MailboxRestore } from './MailboxRestore.tsx'
import { MailboxRulesPanel } from './MailboxRulesPanel.tsx'
import { PersonalAccessPanel, SharedAccessPanel } from './MailboxSharing.tsx'
import { mailKeys } from './queries.ts'
import { RestoreDialog } from './RestoreDialog.tsx'
import {
  accessFacts,
  bookingFacts,
  DISPLAY_NAME_MAX,
  sendLimitsText,
  showsBackupSwitch,
  fullness,
  fullnessText,
  usageShare,
  usageText,
  validateDisplayName,
  displayNameHint,
} from './rules.ts'
import type { MailDomain, Mailbox } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

// The display name, changed where it is shown.
function DisplayName({ mailbox }: { mailbox: Mailbox }) {
  const [editing, setEditing] = useState(false)
  const changeMailbox = useMutation({ mutationFn: (name: string) => updateMailbox(mailbox.id, { display_name: name }) })

  async function save(name: string) {
    if (name !== mailbox.display_name) {
      await saved(
        () => changeMailbox.mutateAsync(name),
        name ? t({ defaultMessage: '{address} now sends as “{name}”.' }, { address: mailbox.address, name }) : t({ defaultMessage: '{address} no longer shows a display name.' }, { address: mailbox.address }),
      )
    }
    setEditing(false)
  }

  return (
    <InlineText
      label={t({ defaultMessage: 'Display name' })}
      value={mailbox.display_name}
      empty={t({ defaultMessage: 'None, mail shows only the address' })}
      subject={t({ defaultMessage: 'the display name of {address}' }, { address: mailbox.address })}
      editing={editing}
      onEditingChange={setEditing}
      maxLength={DISPLAY_NAME_MAX}
      description={t({ defaultMessage: '{hint} Leave it empty to show only the address. Mail programs that set their own name keep using theirs.' }, { hint: displayNameHint() })}
      validate={validateDisplayName}
      onSave={save}
    />
  )
}

function Overview({ mailbox, actions }: { mailbox: Mailbox; actions: MailboxActions }) {
  const share = usageShare(mailbox)
  const full = fullness(mailbox)
  const blocked = mailbox.usage?.blocked ?? false
  const personal = mailbox.kind === 'personal'
  const twoFactor = mailbox.usage?.two_factor ?? false
  const more: MoreAction[] = [
    { id: 'limits', label: t({ defaultMessage: 'Limits' }), onSelect: () => actions.limits(mailbox) },
    ...(personal ? [] : [{ id: 'kind-personal', label: t({ defaultMessage: 'Make personal' }), onSelect: () => actions.makePersonal(mailbox) }]),
    ...(mailbox.kind !== 'shared' ? [{ id: 'kind-shared', label: t({ defaultMessage: 'Make shared' }), onSelect: () => actions.makeShared(mailbox) }] : []),
    ...(actions.offerResource && mailbox.kind !== 'resource'
      ? [{ id: 'kind-resource', label: t({ defaultMessage: 'Make a room or equipment' }), onSelect: () => actions.makeResource(mailbox) }]
      : []),
    { id: 'delete', label: t({ defaultMessage: 'Delete mailbox' }), destructive: true, onSelect: () => actions.remove(mailbox) },
  ]
  const facts = [
    sendLimitsText(mailbox),
    ...(personal && mailbox.app_passwords_only ? [t({ defaultMessage: 'Mail programs sign in with app passwords only' })] : []),
    ...(personal && twoFactor ? [t({ defaultMessage: 'Its mailbox page asks for a code from an app after the password' })] : []),
    ...bookingFacts(mailbox),
    ...accessFacts(mailbox),
  ]
  return (
    <Section
      title={t({ defaultMessage: 'Overview' })}
      actions={
        <RowActions subject={mailbox.address} more={more}>
          {blocked && actions.wholeServer ? (
            <Button pendingAnnouncement={t({ defaultMessage: 'Allowing' })} onClick={() => actions.unblock(mailbox)}>
              {t({ defaultMessage: 'Allow sending' })}
            </Button>
          ) : null}
          {personal && twoFactor ? (
            <Button pendingAnnouncement={t({ defaultMessage: 'Turning off' })} onClick={() => actions.turnOffTwoFactor(mailbox)}>
              {t({ defaultMessage: 'Turn off two-factor sign-in' })}
            </Button>
          ) : null}
          {personal ? <Button onClick={() => actions.setPassword(mailbox)}>{t({ defaultMessage: 'Set password' })}</Button> : null}
        </RowActions>
      }
    >
      <div className="mailbox-overview">
        {full ? (
          <p className="notice mail-blocked">
            {full === 'full'
              ? t({ defaultMessage: 'This mailbox is full: new mail to it is refused and goes back to the sender until mail is deleted or it gets more storage.' })
              : t({ defaultMessage: 'This mailbox is nearly full: once it is full, new mail to it is refused and goes back to the sender. It gets one mail telling it so.' })}
          </p>
        ) : null}
        {blocked ? (
          <p className="notice mail-blocked">
            {mailbox.usage?.blocked_reason ||
              t({
                defaultMessage: 'The mail server stopped this mailbox from sending.',
              })}
            {actions.wholeServer
              ? null
              : ' ' +
                t({
                  defaultMessage: 'An administrator of the whole server can let it send again.',
                })}
          </p>
        ) : null}
        <div className="mail-usage">
          {share !== null ? (
            <Meter value={Math.round(share * 100)} aria-label={t({ defaultMessage: 'Storage used by {address}' }, { address: mailbox.address })}>
              <MeterTrack>
                <MeterIndicator />
              </MeterTrack>
            </Meter>
          ) : null}
          <span>{usageText(mailbox)}</span>
          {mailbox.usage ? (
            <span className="muted">
              ·{' '}
              {t(
                {
                  defaultMessage: '{count, plural, one {# message} other {# messages}}',
                },
                { count: mailbox.usage.messages },
              )}
            </span>
          ) : null}
        </div>
        <ul className="record-facts">
          {facts.map((fact) => (
            <li key={fact}>{fact}</li>
          ))}
        </ul>
        <DisplayName mailbox={mailbox} />
      </div>
    </Section>
  )
}

function DevicesSection({ mailbox, actions }: { mailbox: Mailbox; actions: MailboxActions }) {
  return (
    <Section
      title={t({ defaultMessage: 'Devices and mail programs' })}
      description={t({ defaultMessage: 'Read and send the mail of this mailbox on a phone or in a mail program.' })}
      actions={
        <>
          <Button render={<a href={appleProfileHref(mailbox.id)} download />}>{t({ defaultMessage: 'Download setup for Apple devices' })}</Button>
          <Button data-variant="solid" render={<a href={connectHref(mailbox)} />}>
            {t({ defaultMessage: 'Connect a device' })}
          </Button>
        </>
      }
    >
      <h3 className="mailbox-subhead">{t({ defaultMessage: 'App passwords' })}</h3>
      <MailboxAppPasswords mailbox={mailbox} onCreate={actions.addAppPassword} />
    </Section>
  )
}

function MovingSection({ mailbox, actions, onSettled }: { mailbox: Mailbox; actions: MailboxActions; onSettled: () => void }) {
  return (
    <Section
      title={t({ defaultMessage: 'Moving mail' })}
      description={t({ defaultMessage: 'Copy mail from another mail server or a file into this mailbox, or download all of it.' })}
      actions={
        <>
          <Button render={<a href={importHref(mailbox)} />}>{t({ defaultMessage: 'Import mail' })}</Button>
          <Button onClick={() => actions.download(mailbox)}>{t({ defaultMessage: 'Download all mail' })}</Button>
        </>
      }
    >
      <MailboxImports
        target={mailbox}
        onChoose={(job) => navigateTo(importHref(mailbox, job.id))}
        onSettled={onSettled}
      />
    </Section>
  )
}

// Leaving the mailbox out of backups, and bringing its mail back from one.
export function BackupsSection({ mailbox, onRestore, onSettled }: { mailbox: Mailbox; onRestore: () => void; onSettled: () => void }) {
  return (
    <Section
      title={t({ defaultMessage: 'Backups' })}
      description={t({ defaultMessage: 'Bring back the mail of this mailbox from a backup, into a new folder.' })}
      actions={<Button onClick={onRestore}>{t({ defaultMessage: 'Restore from backup' })}</Button>}
    >
      {showsBackupSwitch(mailbox) ? (
        <MailboxBackupSwitch mailbox={mailbox} />
      ) : mailbox.backup_excluded ? null : (
        <p className="muted">
          {t({ defaultMessage: "The mail of this server isn't backed up anywhere yet. Set that up under" })}{' '}
          <a className="inline-link" href={hrefFor('backups')}>
            {AREA.backups}
          </a>
          .
        </p>
      )}
      <MailboxRestore target={mailbox} onSettled={onSettled} />
    </Section>
  )
}

function MailboxContent({ mail, mailbox, onSettled }: { mail: MailDomain; mailbox: Mailbox; onSettled: () => void }) {
  const actions = useMailboxActions({ onDeleted: () => navigate('domains', mail.domain) })
  const [restoreFor, setRestoreFor] = useState<Mailbox | null>(null)
  const personal = mailbox.kind === 'personal'
  return (
    <>
      <Overview mailbox={mailbox} actions={actions} />
      {mailbox.kind === 'resource' ? <BookingSection mailbox={mailbox} /> : null}
      {personal ? <DevicesSection mailbox={mailbox} actions={actions} /> : null}
      <Section
        title={personal ? t({ defaultMessage: 'Sharing' }) : t({ defaultMessage: 'People with access' })}
        description={
          personal
            ? t({ defaultMessage: 'Mailboxes this one can use, and who it is shared with. Only mailboxes of the same organisation can share.' })
            : t({ defaultMessage: 'People of the organisation who use this mailbox with their own sign-in.' })
        }
      >
        {personal ? <PersonalAccessPanel mailbox={mailbox} /> : <SharedAccessPanel mailbox={mailbox} />}
      </Section>
      <Section
        title={t({ defaultMessage: 'Out-of-office and forwarding' })}
        description={t({ defaultMessage: 'An automatic reply while the person is away, and passing mail on to another address.' })}
      >
        <MailboxRulesPanel mailbox={mailbox} />
      </Section>
      <Section title={t({ defaultMessage: 'Connected programs' })} description={t({ defaultMessage: 'Programs with AI that read and write mail for the person.' })}>
        <MailboxAISwitch mailbox={mailbox} domainAllowed={mayUseAI(mail)} />
      </Section>
      {personal ? <LearnedSection mailbox={mailbox} /> : null}
      <MovingSection mailbox={mailbox} actions={actions} onSettled={onSettled} />
      {actions.wholeServer ? (
        <BackupsSection
          mailbox={mailbox}
          onRestore={() => setRestoreFor(mailbox)}
          onSettled={() => {
            actions.refreshImports(mailbox)
            onSettled()
          }}
        />
      ) : null}
      {actions.dialogs}
      <RestoreDialog
        target={restoreFor}
        onClose={() => setRestoreFor(null)}
        onStarted={() => {
          const address = restoreFor?.address
          setRestoreFor(null)
          toast.success(t({ defaultMessage: 'Restoring the mail of {address} has started. It goes on if you leave this page.' }, { address }))
        }}
      />
    </>
  )
}

export function MailboxPage({ domain, localPart }: { domain: string; localPart: string }) {
  const resource = useQuery({ queryKey: mailKeys.domain(domain), queryFn: () => getMailDomain(domain) })
  const mailboxes = useQuery({ queryKey: mailKeys.mailboxes(domain), queryFn: () => listMailboxes(domain) })
  const address = `${localPart}@${domain}`
  usePageTitle(address)

  const back = (
    <a className="inline-link" href={hrefFor('domains', domain)}>
      <ArrowLeftIcon />
      {domain}
    </a>
  )

  if (resource.status === 'pending' || mailboxes.status === 'pending') return <LoadingState label={t({ defaultMessage: 'Loading the mailbox…' })} />
  if (resource.status === 'error' || mailboxes.status === 'error') {
    const failed = resource.status === 'error' ? resource : mailboxes
    return (
      <ErrorState
        title={t({ defaultMessage: "Couldn't load the mailbox" })}
        message={errorMessage(failed.error)}
        onRetry={() => {
          void resource.refetch()
          void mailboxes.refetch()
        }}
      />
    )
  }
  const mailbox = mailboxes.data.find((candidate) => candidate.local_part === localPart)
  if (!mailbox) {
    return (
      <EmptyState
        title={t({ defaultMessage: 'No such mailbox' })}
        description={t({ defaultMessage: '{address} has no mailbox on this server.' }, { address })}
        action={<a href={hrefFor('domains', domain)}>Show the mailboxes of {domain}</a>}
      />
    )
  }
  const full = fullness(mailbox)
  const badge =
    mailbox.kind === 'resource'
      ? mailbox.booking?.type === 'equipment'
        ? t({ defaultMessage: 'Equipment' })
        : t({ defaultMessage: 'Room' })
      : mailbox.kind === 'shared'
        ? t({ defaultMessage: 'Shared mailbox' })
        : t({ defaultMessage: 'Personal mailbox' })

  return (
    <>
      <PageHeader
        back={back}
        title={mailbox.address}
        meta={
          <>
            <StatusBadge tone="neutral">{badge}</StatusBadge>
            {mailbox.usage?.blocked ? <StatusBadge tone="warning">{t({ defaultMessage: "Can't send" })}</StatusBadge> : null}
            {full ? <StatusBadge tone="warning">{fullnessText(full)}</StatusBadge> : null}
            {mailbox.usage?.out_of_office ? <StatusBadge tone="neutral">{t({ defaultMessage: 'Out of office' })}</StatusBadge> : null}
            {resource.data.active ? null : <StatusBadge tone="warning">{t({ defaultMessage: 'Domain waits for its mail records' })}</StatusBadge>}
          </>
        }
      />
      <MailboxContent mail={resource.data} mailbox={mailbox} onSettled={() => void mailboxes.refetch()} />
    </>
  )
}

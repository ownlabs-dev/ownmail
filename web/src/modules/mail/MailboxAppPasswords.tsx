import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldLabel } from '@ui-sdk/react/field'
import { Switch, SwitchThumb } from '@ui-sdk/react/switch'
import { toast } from '@ui-sdk/react/toast'
import { useState } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { formatDateTime } from '../../shared/format/index.ts'
import { useMutation, useQuery, wentThrough } from '../../shared/query/index.ts'
import { ErrorState, LoadingState } from '../../shared/ui/index.ts'
import { listAppPasswords, revokeAppPassword, updateMailbox } from './api.ts'
import { mailKeys } from './queries.ts'
import { appPasswordUse } from './rules.ts'
import type { AppPassword, Mailbox } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

// A change that went through says so. A failure is shown by the change itself (meta.errorToast): a change
// that is saved but not yet passed on to the mail server is a warning, not a failure, for the person.
async function saved(change: Promise<unknown>, success: string) {
  if (await wentThrough(change)) toast.success(success)
}

// MailboxAppPasswords lists a mailbox's app passwords and holds the switch
// that lets mail programs sign in with app passwords only. Creating one
// happens in a dialog of the page (onCreate); the list loads again after it by itself.
export function MailboxAppPasswords({ mailbox, onCreate }: { mailbox: Mailbox; onCreate: (mailbox: Mailbox) => void }) {
  const apps = useQuery({ queryKey: mailKeys.appPasswords(mailbox.id), queryFn: () => listAppPasswords(mailbox.id) })
  const [switching, setSwitching] = useState(false)
  const revokeApp = useMutation({
    mutationFn: ({ id, appId }: { id: string; appId: string }) => revokeAppPassword(id, appId),
    meta: { errorToast: true },
  })
  const onlyAppPasswords = useMutation({
    mutationFn: ({ id, only }: { id: string; only: boolean }) => updateMailbox(id, { app_passwords_only: only }),
    meta: { errorToast: true },
  })
  const list = apps.status === 'success' ? apps.data : []

  async function revoke(app: AppPassword) {
    if (app.send_only) {
      const yes = await confirm({
        title: t({ defaultMessage: 'Delete the sending key “{name}”?' }, { name: app.name }),
        description: t({ defaultMessage: "Programs using it can't send as {address} with it anymore." }, { address: mailbox.address }),
        confirmLabel: t({ defaultMessage: 'Delete sending key' }),
        cancelLabel: t({ defaultMessage: 'Keep it' }),
      })
      if (!yes) return
      await saved(revokeApp.mutateAsync({ id: mailbox.id, appId: app.id }), t({ defaultMessage: 'The sending key “{name}” was deleted.' }, { name: app.name }))
      return
    }
    const last = mailbox.app_passwords_only && list.filter((a) => !a.send_only).length === 1
    const yes = await confirm({
      title: t({ defaultMessage: 'Delete the app password “{name}”?' }, { name: app.name }),
      description: last
        ? t(
            { defaultMessage: "Mail programs using it will be signed out of {address} at once and can't sign in with it again. It is the last one: until you create a new one, no mail program can sign in to this mailbox." },
            { address: mailbox.address },
          )
        : t({ defaultMessage: "Mail programs using it will be signed out of {address} at once and can't sign in with it again." }, { address: mailbox.address }),
      confirmLabel: t({ defaultMessage: 'Delete app password' }),
      cancelLabel: t({ defaultMessage: 'Keep it' }),
    })
    if (!yes) return
    await saved(revokeApp.mutateAsync({ id: mailbox.id, appId: app.id }), t({ defaultMessage: 'The app password “{name}” was deleted.' }, { name: app.name }))
  }

  async function setOnly(next: boolean) {
    if (next) {
      const none = apps.status === 'success' && list.length === 0
      const yes = await confirm({
        title: t({ defaultMessage: 'Allow only app passwords for {address}?' }, { address: mailbox.address }),
        description: none
          ? t({ defaultMessage: 'This mailbox has no app passwords yet. Every mail program and phone signed in with the mailbox password stops working until you create an app password and enter it there.' })
          : t({ defaultMessage: 'Mail programs and phones signed in with the mailbox password stop working until you enter one of its app passwords there.' }),
        confirmLabel: t({ defaultMessage: 'Allow only app passwords' }),
        cancelLabel: t({ defaultMessage: 'Cancel' }),
      })
      if (!yes) return
    }
    setSwitching(true)
    await saved(
      onlyAppPasswords.mutateAsync({ id: mailbox.id, only: next }),
      next
        ? t({ defaultMessage: 'Mail programs now sign in to {address} with app passwords only.' }, { address: mailbox.address })
        : t({ defaultMessage: 'Mail programs can sign in to {address} with the mailbox password again.' }, { address: mailbox.address }),
    )
    setSwitching(false)
  }

  return (
    <div className="mail-apps">
      <Field className="mail-apps-switch">
        <Switch
          checked={mailbox.app_passwords_only}
          disabled={switching}
          onCheckedChange={(next) => void setOnly(next === true)}
        >
          <SwitchThumb />
        </Switch>
        <div className="choice-text">
          <FieldLabel>{t({ defaultMessage: 'Only allow mail programs with app passwords' })}</FieldLabel>
          <FieldDescription>
            {t({ defaultMessage: 'The mailbox password then no longer works in mail programs and on phones; only app passwords do. A lost device is locked out by revoking its app password, without changing the others.' })}
          </FieldDescription>
        </div>
      </Field>
      {apps.status === 'pending' ? <LoadingState label={t({ defaultMessage: 'Loading app passwords…' })} /> : null}
      {apps.status === 'error' ? (
        <ErrorState title={t({ defaultMessage: "Couldn't load the app passwords" })} message={errorMessage(apps.error)} onRetry={() => apps.refetch()} />
      ) : null}
      {apps.status === 'success' && list.length === 0 ? (
        <p className="muted mail-apps-empty">
          {t({ defaultMessage: 'No app passwords yet. Create one for each phone or mail program, so you can sign out one device on its own.' })}
        </p>
      ) : null}
      {list.length > 0 ? (
        <ul aria-label={t({ defaultMessage: 'App passwords of {address}' }, { address: mailbox.address })}>
          {list.map((app) => (
            <li className="mail-app" key={app.id}>
              <div className="mail-app-main">
                <strong>{app.name}</strong>
                <ul className="record-facts">
                  {app.send_only ? <li>{t({ defaultMessage: 'Only sends' })}</li> : null}
                  <li>{t({ defaultMessage: 'Created {when}' }, { when: formatDateTime(app.created_at) })}</li>
                  <li>{appPasswordUse(app, formatDateTime)}</li>
                </ul>
              </div>
              <Button data-variant="destructive" pendingAnnouncement={t({ defaultMessage: 'Deleting' })} onClick={() => revoke(app)}>
                {t({ defaultMessage: 'Delete' })}<span className="visually-hidden"> {app.name}</span>
              </Button>
            </li>
          ))}
        </ul>
      ) : null}
      <div className="record-actions">
        <Button onClick={() => onCreate(mailbox)}>
          {t({ defaultMessage: 'Add app password' })}<span className="visually-hidden"> for {mailbox.address}</span>
        </Button>
      </div>
    </div>
  )
}

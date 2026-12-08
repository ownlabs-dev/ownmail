import { Button } from '@ui-sdk/react/button'
import { Checkbox, CheckboxIndicator } from '@ui-sdk/react/checkbox'
import { Dialog, DialogBackdrop, DialogClose, DialogContent, DialogDescription, DialogTitle } from '@ui-sdk/react/dialog'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { useState, type FormEvent } from 'react'
import { PASSWORD_MIN } from '../shared/session/validation.ts'
import { normaliseRights, RightsChoice, validatePersonAddress, validateRights } from '../shared/sharing/index.ts'
import { AppPasswordKind, copyText, FormDialog, PasswordField, SendingKeyUse } from '../shared/ui/index.ts'
import { accountErrorMessage, isSessionEnded } from './api.ts'
import { NAME_MAX, passwordErrors, validateAppPasswordName, type PasswordErrors } from './rules.ts'
import { t } from '../shared/i18n/index.ts'

function FormError({ message }: { message?: string }) {
  return message ? (
    <p className="form-error" role="alert">
      {message}
    </p>
  ) : null
}

// Runs a submit; a failure shows in the form unless the session ended (the screen changes then).
async function attempt(run: () => Promise<void>, fail: (message: string) => void) {
  try {
    await run()
  } catch (error) {
    if (!isSessionEnded(error)) fail(accountErrorMessage(error))
  }
}

// ---- password ----

export type PasswordChange = { current: string; password: string; revokeAppPasswords: boolean }

export function ChangePasswordForm({
  hasAppPasswords,
  onSubmit,
}: {
  hasAppPasswords: boolean
  onSubmit: (change: PasswordChange) => Promise<void>
}) {
  const [current, setCurrent] = useState('')
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [revoke, setRevoke] = useState(false)
  const [errors, setErrors] = useState<PasswordErrors & { form?: string }>({})
  const [busy, setBusy] = useState(false)

  function clear(field: keyof PasswordErrors) {
    setErrors((existing) => ({ ...existing, [field]: undefined, form: undefined }))
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const found = passwordErrors(current, password, repeat)
    if (found.current || found.password || found.repeat) {
      setErrors(found)
      return
    }
    setErrors({})
    setBusy(true)
    await attempt(
      () => onSubmit({ current, password, revokeAppPasswords: revoke }),
      (form) => {
        setErrors({ form })
        setBusy(false)
      },
    )
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <PasswordField
        name="current"
        label={t({ defaultMessage: 'Current password' })}
        autoComplete="current-password"
        value={current}
        error={errors.current}
        autoFocus
        onValueChange={(value) => {
          setCurrent(value)
          clear('current')
        }}
      />
      <PasswordField
        name="new"
        label={t({ defaultMessage: 'New password' })}
        autoComplete="new-password"
        value={password}
        description={t({ defaultMessage: 'At least {count} characters.' }, { count: PASSWORD_MIN })}
        error={errors.password}
        onValueChange={(value) => {
          setPassword(value)
          clear('password')
        }}
      />
      <PasswordField
        name="repeat"
        label={t({ defaultMessage: 'Repeat new password' })}
        autoComplete="new-password"
        value={repeat}
        error={errors.repeat}
        onValueChange={(value) => {
          setRepeat(value)
          clear('repeat')
        }}
      />
      {hasAppPasswords ? (
        <Field className="account-choice">
          <Checkbox checked={revoke} disabled={busy} onCheckedChange={(next) => setRevoke(next === true)}>
            <CheckboxIndicator />
          </Checkbox>
          <div className="choice-text">
            <FieldLabel>{t({ defaultMessage: 'Also sign out mail programs that use app passwords' })}</FieldLabel>
            <FieldDescription>
              {t({ defaultMessage: 'All your app passwords stop working. Use this if a device was lost or someone else may know one.' })}
            </FieldDescription>
          </div>
        </Field>
      ) : null}
      <p className="muted account-dialog-note">
        {t({ defaultMessage: 'Mail programs and phones that use your mailbox password need the new one. You stay signed in here and are signed out of this page in other browsers.' })}
      </p>
      <FormError message={errors.form} />
      <div className="form-actions">
        <DialogClose disabled={busy}>{t({ defaultMessage: 'Cancel' })}</DialogClose>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Change password' })}
        </Button>
      </div>
    </form>
  )
}

export function ChangePasswordDialog({
  open,
  hasAppPasswords,
  onOpenChange,
  onSubmit,
}: {
  open: boolean
  hasAppPasswords: boolean
  onOpenChange: (open: boolean) => void
  onSubmit: (change: PasswordChange) => Promise<void>
}) {
  return (
    <FormDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t({ defaultMessage: 'Change password' })}
      description={t({ defaultMessage: 'Choose a new password for your mailbox.' })}
    >
      <ChangePasswordForm hasAppPasswords={hasAppPasswords} onSubmit={onSubmit} />
    </FormDialog>
  )
}

// ---- app passwords ----

function AppPasswordForm({ onSubmit }: { onSubmit: (name: string, sendOnly: boolean) => Promise<void> }) {
  const [name, setName] = useState('')
  const [sendOnly, setSendOnly] = useState(false)
  const [errors, setErrors] = useState<{ name?: string; form?: string }>({})
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const found = validateAppPasswordName(name)
    if (found) {
      setErrors({ name: found })
      return
    }
    setErrors({})
    setBusy(true)
    await attempt(
      () => onSubmit(name.trim(), sendOnly),
      (form) => {
        setErrors({ form })
        setBusy(false)
      },
    )
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <Field name="name" invalid={errors.name ? true : undefined}>
        <FieldLabel>{t({ defaultMessage: 'Device or program' })}</FieldLabel>
        <Input
          value={name}
          placeholder={t({ defaultMessage: 'Phone' })}
          maxLength={NAME_MAX}
          autoComplete="off"
          autoFocus
          onValueChange={(value) => {
            setName(value)
            setErrors({})
          }}
        />
        <FieldDescription>{t({ defaultMessage: 'Where you will use it, so you can tell your app passwords apart later.' })}</FieldDescription>
        {errors.name ? <FieldError match>{errors.name}</FieldError> : null}
      </Field>
      <AppPasswordKind sendOnly={sendOnly} disabled={busy} onChange={setSendOnly} />
      <FormError message={errors.form} />
      <div className="form-actions">
        <DialogClose disabled={busy}>{t({ defaultMessage: 'Cancel' })}</DialogClose>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Adding…' }) : sendOnly ? t({ defaultMessage: 'Add sending key' }) : t({ defaultMessage: 'Add app password' })}
        </Button>
      </div>
    </form>
  )
}

export function CreateAppPasswordDialog({
  open,
  onOpenChange,
  onSubmit,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onSubmit: (name: string, sendOnly: boolean) => Promise<void>
}) {
  return (
    <FormDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t({ defaultMessage: 'Add app password' })}
      description={t({ defaultMessage: 'A password of its own for one phone or mail program. If the device is lost, delete just this one.' })}
    >
      <AppPasswordForm onSubmit={onSubmit} />
    </FormDialog>
  )
}

export type CreatedAppPassword = { address: string; name: string; password: string; sendOnly: boolean }

// Shows a new app password once. It lives only in the caller's state, which drops it when the dialog closes.
export function NewAppPasswordDialog({ created, onClose }: { created: CreatedAppPassword | null; onClose: () => void }) {
  const key = created?.sendOnly === true
  return (
    <Dialog
      open={created !== null}
      onOpenChange={(next, details) => {
        if (next) return
        if (details.reason === 'outside-press') {
          details.cancel()
          return
        }
        onClose()
      }}
    >
      <DialogBackdrop />
      <DialogContent>
        <div className="dialog-head">
          <DialogTitle>{key ? t({ defaultMessage: 'Your new sending key' }) : t({ defaultMessage: 'Your new app password' })}</DialogTitle>
          <DialogDescription>
            {key
              ? t(
                  { defaultMessage: "Enter it in “{name}” as the key for sending. Copy it now: it won't be shown again. If you lose it, delete it and add a new one." },
                  { name: created?.name },
                )
              : t(
                  {
                    defaultMessage:
                      "Enter it in “{name}” as the password for {address}. Copy it now: it won't be shown again. If you lose it, delete it and add a new one.",
                  },
                  { name: created?.name, address: created?.address },
                )}
          </DialogDescription>
        </div>
        <div className="form">
          <Field name="app_password">
            <FieldLabel>{key ? t({ defaultMessage: 'Sending key' }) : t({ defaultMessage: 'App password' })}</FieldLabel>
            <Input
              readOnly
              value={created?.password ?? ''}
              spellCheck={false}
              autoComplete="off"
              className="account-app-password"
              onFocus={(event) => event.currentTarget.select()}
            />
          </Field>
          {key && created ? (
            <>
              <div className="form-actions">
                <Button onClick={() => copyText(created.password)}>{t({ defaultMessage: 'Copy key' })}</Button>
              </div>
              <SendingKeyUse address={created.address} />
            </>
          ) : null}
          <div className="form-actions">
            {key ? null : (
              <Button onClick={() => (created ? copyText(created.password) : undefined)}>{t({ defaultMessage: 'Copy password' })}</Button>
            )}
            <DialogClose data-variant="solid">{t({ defaultMessage: 'I’ve entered it' })}</DialogClose>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}

// ---- sharing your mailbox ----

export type ShareTarget = { address: string; display_name: string; rights: string[] }

type ShareErrors = { address?: string; rights?: string; form?: string }

export function ShareForm({
  own,
  existing,
  onSubmit,
}: {
  own: string
  existing: ShareTarget | null
  onSubmit: (address: string, rights: string[]) => Promise<void>
}) {
  const [address, setAddress] = useState(existing?.address ?? '')
  const [rights, setRights] = useState<string[]>(existing ? normaliseRights(existing.rights) : ['read'])
  const [errors, setErrors] = useState<ShareErrors>({})
  const [busy, setBusy] = useState(false)
  const domain = own.slice(own.indexOf('@') + 1)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const found: ShareErrors = {}
    if (!existing) {
      const problem = validatePersonAddress(address)
      if (problem) found.address = problem
      else if (address.trim().toLowerCase() === own.toLowerCase()) found.address = t({ defaultMessage: 'Enter the address of someone else.' })
    }
    const rightsProblem = validateRights(rights)
    if (rightsProblem) found.rights = rightsProblem
    if (found.address || found.rights) {
      setErrors(found)
      return
    }
    setErrors({})
    setBusy(true)
    await attempt(
      () => onSubmit(existing ? existing.address : address.trim().toLowerCase(), normaliseRights(rights)),
      (form) => {
        setErrors({ form })
        setBusy(false)
      },
    )
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      {existing ? (
        <p className="account-share-person">
          {existing.display_name ? `${existing.display_name} (${existing.address})` : existing.address}
        </p>
      ) : (
        <Field name="address" invalid={errors.address ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'Their e-mail address' })}</FieldLabel>
          <Input
            value={address}
            type="email"
            placeholder={`anna@${domain}`}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            onValueChange={(value) => {
              setAddress(value)
              setErrors((current) => ({ ...current, address: undefined, form: undefined }))
            }}
          />
          <FieldDescription>{t({ defaultMessage: 'Someone with a mailbox in your organisation. They use their own sign-in.' })}</FieldDescription>
          {errors.address ? <FieldError match>{errors.address}</FieldError> : null}
        </Field>
      )}
      <RightsChoice
        value={rights}
        error={errors.rights}
        disabled={busy}
        legend={t({ defaultMessage: 'What they may do with your mailbox' })}
        onChange={(next) => {
          setRights(next)
          setErrors((current) => ({ ...current, rights: undefined, form: undefined }))
        }}
      />
      <FormError message={errors.form} />
      <div className="form-actions">
        <DialogClose disabled={busy}>{t({ defaultMessage: 'Cancel' })}</DialogClose>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Saving…' }) : existing ? 'Save' : 'Share'}
        </Button>
      </div>
    </form>
  )
}

export function ShareDialog({
  open,
  own,
  existing,
  onOpenChange,
  onSubmit,
}: {
  open: boolean
  own: string
  existing: ShareTarget | null
  onOpenChange: (open: boolean) => void
  onSubmit: (address: string, rights: string[]) => Promise<void>
}) {
  return (
    <FormDialog
      open={open}
      onOpenChange={onOpenChange}
      title={existing ? t({ defaultMessage: 'Change what they may do' }) : t({ defaultMessage: 'Share your mailbox' })}
      description={
        existing
          ? t({ defaultMessage: 'What {address} may do with your mailbox.' }, { address: existing.address })
          : t({ defaultMessage: 'Your mailbox shows up in their mail program next to their own, for example for an assistant.' })
      }
    >
      <ShareForm own={own} existing={existing} onSubmit={onSubmit} />
    </FormDialog>
  )
}

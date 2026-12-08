import { Button } from '@ui-sdk/react/button'
import { Checkbox, CheckboxIndicator } from '@ui-sdk/react/checkbox'
import { Dialog, DialogBackdrop, DialogClose, DialogContent, DialogDescription, DialogTitle } from '@ui-sdk/react/dialog'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input, InputGroup } from '@ui-sdk/react/input'
import {
  NumberInput,
  NumberInputControl,
  NumberInputDecrement,
  NumberInputGroup,
  NumberInputIncrement,
} from '@ui-sdk/react/number-input'
import { Radio, RadioGroup, RadioIndicator } from '@ui-sdk/react/radio'
import { useState, type FormEvent } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { PASSWORD_MIN, validatePasswordPair } from '../../shared/session/index.ts'
import { AppPasswordKind, copyText, FormDialog, PasswordField, SendingKeyUse } from '../../shared/ui/index.ts'
import {
  APP_PASSWORD_NAME_MAX,
  bytesToGb,
  DISPLAY_NAME_MAX,
  limitsChange,
  validateAppPasswordName,
  validateDisplayName,
  validateLocalPart,
  type LimitsErrors,
  displayNameHint,
} from './rules.ts'
import type { LimitsChange, Mailbox, MailboxKind, NewMailbox } from './types.ts'
import { t, inSentence } from '../../shared/i18n/index.ts'

const sharedHint = () =>
  t({
    defaultMessage:
      'For a team, like info@ or support@. Several people of the organisation read it and send from it with their own sign-in; nobody signs in to it directly.',
  })

const resourceHint = () =>
  t({
    defaultMessage:
      'A meeting room or equipment, like a projector. People book it by inviting it to an event, and its calendar answers by itself; nobody signs in to it.',
  })

function DisplayNameField({
  value,
  error,
  onValueChange,
  autoFocus,
  description,
}: {
  value: string
  error?: string
  onValueChange: (value: string) => void
  autoFocus?: boolean
  description: string
}) {
  return (
    <Field name="display_name" invalid={error ? true : undefined}>
      <FieldLabel>{t({ defaultMessage: 'Display name' })}</FieldLabel>
      <Input
        value={value}
        maxLength={DISPLAY_NAME_MAX}
        autoComplete="off"
        autoFocus={autoFocus}
        onValueChange={onValueChange}
      />
      <FieldDescription>{description}</FieldDescription>
      {error ? <FieldError match>{error}</FieldError> : null}
    </Field>
  )
}

function FormError({ message }: { message?: string }) {
  return message ? (
    <p className="form-error" role="alert">
      {message}
    </p>
  ) : null
}

type PasswordErrors = { password?: string; repeat?: string }

function PasswordPair({
  password,
  repeat,
  errors,
  onPassword,
  onRepeat,
  autoFocus,
}: {
  password: string
  repeat: string
  errors: PasswordErrors
  onPassword: (value: string) => void
  onRepeat: (value: string) => void
  autoFocus?: boolean
}) {
  return (
    <>
      <PasswordField
        name="password"
        label={t({ defaultMessage: 'Password' })}
        autoComplete="new-password"
        value={password}
        description={t({ defaultMessage: 'At least {PASSWORD_MIN} characters. It goes into the mail program together with the address.' }, { PASSWORD_MIN })}
        error={errors.password}
        autoFocus={autoFocus}
        onValueChange={onPassword}
      />
      <PasswordField
        name="repeat"
        label={t({ defaultMessage: 'Repeat password' })}
        autoComplete="new-password"
        value={repeat}
        error={errors.repeat}
        onValueChange={onRepeat}
      />
    </>
  )
}

// ---- create ----

type CreateErrors = PasswordErrors & { local?: string; name?: string; form?: string }

function CreateMailboxForm({
  domain,
  offerResource,
  onSubmit,
}: {
  domain: string
  offerResource: boolean
  onSubmit: (mailbox: NewMailbox) => Promise<void>
}) {
  const [kind, setKind] = useState<MailboxKind>('personal')
  const [local, setLocal] = useState('')
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [keepSent, setKeepSent] = useState(false)
  const [errors, setErrors] = useState<CreateErrors>({})
  const [busy, setBusy] = useState(false)
  // Nobody signs in to a shared mailbox or a room or equipment: no password.
  const shared = kind !== 'personal'

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const found: CreateErrors = shared ? {} : { ...validatePasswordPair(password, repeat) }
    const localError = validateLocalPart(local)
    if (localError) found.local = localError
    const nameError = validateDisplayName(name)
    if (nameError) found.name = nameError
    if (found.local || found.name || found.password || found.repeat) {
      setErrors(found)
      return
    }
    setErrors({})
    setBusy(true)
    try {
      await onSubmit(
        kind === 'shared'
          ? { local_part: local.trim().toLowerCase(), kind, display_name: name.trim(), keep_sent_copy: keepSent }
          : kind === 'resource'
            ? { local_part: local.trim().toLowerCase(), kind, display_name: name.trim() }
            : { local_part: local.trim().toLowerCase(), kind, display_name: name.trim(), password },
      )
    } catch (error) {
      setErrors({ form: errorMessage(error) })
      setBusy(false)
    }
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <Field>
        <FieldLabel>{t({ defaultMessage: 'Kind of mailbox' })}</FieldLabel>
        <RadioGroup
          value={kind}
          onValueChange={(value) => {
            if (value !== 'personal' && value !== 'shared' && value !== 'resource') return
            setKind(value)
            setErrors((current) => ({ ...current, password: undefined, repeat: undefined, form: undefined }))
          }}
        >
          <Field>
            <Radio value="personal">
              <RadioIndicator />
            </Radio>
            <div className="choice-text">
              <FieldLabel>{t({ defaultMessage: 'Personal mailbox' })}</FieldLabel>
              <FieldDescription>{t({ defaultMessage: 'For one person, who signs in to it with its password.' })}</FieldDescription>
            </div>
          </Field>
          <Field>
            <Radio value="shared">
              <RadioIndicator />
            </Radio>
            <div className="choice-text">
              <FieldLabel>{t({ defaultMessage: 'Shared mailbox' })}</FieldLabel>
              <FieldDescription>{sharedHint()}</FieldDescription>
            </div>
          </Field>
          {offerResource ? (
            <Field>
              <Radio value="resource">
                <RadioIndicator />
              </Radio>
              <div className="choice-text">
                <FieldLabel>{t({ defaultMessage: 'Room or equipment' })}</FieldLabel>
                <FieldDescription>{resourceHint()}</FieldDescription>
              </div>
            </Field>
          ) : null}
        </RadioGroup>
      </Field>
      <Field name="local_part" invalid={errors.local ? true : undefined}>
        <FieldLabel>{t({ defaultMessage: 'Address' })}</FieldLabel>
        <InputGroup className="address-input">
          <Input
            value={local}
            placeholder={t({ defaultMessage: 'info' })}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            onValueChange={(value) => {
              setLocal(value)
              setErrors((current) => ({ ...current, local: undefined, form: undefined }))
            }}
          />
          <span className="address-suffix" aria-hidden="true">
            @{domain}
          </span>
        </InputGroup>
        <FieldDescription>{t({ defaultMessage: 'The part before @{domain}. Letters, digits and . - _ +' }, { domain })}</FieldDescription>
        {errors.local ? <FieldError match>{errors.local}</FieldError> : null}
      </Field>
      <DisplayNameField
        value={name}
        error={errors.name}
        description={
          kind === 'resource'
            ? t({ defaultMessage: 'Optional. The name people see when they invite it, for example “Meeting room 2”.' })
            : shared
              ? t({ defaultMessage: 'Optional. Shown as the sender’s name, for example “Support team”.' })
              : t({ defaultMessage: 'Optional. {hint}' }, { hint: displayNameHint() })
        }
        onValueChange={(value) => {
          setName(value)
          setErrors((current) => ({ ...current, name: undefined, form: undefined }))
        }}
      />
      {kind === 'resource' ? null : shared ? (
        <KeepSentCopyField checked={keepSent} onCheckedChange={setKeepSent} />
      ) : (
        <PasswordPair
          password={password}
          repeat={repeat}
          errors={errors}
          onPassword={(value) => {
            setPassword(value)
            setErrors((current) => ({ ...current, password: undefined, form: undefined }))
          }}
          onRepeat={(value) => {
            setRepeat(value)
            setErrors((current) => ({ ...current, repeat: undefined, form: undefined }))
          }}
        />
      )}
      <FormError message={errors.form} />
      <div className="form-actions">
        <DialogClose disabled={busy}>{t({ defaultMessage: 'Cancel' })}</DialogClose>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Adding…' }) : t({ defaultMessage: 'Add mailbox' })}
        </Button>
      </div>
    </form>
  )
}

function KeepSentCopyField({
  checked,
  onCheckedChange,
}: {
  checked: boolean
  onCheckedChange: (checked: boolean) => void
}) {
  return (
    <Field className="mail-choice">
      <Checkbox checked={checked} onCheckedChange={(next) => onCheckedChange(next === true)}>
        <CheckboxIndicator />
      </Checkbox>
      <div className="choice-text">
        <FieldLabel>{t({ defaultMessage: 'Keep a copy of mail sent for this mailbox in its Sent folder' })}</FieldLabel>
        <FieldDescription>{t({ defaultMessage: 'So everyone with access sees what was sent from it, whoever sent it.' })}</FieldDescription>
      </div>
    </Field>
  )
}

export function CreateMailboxDialog({
  open,
  onOpenChange,
  domain,
  offerResource = false,
  onSubmit,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  domain: string
  // The mail server offers rooms and equipment.
  offerResource?: boolean
  onSubmit: (mailbox: NewMailbox) => Promise<void>
}) {
  return (
    <FormDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t({ defaultMessage: 'Add mailbox' })}
      description={t({ defaultMessage: 'A mailbox stores the mail for one address on {domain} and can send from it.' }, { domain })}
    >
      <CreateMailboxForm domain={domain} offerResource={offerResource} onSubmit={onSubmit} />
    </FormDialog>
  )
}

// ---- make a shared mailbox personal ----

export function MakePersonalDialog({
  mailbox,
  onClose,
  onSubmit,
}: {
  mailbox: Mailbox | null
  onClose: () => void
  onSubmit: (password: string) => Promise<void>
}) {
  const [shown, setShown] = useState(mailbox)
  if (mailbox && mailbox !== shown) setShown(mailbox)
  return (
    <FormDialog
      open={mailbox !== null}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      title={t({ defaultMessage: 'Make it a personal mailbox' })}
      description={t({ defaultMessage: 'Someone can then sign in to {address} directly with this password. The mail stays.' }, { address: shown?.address ?? t({ defaultMessage: 'the mailbox' }) })}
    >
      <PasswordForm submitLabel={t({ defaultMessage: 'Make personal' })} onSubmit={onSubmit} />
    </FormDialog>
  )
}

// ---- password ----

function PasswordForm({
  submitLabel = t({ defaultMessage: 'Set password' }),
  onSubmit,
}: {
  submitLabel?: string
  onSubmit: (password: string) => Promise<void>
}) {
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [errors, setErrors] = useState<PasswordErrors & { form?: string }>({})
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const found = validatePasswordPair(password, repeat)
    if (found.password || found.repeat) {
      setErrors(found)
      return
    }
    setErrors({})
    setBusy(true)
    try {
      await onSubmit(password)
    } catch (error) {
      setErrors({ form: errorMessage(error) })
      setBusy(false)
    }
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <PasswordPair
        password={password}
        repeat={repeat}
        errors={errors}
        autoFocus
        onPassword={(value) => {
          setPassword(value)
          setErrors((current) => ({ ...current, password: undefined, form: undefined }))
        }}
        onRepeat={(value) => {
          setRepeat(value)
          setErrors((current) => ({ ...current, repeat: undefined, form: undefined }))
        }}
      />
      <FormError message={errors.form} />
      <div className="form-actions">
        <DialogClose disabled={busy}>{t({ defaultMessage: 'Cancel' })}</DialogClose>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Saving…' }) : submitLabel}
        </Button>
      </div>
    </form>
  )
}

export function MailboxPasswordDialog({
  mailbox,
  onClose,
  onSubmit,
}: {
  mailbox: Mailbox | null
  onClose: () => void
  onSubmit: (password: string) => Promise<void>
}) {
  const [shown, setShown] = useState(mailbox)
  if (mailbox && mailbox !== shown) setShown(mailbox)
  return (
    <FormDialog
      open={mailbox !== null}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      title={t({ defaultMessage: 'Set a new password' })}
      description={t({ defaultMessage: 'Mail programs signed in to {address} have to sign in again with the new password.' }, { address: shown?.address ?? t({ defaultMessage: 'this mailbox' }) })}
    >
      <PasswordForm onSubmit={onSubmit} />
    </FormDialog>
  )
}

// ---- limits ----

function CountField({
  label,
  name,
  value,
  error,
  description,
  onValueChange,
}: {
  label: string
  name: string
  value: number | null
  error?: string
  description: string
  onValueChange: (value: number | null) => void
}) {
  return (
    <Field invalid={error ? true : undefined}>
      <FieldLabel>{label}</FieldLabel>
      <NumberInput name={name} value={value} min={1} format={{ useGrouping: false }} onValueChange={onValueChange}>
        <NumberInputGroup>
          <NumberInputDecrement
            aria-label={t(
              {
                defaultMessage: 'Fewer {field}',
                description: 'Button that lowers a number',
              },
              { field: inSentence(label) },
            )}
          />
          <NumberInputControl />
          <NumberInputIncrement
            aria-label={t(
              {
                defaultMessage: 'More {field}',
                description: 'Button that raises a number',
              },
              { field: inSentence(label) },
            )}
          />
        </NumberInputGroup>
      </NumberInput>
      <FieldDescription>{description}</FieldDescription>
      {error ? <FieldError match>{error}</FieldError> : null}
    </Field>
  )
}

function LimitsForm({
  mailbox,
  isAdmin,
  onSubmit,
}: {
  mailbox: Mailbox
  isAdmin: boolean
  onSubmit: (change: LimitsChange) => Promise<void>
}) {
  const [quotaGb, setQuotaGb] = useState(bytesToGb(mailbox.quota_bytes))
  const [perHour, setPerHour] = useState<number | null>(mailbox.send_per_hour)
  const [perDay, setPerDay] = useState<number | null>(mailbox.send_per_day)
  const [errors, setErrors] = useState<LimitsErrors & { form?: string }>({})
  const [busy, setBusy] = useState(false)
  const lowerOnly = isAdmin ? '' : ' ' + t({ defaultMessage: 'You can lower it; an administrator of the whole server can raise it.' })

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const { change, errors: found } = limitsChange(mailbox, { quotaGb, perHour, perDay }, isAdmin)
    if (found.quota || found.perHour || found.perDay) {
      setErrors(found)
      return
    }
    setErrors({})
    setBusy(true)
    try {
      await onSubmit(change)
    } catch (error) {
      setErrors({ form: errorMessage(error) })
      setBusy(false)
    }
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <Field name="quota" invalid={errors.quota ? true : undefined}>
        <FieldLabel>{t({ defaultMessage: 'Storage (GB)' })}</FieldLabel>
        <Input
          value={quotaGb}
          inputMode="decimal"
          autoComplete="off"
          placeholder={isAdmin ? t({ defaultMessage: 'No limit' }) : undefined}
          onValueChange={(value) => {
            setQuotaGb(value)
            setErrors((current) => ({ ...current, quota: undefined, form: undefined }))
          }}
        />
        <FieldDescription>
          {t({ defaultMessage: 'How much mail the mailbox may keep. When it is full, new mail is turned away.' })}
          {isAdmin ? ' ' + t({ defaultMessage: 'Leave empty for no limit.' }) : lowerOnly}
        </FieldDescription>
        {errors.quota ? <FieldError match>{errors.quota}</FieldError> : null}
      </Field>
      <CountField
        label={t({ defaultMessage: 'Messages per hour' })}
        name="send_per_hour"
        value={perHour}
        error={errors.perHour}
        description={t({ defaultMessage: 'How many messages the mailbox may send in an hour.{lowerOnly}' }, { lowerOnly })}
        onValueChange={(value) => {
          setPerHour(value)
          setErrors((current) => ({ ...current, perHour: undefined, form: undefined }))
        }}
      />
      <CountField
        label={t({ defaultMessage: 'Messages per day' })}
        name="send_per_day"
        value={perDay}
        error={errors.perDay}
        description={t({ defaultMessage: 'How many messages the mailbox may send in a day.{lowerOnly}' }, { lowerOnly })}
        onValueChange={(value) => {
          setPerDay(value)
          setErrors((current) => ({ ...current, perDay: undefined, form: undefined }))
        }}
      />
      <FormError message={errors.form} />
      <div className="form-actions">
        <DialogClose disabled={busy}>{t({ defaultMessage: 'Cancel' })}</DialogClose>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save limits' })}
        </Button>
      </div>
    </form>
  )
}

export function MailboxLimitsDialog({
  mailbox,
  isAdmin,
  onClose,
  onSubmit,
}: {
  mailbox: Mailbox | null
  isAdmin: boolean
  onClose: () => void
  onSubmit: (change: LimitsChange) => Promise<void>
}) {
  const [shown, setShown] = useState(mailbox)
  if (mailbox && mailbox !== shown) setShown(mailbox)
  return (
    <FormDialog
      open={mailbox !== null}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      title={t({ defaultMessage: 'Change limits' })}
      description={t({ defaultMessage: 'Storage and sending limits of {address}.' }, { address: shown?.address ?? t({ defaultMessage: 'the mailbox' }) })}
    >
      {shown ? <LimitsForm mailbox={shown} isAdmin={isAdmin} onSubmit={onSubmit} /> : null}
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
    try {
      await onSubmit(name.trim(), sendOnly)
    } catch (error) {
      setErrors({ form: errorMessage(error) })
      setBusy(false)
    }
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <Field name="name" invalid={errors.name ? true : undefined}>
        <FieldLabel>{t({ defaultMessage: 'Device or program' })}</FieldLabel>
        <Input
          value={name}
          placeholder={t({ defaultMessage: 'Phone' })}
          maxLength={APP_PASSWORD_NAME_MAX}
          autoComplete="off"
          autoFocus
          onValueChange={(value) => {
            setName(value)
            setErrors({})
          }}
        />
        <FieldDescription>{t({ defaultMessage: 'Where you will use it, so you can tell the app passwords apart later.' })}</FieldDescription>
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
  mailbox,
  onClose,
  onSubmit,
}: {
  mailbox: Mailbox | null
  onClose: () => void
  onSubmit: (name: string, sendOnly: boolean) => Promise<void>
}) {
  const [shown, setShown] = useState(mailbox)
  if (mailbox && mailbox !== shown) setShown(mailbox)
  return (
    <FormDialog
      open={mailbox !== null}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      title={t({ defaultMessage: 'Add app password' })}
      description={t({ defaultMessage: 'A password of its own for one device or mail program, used with the address {address}. If the device is lost, delete just this one.' }, { address: shown?.address ?? '' })}
    >
      <AppPasswordForm onSubmit={onSubmit} />
    </FormDialog>
  )
}

// NewAppPasswordDialog shows a new app password once. The password lives
// only in the caller's state, which drops it when the dialog closes.
export function NewAppPasswordDialog({
  created,
  onClose,
}: {
  created: { address: string; name: string; password: string; sendOnly: boolean } | null
  onClose: () => void
}) {
  const shown = created
  const key = shown?.sendOnly === true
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
                  { defaultMessage: 'Enter it in “{name}” as the key for sending. Copy it now: it will not be shown again. If you lose it, delete it and add a new one.' },
                  { name: shown?.name },
                )
              : t(
                  { defaultMessage: 'Enter it in “{name}” as the password for {address}. Copy it now: it will not be shown again. If you lose it, delete it and add a new one.' },
                  { name: shown?.name, address: shown?.address },
                )}
          </DialogDescription>
        </div>
        <div className="form">
          <Field name="app_password">
            <FieldLabel>{key ? t({ defaultMessage: 'Sending key' }) : t({ defaultMessage: 'App password' })}</FieldLabel>
            <Input
              readOnly
              value={shown?.password ?? ''}
              spellCheck={false}
              autoComplete="off"
              className="mail-app-password"
              onFocus={(event) => event.currentTarget.select()}
            />
          </Field>
          {key && shown ? (
            <>
              <div className="form-actions">
                <Button onClick={() => copyText(shown.password)}>{t({ defaultMessage: 'Copy key' })}</Button>
              </div>
              <SendingKeyUse address={shown.address} />
            </>
          ) : null}
          <div className="form-actions">
            {key ? null : (
              <Button onClick={() => (shown ? copyText(shown.password) : undefined)}>{t({ defaultMessage: 'Copy password' })}</Button>
            )}
            <DialogClose data-variant="solid">{t({ defaultMessage: 'I’ve entered it' })}</DialogClose>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}

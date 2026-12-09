import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { useState, type FormEvent, type KeyboardEvent } from 'react'
import { errorMessage } from '../api/index.ts'
import { t } from '../i18n/index.ts'
import { PasswordField } from '../ui/index.ts'
import type { MailRelay, RelayCheck, RelayInput } from './api.ts'
import { keepsPassword, relayDraftErrors, relayInput, type RelayDraft, type RelayErrors } from './relay.ts'

type Props = {
  saved: MailRelay | null
  // test connects and signs in without saving; save and remove reject with the server's message.
  test: (relay: RelayInput) => Promise<RelayCheck>
  save: (relay: RelayInput) => Promise<void>
  remove?: { label: string; run: () => Promise<void> }
  busy: boolean
  testing: boolean
  saving: boolean
  onCancel: () => void
  onKeyDown?: (event: KeyboardEvent) => void
  className?: string
}

// RelayEditor is the form for a relay: server, port, user name and password, a connection test, saving and, with
// remove, going back to sending without it. Used for the server's relay and for a domain's own.
export function RelayEditor({ saved, test, save, remove, busy, testing, saving, onCancel, onKeyDown, className }: Props) {
  const [draft, setDraft] = useState<RelayDraft>({
    host: saved?.host ?? '',
    port: String(saved?.port ?? 465),
    username: saved?.username ?? '',
    password: '',
  })
  const [errors, setErrors] = useState<RelayErrors>({})
  const [check, setCheck] = useState<RelayCheck | null>(null)

  function change(next: Partial<RelayDraft>) {
    setDraft((current) => ({ ...current, ...next }))
    setErrors({})
    setCheck(null)
  }

  function input(): RelayInput | null {
    const found = relayDraftErrors(draft, saved)
    if (Object.keys(found).length > 0) {
      setErrors(found)
      return null
    }
    return relayInput(draft)
  }

  async function runTest() {
    const relay = input()
    if (!relay) return
    try {
      setCheck(await test(relay))
    } catch (caught) {
      setErrors({ form: errorMessage(caught) })
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault()
    const relay = input()
    if (!relay) return
    try {
      await save(relay)
    } catch (caught) {
      setErrors({ form: errorMessage(caught) })
    }
  }

  async function runRemove() {
    if (!remove) return
    try {
      await remove.run()
    } catch (caught) {
      setErrors({ form: errorMessage(caught) })
    }
  }

  return (
    <form className={className ?? 'form'} onSubmit={submit} onKeyDown={onKeyDown} noValidate>
      <Field invalid={errors.host ? true : undefined}>
        <FieldLabel>{t({ defaultMessage: 'Server' })}</FieldLabel>
        <Input
          value={draft.host}
          placeholder={t({ defaultMessage: 'smtp.example.com' })}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          autoFocus
          onValueChange={(host) => change({ host })}
        />
        <FieldDescription>{t({ defaultMessage: 'The server name your mail provider gives for sending.' })}</FieldDescription>
        {errors.host ? <FieldError match>{errors.host}</FieldError> : null}
      </Field>
      <Field invalid={errors.port ? true : undefined}>
        <FieldLabel>{t({ defaultMessage: 'Port' })}</FieldLabel>
        <Input inputMode="numeric" value={draft.port} onValueChange={(port) => change({ port })} />
        <FieldDescription>
          {t({ defaultMessage: '465 is encrypted from the start; on 587 and others the server must offer encryption.' })}
        </FieldDescription>
        {errors.port ? <FieldError match>{errors.port}</FieldError> : null}
      </Field>
      <Field>
        <FieldLabel>{t({ defaultMessage: 'User name' })}</FieldLabel>
        <Input value={draft.username} autoComplete="off" autoCapitalize="none" spellCheck={false} onValueChange={(username) => change({ username })} />
      </Field>
      <PasswordField
        name="relay-password"
        label={t({ defaultMessage: 'Password' })}
        value={draft.password}
        onValueChange={(password) => change({ password })}
        autoComplete="new-password"
        description={keepsPassword(draft, saved) ? t({ defaultMessage: 'Leave it empty to keep the saved password.' }) : undefined}
        error={errors.password}
      />
      {check ? (
        <p className={check.ok ? 'notice' : 'form-error'} role="status">
          {check.ok ? t({ defaultMessage: 'The server accepted the connection and the sign-in.' }) : t({ defaultMessage: 'It did not work: {error}' }, { error: check.error })}
        </p>
      ) : null}
      {errors.form ? (
        <p className="form-error" role="alert">
          {errors.form}
        </p>
      ) : null}
      <div className="form-actions">
        {remove ? (
          <Button data-variant="destructive" disabled={busy} onClick={runRemove}>
            {remove.label}
          </Button>
        ) : null}
        <Button disabled={busy} pendingAnnouncement={t({ defaultMessage: 'Testing' })} onClick={runTest}>
          {testing ? t({ defaultMessage: 'Testing…' }) : t({ defaultMessage: 'Test connection' })}
        </Button>
        <Button onClick={onCancel} disabled={busy}>
          {t({ defaultMessage: 'Cancel' })}
        </Button>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {saving ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save' })}
        </Button>
      </div>
    </form>
  )
}

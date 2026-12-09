import { Button } from '@ui-sdk/react/button'
import { Checkbox, CheckboxIndicator } from '@ui-sdk/react/checkbox'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { Textarea } from '@ui-sdk/react/textarea'
import { useState, type FormEvent } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { useMutation } from '../../shared/query/index.ts'
import { announceSaved, saveSettings, type ServerSettings } from '../../shared/settings/index.ts'
import { cancelOnEscape } from './inline.ts'
import {
  emptyIncomingRelay,
  incomingRelayDraft,
  incomingRelayErrors,
  incomingRelayInput,
  type IncomingRelayDraft,
  type IncomingRelayErrors,
} from './incomingRelays.ts'
import { t } from '../../shared/i18n/index.ts'

type Props = { settings: ServerSettings; onSaved: (settings: ServerSettings) => void; onDone: () => void }

const MAX_RELAYS = 8

// IncomingRelaysForm sets the servers that receive mail for the domains and hand it on to this one.
export function IncomingRelaysForm({ settings, onSaved, onDone }: Props) {
  const [drafts, setDrafts] = useState<IncomingRelayDraft[]>(() =>
    settings.mail_incoming_relays.length > 0 ? settings.mail_incoming_relays.map(incomingRelayDraft) : [emptyIncomingRelay()],
  )
  const [errors, setErrors] = useState<IncomingRelayErrors[]>([])
  const [formError, setFormError] = useState<string | null>(null)
  const save = useMutation({ mutationFn: saveSettings })

  function change(index: number, next: Partial<IncomingRelayDraft>) {
    setDrafts((current) => current.map((draft, i) => (i === index ? { ...draft, ...next } : draft)))
    setErrors([])
    setFormError(null)
  }

  async function store(list: IncomingRelayDraft[]) {
    const found = list.map((draft, i) => incomingRelayErrors(draft, list.slice(0, i)))
    if (found.some((e) => Object.keys(e).length > 0)) {
      setErrors(found)
      return
    }
    try {
      const result = await save.mutateAsync({ mail_incoming_relays: list.map(incomingRelayInput) })
      onSaved(result.settings)
      announceSaved(
        result,
        list.length > 0
          ? t({ defaultMessage: 'Mail from other servers is now accepted through the relays.' })
          : t({ defaultMessage: 'Mail from other servers arrives directly again.' }),
      )
      onDone()
    } catch (caught) {
      setFormError(errorMessage(caught))
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault()
    store(drafts)
  }

  const busy = save.isPending
  return (
    <form className="form setting-form incoming-relays" onSubmit={submit} onKeyDown={cancelOnEscape(onDone)} noValidate>
      {drafts.map((draft, index) => {
        const error = errors[index] ?? {}
        const label = draft.name.trim() || t({ defaultMessage: 'Relay {number}' }, { number: index + 1 })
        return (
          <fieldset key={index} className="incoming-relay">
            <legend>{label}</legend>
            <Field invalid={error.name ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Name' })}</FieldLabel>
              <Input
                value={draft.name}
                placeholder={t({ defaultMessage: 'Backup server of my provider' })}
                autoComplete="off"
                autoFocus={index === 0}
                onValueChange={(name) => change(index, { name })}
              />
              {error.name ? <FieldError match>{error.name}</FieldError> : null}
            </Field>
            <Field invalid={error.networks ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Addresses it connects from' })}</FieldLabel>
              <Textarea
                rows={2}
                value={draft.networks}
                placeholder={'203.0.113.25\n2001:db8::/48'}
                spellCheck={false}
                onValueChange={(networks) => change(index, { networks })}
              />
              <FieldDescription>
                {t({
                  defaultMessage:
                    'One per line: single addresses or networks your provider gives. Mail from these addresses is judged by the sender the relay names, so enter only the relay’s own.',
                })}
              </FieldDescription>
              {error.networks ? <FieldError match>{error.networks}</FieldError> : null}
            </Field>
            <Field invalid={error.mxHosts ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Its server names for the MX records' })}</FieldLabel>
              <Textarea
                rows={1}
                value={draft.mxHosts}
                placeholder={t({ defaultMessage: 'mx1.provider.example' })}
                spellCheck={false}
                onValueChange={(mxHosts) => change(index, { mxHosts })}
              />
              <FieldDescription>
                {t({ defaultMessage: 'Optional. The DNS records of your domains then point to these names. Leave it empty if the relay gets the mail another way.' })}
              </FieldDescription>
              {error.mxHosts ? <FieldError match>{error.mxHosts}</FieldError> : null}
            </Field>
            <Field className="setting-switch">
              <Checkbox checked={draft.backup} onCheckedChange={(next) => change(index, { backup: next === true })}>
                <CheckboxIndicator />
              </Checkbox>
              <div className="choice-text">
                <FieldLabel>{t({ defaultMessage: 'Only as a backup' })}</FieldLabel>
                <FieldDescription>
                  {t({ defaultMessage: 'Mail goes to this server first; the relay keeps it while this server can’t be reached and hands it on later.' })}
                </FieldDescription>
              </div>
            </Field>
            <div className="form-actions">
              <Button
                data-variant="destructive"
                disabled={busy}
                onClick={() => {
                  setDrafts((current) => current.filter((_, i) => i !== index))
                  setErrors([])
                }}
              >
                {t({ defaultMessage: 'Remove' })}
                <span className="visually-hidden"> {label}</span>
              </Button>
            </div>
          </fieldset>
        )
      })}
      {formError ? (
        <p className="form-error" role="alert">
          {formError}
        </p>
      ) : null}
      <div className="form-actions">
        {drafts.length < MAX_RELAYS ? (
          <Button disabled={busy} onClick={() => setDrafts((current) => [...current, emptyIncomingRelay()])}>
            {t({ defaultMessage: 'Add a relay' })}
          </Button>
        ) : null}
        <Button onClick={onDone} disabled={busy}>
          {t({ defaultMessage: 'Cancel' })}
        </Button>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save' })}
        </Button>
      </div>
    </form>
  )
}

import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Checkbox, CheckboxIndicator } from '@ui-sdk/react/checkbox'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import {
  NumberInput,
  NumberInputControl,
  NumberInputDecrement,
  NumberInputGroup,
  NumberInputIncrement,
} from '@ui-sdk/react/number-input'
import { Radio, RadioGroup, RadioIndicator } from '@ui-sdk/react/radio'
import { Switch, SwitchThumb } from '@ui-sdk/react/switch'
import { Textarea } from '@ui-sdk/react/textarea'
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { AREA } from '../../shared/areas/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { useMutation, useQuery, useQueryClient } from '../../shared/query/index.ts'
import { clearQuery, hrefFor, useSearchParams } from '../../shared/routing/index.ts'
import {
  announceSaved,
  lockedNote,
  normalizeAddress,
  normalizeDomain,
  relayText,
  saveSettings,
  settingsKey,
  settingsQuery,
  validateAddress,
  validateEmail,
  validateMailHost,
  type ServerSettings,
} from '../../shared/settings/index.ts'
import { ErrorState, LoadingState, PageHeader, PageTabs, Section } from '../../shared/ui/index.ts'
import type { ModuleProps } from '../types.ts'
import { cancelOnEscape } from './inline.ts'
import { UpdatesSection } from './UpdatesPage.tsx'
import { ErrorReportsSection } from './ErrorReportsPage.tsx'
import { RelayForm } from './RelayForm.tsx'
import { IncomingRelaysForm } from './IncomingRelaysForm.tsx'
import { incomingRelaysText } from './incomingRelays.ts'
import {
  JUNK_MAX,
  JUNK_MIN,
  MALWARE_LISTS,
  MAX_LISTS,
  hasSpamhausKey,
  spamChange,
  spamDraft,
  validateSpamDraft,
  type ListMode,
  type MalwareList,
  type SpamDraft,
  type SpamErrors,
} from './spamChecks.ts'
import { t } from '../../shared/i18n/index.ts'

type FormProps = { settings: ServerSettings; onSaved: (settings: ServerSettings) => void }
type RowFormProps = FormProps & { onDone: () => void }

const hostLabel = () => t({ defaultMessage: 'Name of the mail server' })
const addressesLabel = () => t({ defaultMessage: 'Addresses of the server' })
const certificateLabel = () => t({ defaultMessage: 'E-mail for certificate notices' })

function MailHostForm({ settings, onSaved, onDone }: RowFormProps) {
  const [draft, setDraft] = useState(settings.mail_host)
  const [error, setError] = useState<string | null>(null)
  const saveMailHost = useMutation({ mutationFn: saveSettings })

  async function save() {
    const host = normalizeDomain(draft)
    const problem = validateMailHost(host)
    if (problem) {
      setError(problem)
      return
    }
    if (host === settings.mail_host) {
      onDone()
      return
    }
    if (settings.mail_host) {
      const yes = await confirm({
        title: host ? t({ defaultMessage: 'Rename the mail server to {host}?' }, { host }) : t({ defaultMessage: 'Remove the name of the mail server?' }),
        description: host
          ? t({ defaultMessage: 'Mail programs and the DNS records of your domains have to use the new name. Mail for domains whose records still name the old one may not arrive.' })
          : t({ defaultMessage: 'Without a name, no domain starts receiving mail here.' }),
        confirmLabel: host ? t({ defaultMessage: 'Rename mail server' }) : t({ defaultMessage: 'Remove name' }),
        cancelLabel: t({ defaultMessage: 'Cancel' }),
      })
      if (!yes) return
    }
    try {
      const result = await saveMailHost.mutateAsync({ mail_host: host })
      setDraft(result.settings.mail_host)
      onSaved(result.settings)
      announceSaved(result, host ? t({ defaultMessage: 'The mail server is now called {host}.' }, { host }) : t({ defaultMessage: 'Removed the name of the mail server.' }))
      onDone()
    } catch (caught) {
      setError(errorMessage(caught))
    }
  }

  return (
    <form className="form setting-form" onSubmit={(event: FormEvent) => event.preventDefault()} onKeyDown={cancelOnEscape(onDone)} noValidate>
      <Field invalid={error ? true : undefined}>
        <FieldLabel className="visually-hidden">{hostLabel()}</FieldLabel>
        <Input
          value={draft}
          placeholder={t({ defaultMessage: 'mail.example.com' })}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          autoFocus
          onValueChange={(value) => {
            setDraft(value)
            setError(null)
          }}
        />
        <FieldDescription>{t({ defaultMessage: 'Use a name of its own, like mail.example.com, that points to this server.' })}</FieldDescription>
        {error ? <FieldError match>{error}</FieldError> : null}
      </Field>
      <div className="form-actions">
        <Button onClick={onDone}>{t({ defaultMessage: 'Cancel' })}</Button>
        <Button type="submit" data-variant="solid" pendingAnnouncement={t({ defaultMessage: 'Saving' })} onClick={save}>
          {t({ defaultMessage: 'Save name' })}
        </Button>
      </div>
    </form>
  )
}

function PostmasterForm({ settings, onSaved, onDone }: RowFormProps) {
  const [draft, setDraft] = useState(settings.postmaster_address)
  const [error, setError] = useState<string | null>(null)
  const savePostmaster = useMutation({ mutationFn: saveSettings })

  async function save() {
    const address = draft.trim().toLowerCase()
    const problem = validateEmail(address)
    if (problem) {
      setError(problem)
      return
    }
    if (address === settings.postmaster_address) {
      onDone()
      return
    }
    try {
      const result = await savePostmaster.mutateAsync({ postmaster_address: address })
      setDraft(result.settings.postmaster_address)
      onSaved(result.settings)
      announceSaved(result, address ? t({ defaultMessage: 'Reports about mail problems go to {address}.' }, { address }) : t({ defaultMessage: 'Removed the postmaster address.' }))
      onDone()
    } catch (caught) {
      setError(errorMessage(caught))
    }
  }

  return (
    <form className="form setting-form" onSubmit={(event: FormEvent) => event.preventDefault()} onKeyDown={cancelOnEscape(onDone)} noValidate>
      <Field invalid={error ? true : undefined}>
        <FieldLabel className="visually-hidden">{t({ defaultMessage: 'Postmaster address' })}</FieldLabel>
        <Input
          type="email"
          value={draft}
          placeholder={t({ defaultMessage: 'you@example.com' })}
          autoComplete="email"
          autoFocus
          onValueChange={(value) => {
            setDraft(value)
            setError(null)
          }}
        />
        <FieldDescription>{t({ defaultMessage: 'Leave it empty to stop forwarding these reports.' })}</FieldDescription>
        {error ? <FieldError match>{error}</FieldError> : null}
      </Field>
      <div className="form-actions">
        <Button onClick={onDone}>{t({ defaultMessage: 'Cancel' })}</Button>
        <Button type="submit" data-variant="solid" pendingAnnouncement={t({ defaultMessage: 'Saving' })} onClick={save}>
          {t({ defaultMessage: 'Save address' })}
        </Button>
      </div>
    </form>
  )
}

// The checking service that connects to the mail ports from outside when an admin asks on the status page.
function validReachURL(value: string): string | null {
  if (value === '') return null
  let url: URL
  try {
    url = new URL(value)
  } catch {
    return t({ defaultMessage: 'Enter an address starting with https://' })
  }
  const local = url.hostname === 'localhost' || url.hostname === '127.0.0.1' || url.hostname === '[::1]'
  if (url.protocol !== 'https:' && !(url.protocol === 'http:' && local)) return t({ defaultMessage: 'Enter an address starting with https://' })
  if (url.username || url.password || url.search || url.hash) return t({ defaultMessage: 'Enter only the address of the checking service.' })
  return null
}

function ReachServiceForm({ settings, onSaved, onDone }: RowFormProps) {
  const [draft, setDraft] = useState(settings.reach_check_url)
  const [error, setError] = useState<string | null>(null)
  const saveService = useMutation({ mutationFn: saveSettings })

  async function save() {
    const address = draft.trim()
    const problem = validReachURL(address)
    if (problem) {
      setError(problem)
      return
    }
    try {
      const result = await saveService.mutateAsync({ reach_check_url: address })
      onSaved(result.settings)
      announceSaved(
        result,
        result.settings.reach_check_url
          ? t({ defaultMessage: 'The ports can be checked from outside on the status page.' })
          : t({ defaultMessage: 'No checking service is set; the ports are not checked from outside.' }),
      )
      onDone()
    } catch (caught) {
      setError(errorMessage(caught))
    }
  }

  return (
    <form className="form setting-form" onSubmit={(event: FormEvent) => event.preventDefault()} onKeyDown={cancelOnEscape(onDone)} noValidate>
      <Field invalid={error ? true : undefined}>
        <FieldLabel className="visually-hidden">{t({ defaultMessage: 'Checking service for the ports' })}</FieldLabel>
        <Input
          type="url"
          value={draft}
          placeholder={t({ defaultMessage: 'https://check.example.org' })}
          autoFocus
          onValueChange={(value) => {
            setDraft(value)
            setError(null)
          }}
        />
        <FieldDescription>
          {t({ defaultMessage: 'A machine elsewhere that runs OwnMail’s checking service. Leave it empty to not check from outside.' })}
        </FieldDescription>
        {error ? <FieldError match>{error}</FieldError> : null}
      </Field>
      <div className="form-actions">
        <Button onClick={onDone}>{t({ defaultMessage: 'Cancel' })}</Button>
        <Button type="submit" data-variant="solid" pendingAnnouncement={t({ defaultMessage: 'Saving' })} onClick={save}>
          {t({ defaultMessage: 'Save service' })}
        </Button>
      </div>
    </form>
  )
}

// Where test messages of the deliverability check go: a service that answers each one automatically.
function CheckServiceForm({ settings, onSaved, onDone }: RowFormProps) {
  const [draft, setDraft] = useState(settings.mail_check_service_default ? '' : settings.mail_check_service)
  const [error, setError] = useState<string | null>(null)
  const saveService = useMutation({ mutationFn: saveSettings })

  async function save() {
    const address = draft.trim().toLowerCase()
    const problem = validateEmail(address)
    if (problem) {
      setError(problem)
      return
    }
    try {
      const result = await saveService.mutateAsync({ mail_check_service: address })
      onSaved(result.settings)
      announceSaved(
        result,
        result.settings.mail_check_service_default
          ? t({ defaultMessage: 'Test messages go to the built-in checking service.' })
          : t({ defaultMessage: 'Test messages go to {mail_check_service}.' }, { mail_check_service: result.settings.mail_check_service }),
      )
      onDone()
    } catch (caught) {
      setError(errorMessage(caught))
    }
  }

  return (
    <form className="form setting-form" onSubmit={(event: FormEvent) => event.preventDefault()} onKeyDown={cancelOnEscape(onDone)} noValidate>
      <Field invalid={error ? true : undefined}>
        <FieldLabel className="visually-hidden">{t({ defaultMessage: 'Checking service' })}</FieldLabel>
        <Input
          type="email"
          value={draft}
          placeholder={t({ defaultMessage: 'check-auth@verifier.port25.com' })}
          autoFocus
          onValueChange={(value) => {
            setDraft(value)
            setError(null)
          }}
        />
        <FieldDescription>
          {t({ defaultMessage: 'The service must answer each message automatically with its results. Leave it empty for the built-in one.' })}
        </FieldDescription>
        {error ? <FieldError match>{error}</FieldError> : null}
      </Field>
      <div className="form-actions">
        <Button onClick={onDone}>{t({ defaultMessage: 'Cancel' })}</Button>
        <Button type="submit" data-variant="solid" pendingAnnouncement={t({ defaultMessage: 'Saving' })} onClick={save}>
          {t({ defaultMessage: 'Save service' })}
        </Button>
      </div>
    </form>
  )
}

// Always open on the page: four settings that belong together, saved at once. The page gives it a new key
// whenever the saved settings change, so it starts again from them.
function SpamChecksForm({ settings, onSaved }: FormProps) {
  const [draft, setDraft] = useState<SpamDraft>(() => spamDraft(settings))
  const [errors, setErrors] = useState<SpamErrors>({})
  const [formError, setFormError] = useState<string | null>(null)
  const saveSpamChecks = useMutation({ mutationFn: saveSettings })
  const change = spamChange(draft, settings)
  const unchanged = Object.keys(change).length === 0

  function update(next: Partial<SpamDraft>) {
    setDraft((current) => ({ ...current, ...next }))
    setErrors({})
    setFormError(null)
  }

  function undo() {
    setDraft(spamDraft(settings))
    setErrors({})
    setFormError(null)
  }

  async function save() {
    const problems = validateSpamDraft(draft)
    if (problems.lists || problems.junkScore) {
      setErrors(problems)
      return
    }
    if (unchanged) return
    try {
      const result = await saveSpamChecks.mutateAsync(change)
      onSaved(result.settings)
      announceSaved(result, t({ defaultMessage: 'Saved the spam checks.' }))
    } catch (caught) {
      setFormError(errorMessage(caught))
    }
  }

  return (
    <form className="form spam-checks" onSubmit={(event: FormEvent) => event.preventDefault()} noValidate>
      <Field>
        <FieldLabel>{t({ defaultMessage: 'Lists of known spam senders' })}</FieldLabel>
        <FieldDescription>{t({ defaultMessage: 'Mail from servers on these lists is turned away or counts towards Junk.' })}</FieldDescription>
        <RadioGroup value={draft.mode} onValueChange={(value) => value && update({ mode: value as ListMode })}>
          <Field>
            <Radio value="default">
              <RadioIndicator />
            </Radio>
            <div className="choice-text">
              <FieldLabel>{t({ defaultMessage: 'Use the recommended list' })}</FieldLabel>
              <FieldDescription>{t({ defaultMessage: 'The list most mail servers use.' })}</FieldDescription>
            </div>
          </Field>
          <Field>
            <Radio value="own">
              <RadioIndicator />
            </Radio>
            <div className="choice-text">
              <FieldLabel>{t({ defaultMessage: 'Use my own lists' })}</FieldLabel>
              <FieldDescription>{t({ defaultMessage: 'Up to {count} lists, one name per line.' }, { count: MAX_LISTS })}</FieldDescription>
            </div>
          </Field>
          <Field>
            <Radio value="off">
              <RadioIndicator />
            </Radio>
            <div className="choice-text">
              <FieldLabel>{t({ defaultMessage: "Don't check" })}</FieldLabel>
              <FieldDescription>{t({ defaultMessage: "Mail isn't compared against any list." })}</FieldDescription>
            </div>
          </Field>
        </RadioGroup>
      </Field>
      {draft.mode === 'own' ? (
        <Field invalid={errors.lists ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'Lists' })}</FieldLabel>
          <Textarea
            value={draft.lists}
            rows={3}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            placeholder={t({ defaultMessage: 'zen.spamhaus.org' })}
            onValueChange={(value) => update({ lists: value })}
          />
          <FieldDescription>
            {t({ defaultMessage: 'If you have a free Spamhaus key, enter your key followed by .zen.dq.spamhaus.net. The key is kept secret and shown as ••••.' })}
          </FieldDescription>
          {errors.lists ? <FieldError match>{errors.lists}</FieldError> : null}
        </Field>
      ) : null}
      <Field invalid={errors.junkScore ? true : undefined}>
        <FieldLabel>{t({ defaultMessage: 'Points for Junk' })}</FieldLabel>
        <NumberInput
          value={draft.junkScore}
          min={JUNK_MIN}
          max={JUNK_MAX}
          step={0.5}
          format={{ useGrouping: false, maximumFractionDigits: 1 }}
          onValueChange={(value) => update({ junkScore: value })}
        >
          <NumberInputGroup>
            <NumberInputDecrement aria-label={t({ defaultMessage: 'Fewer points' })} />
            <NumberInputControl />
            <NumberInputIncrement aria-label={t({ defaultMessage: 'More points' })} />
          </NumberInputGroup>
        </NumberInput>
        <FieldDescription>
          {t({ defaultMessage: "Every sign of spam adds points, like a sender that can't be checked or a server on a list. Mail with this many points goes to the Junk folder instead of the inbox. Fewer points catch more spam, but also more wanted mail. Usually 5." })}
        </FieldDescription>
        {errors.junkScore ? <FieldError match>{errors.junkScore}</FieldError> : null}
      </Field>
      <Field className="setting-switch">
        <Switch checked={draft.greylisting} onCheckedChange={(next) => update({ greylisting: next === true })}>
          <SwitchThumb />
        </Switch>
        <div className="choice-text">
          <FieldLabel>{t({ defaultMessage: 'Hold back first mail from unknown servers' })}</FieldLabel>
          <FieldDescription>
            {t({
              defaultMessage:
                "The first message from a server that can't show it may send for its domain is accepted only when it tries again. Real mail servers do that on their own, so such mail arrives some minutes later; much spam never comes back.",
            })}
          </FieldDescription>
        </div>
      </Field>
      <MalwareListsChoice
        value={draft.malwareLists}
        spamhausKey={hasSpamhausKey(draft)}
        onChange={(malwareLists) => update({ malwareLists })}
      />
      {formError ? (
        <Field invalid>
          <FieldError match>{formError}</FieldError>
        </Field>
      ) : null}
      <div className="form-actions">
        {unchanged ? null : <Button onClick={undo}>{t({ defaultMessage: 'Undo changes' })}</Button>}
        <Button type="submit" data-variant="solid" disabled={unchanged} pendingAnnouncement={t({ defaultMessage: 'Saving' })} onClick={save}>
          {t({ defaultMessage: 'Save spam checks' })}
        </Button>
      </div>
    </form>
  )
}

// The lists of known malware. Only a fingerprint of each attachment is sent to them, never the mail. Spamhaus' list
// can only be chosen with the Spamhaus key in the spam lists above; once chosen, it stays chosen without one, with
// a note that it isn't asked.
function MalwareListsChoice({
  value,
  spamhausKey,
  onChange,
}: {
  value: readonly MalwareList[]
  spamhausKey: boolean
  onChange: (lists: MalwareList[]) => void
}) {
  const info = (list: MalwareList) =>
    list === 'cymru'
      ? {
          label: t({ defaultMessage: 'Team Cymru' }),
          description: t({ defaultMessage: 'Free for private and other non-commercial use. Businesses need an agreement with Team Cymru.' }),
        }
      : {
          label: t({ defaultMessage: 'Spamhaus' }),
          description: spamhausKey
            ? t({ defaultMessage: 'Needs a paid Spamhaus subscription; uses your Spamhaus key from the lists above.' })
            : t({ defaultMessage: 'Needs a paid Spamhaus subscription and your Spamhaus key in your own lists above.' }),
        }
  return (
    <fieldset className="malware-lists">
      <legend>{t({ defaultMessage: 'Lists of known malware' })}</legend>
      <p className="malware-lists-note">
        {t({
          defaultMessage:
            'Attachments of mail that comes in and of mail your mailboxes send are compared with these lists. Only a fingerprint of each attachment is sent to them, never the mail. Mail with known malware is turned away.',
        })}
      </p>
      {MALWARE_LISTS.map((list) => {
        const checked = value.includes(list)
        const disabled = list === 'spamhaus' && !spamhausKey && !checked
        return (
          <Field key={list} className="setting-switch" disabled={disabled}>
            <Checkbox
              checked={checked}
              disabled={disabled}
              onCheckedChange={(next) =>
                onChange(MALWARE_LISTS.filter((l) => (l === list ? next === true : value.includes(l))))
              }
            >
              <CheckboxIndicator />
            </Checkbox>
            <div className="choice-text">
              <FieldLabel>{info(list).label}</FieldLabel>
              <FieldDescription>{info(list).description}</FieldDescription>
              {list === 'spamhaus' && checked && !spamhausKey ? (
                <FieldDescription className="malware-lists-warning">
                  {t({ defaultMessage: "Without your Spamhaus key in the lists above, this list isn't asked." })}
                </FieldDescription>
              ) : null}
            </div>
          </Field>
        )
      })}
    </fieldset>
  )
}

type RowProps = {
  label: string
  // Given when editing is also started from outside, like a link to Settings.
  editing?: boolean
  onEditingChange?: (editing: boolean) => void
  description: string
  locked?: boolean
  children: ReactNode
  form: (onDone: () => void) => ReactNode
}

/** One setting: its current value on the page, changed right there in place of the value. */
function SettingRow({ label, description, locked, children, form, ...control }: RowProps) {
  const [ownEditing, setOwnEditing] = useState(false)
  const editing = (control.editing ?? ownEditing) && !locked
  const setEditing = control.onEditingChange ?? setOwnEditing
  const change = useRef<HTMLButtonElement>(null)
  const wasEditing = useRef(editing)
  useEffect(() => {
    // Back from the form, the focus returns to the row's button instead of the start of the page.
    if (wasEditing.current && !editing) change.current?.focus()
    wasEditing.current = editing
  }, [editing])
  return (
    <li className="mail-setting" data-editing={editing ? '' : undefined}>
      <div className="mail-setting-main">
        <h3>{label}</h3>
        {editing ? null : <div className="mail-setting-value">{children}</div>}
        <p className="muted">{locked ? lockedNote() : description}</p>
        {editing ? form(() => setEditing(false)) : null}
      </div>
      {locked || editing ? null : (
        <Button ref={change} onClick={() => setEditing(true)}>
          {t({ defaultMessage: 'Change' })}<span className="visually-hidden"> {label.toLowerCase()}</span>
        </Button>
      )}
    </li>
  )
}

// One address per line; the addresses the server found itself are offered when none are saved.
function AddressesForm({ settings, onSaved, onDone }: RowFormProps) {
  const suggested = settings.detected_ips.filter((detected) => detected.public).map((detected) => detected.ip)
  const [draft, setDraft] = useState((settings.server_ips.length > 0 ? settings.server_ips : suggested).join('\n'))
  const [error, setError] = useState<string | null>(null)
  const saveAddresses = useMutation({ mutationFn: saveSettings })

  async function save() {
    const addresses: string[] = []
    for (const line of draft.split(/[\s,]+/)) {
      if (!line.trim()) continue
      const problem = validateAddress(line, addresses)
      if (problem) {
        setError(`${line.trim()}: ${problem}`)
        return
      }
      addresses.push(normalizeAddress(line))
    }
    try {
      const result = await saveAddresses.mutateAsync({ server_ips: addresses })
      onSaved(result.settings)
      announceSaved(result, addresses.length > 0 ? t({ defaultMessage: 'Saved the addresses of the server.' }) : t({ defaultMessage: 'Removed the addresses of the server.' }))
      onDone()
    } catch (caught) {
      setError(errorMessage(caught))
    }
  }

  return (
    <form className="form setting-form" onSubmit={(event: FormEvent) => event.preventDefault()} onKeyDown={cancelOnEscape(onDone)} noValidate>
      <Field invalid={error ? true : undefined}>
        <FieldLabel className="visually-hidden">{addressesLabel()}</FieldLabel>
        <Textarea
          value={draft}
          rows={3}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          placeholder="203.0.113.5"
          autoFocus
          onValueChange={(value) => {
            setDraft(value)
            setError(null)
          }}
        />
        <FieldDescription>
          {t({ defaultMessage: 'One address per line, the ones the internet reaches this server at. Behind a router or a proxy, these are not the addresses the server sees itself.' })}
        </FieldDescription>
        {error ? <FieldError match>{error}</FieldError> : null}
      </Field>
      {settings.detected_ips.length > 0 ? (
        <p className="muted detected-addresses">
          {t(
            { defaultMessage: 'Found on this server: {addresses}' },
            {
              addresses: settings.detected_ips
                .map((detected) => (detected.public ? detected.ip : t({ defaultMessage: '{address} (private)' }, { address: detected.ip })))
                .join(', '),
            },
          )}
        </p>
      ) : null}
      <div className="form-actions">
        <Button onClick={onDone}>{t({ defaultMessage: 'Cancel' })}</Button>
        <Button type="submit" data-variant="solid" pendingAnnouncement={t({ defaultMessage: 'Saving' })} onClick={save}>
          {t({ defaultMessage: 'Save addresses' })}
        </Button>
      </div>
    </form>
  )
}

function CertificateEmailForm({ settings, onSaved, onDone }: RowFormProps) {
  const [draft, setDraft] = useState(settings.acme_email)
  const [error, setError] = useState<string | null>(null)
  const saveEmail = useMutation({ mutationFn: saveSettings })

  async function save() {
    const email = draft.trim()
    const problem = validateEmail(email)
    if (problem) {
      setError(problem)
      return
    }
    if (email === settings.acme_email) {
      onDone()
      return
    }
    try {
      const result = await saveEmail.mutateAsync({ acme_email: email })
      onSaved(result.settings)
      announceSaved(result, email ? t({ defaultMessage: 'Saved the e-mail for certificate notices.' }) : t({ defaultMessage: 'Removed the e-mail for certificate notices.' }))
      onDone()
    } catch (caught) {
      setError(errorMessage(caught))
    }
  }

  return (
    <form className="form setting-form" onSubmit={(event: FormEvent) => event.preventDefault()} onKeyDown={cancelOnEscape(onDone)} noValidate>
      <Field invalid={error ? true : undefined}>
        <FieldLabel className="visually-hidden">{certificateLabel()}</FieldLabel>
        <Input
          type="email"
          value={draft}
          placeholder={t({ defaultMessage: 'you@example.com' })}
          autoComplete="email"
          autoFocus
          onValueChange={(value) => {
            setDraft(value)
            setError(null)
          }}
        />
        <FieldDescription>{t({ defaultMessage: 'Optional. Leave it empty to get no notices.' })}</FieldDescription>
        {error ? <FieldError match>{error}</FieldError> : null}
      </Field>
      <div className="form-actions">
        <Button onClick={onDone}>{t({ defaultMessage: 'Cancel' })}</Button>
        <Button type="submit" data-variant="solid" pendingAnnouncement={t({ defaultMessage: 'Saving' })} onClick={save}>
          {t({ defaultMessage: 'Save e-mail' })}
        </Button>
      </div>
    </form>
  )
}

const certificateText = (): Record<string, string> => ({
  acme: t({ defaultMessage: 'Requested and renewed automatically once the name points to this server.' }),
  internal: t({ defaultMessage: "The server's own certificate. Mail programs warn about it until a trusted one is used." }),
  files: t({ defaultMessage: 'Read from files given when the server starts.' }),
  auto: t({ defaultMessage: 'Read from files given when the server starts. While they are missing or out of date, requested and renewed automatically once the name points to this server.' }),
})

function SettingsForms({ settings, onSaved }: FormProps) {
  const wanted = useSearchParams().get('edit')
  const [nameEditing, setNameEditing] = useState(false)
  // A link from another page (?edit=name) opens the field that names the mail server.
  const [seen, setSeen] = useState<string | null>(null)
  if (wanted !== seen) {
    setSeen(wanted)
    if (wanted === 'name' && !settings.mail_host_locked) setNameEditing(true)
  }
  useEffect(() => {
    if (wanted) clearQuery()
  }, [wanted])

  return (
    <>
      <Section title={t({ defaultMessage: 'Mail server' })} description={t({ defaultMessage: 'How the mail server is called and where other servers find it.' })}>
        <ul className="mail-settings" aria-label={t({ defaultMessage: 'Mail server' })}>
          <SettingRow
            label={hostLabel()}
            description={t({ defaultMessage: 'Mail programs connect to this name, and the mail records of your domains point to it.' })}
            locked={settings.mail_host_locked}
            editing={nameEditing}
            onEditingChange={setNameEditing}
            form={(onDone) => <MailHostForm settings={settings} onSaved={onSaved} onDone={onDone} />}
          >
            {settings.mail_host ? <code>{settings.mail_host}</code> : <span>{t({ defaultMessage: 'Not set yet. No domain receives mail until it is.' })}</span>}
          </SettingRow>
          <SettingRow
            label={addressesLabel()}
            description={t({ defaultMessage: 'The name of the mail server points to these. They also appear in the records your domains need.' })}
            locked={settings.server_ips_locked}
            form={(onDone) => <AddressesForm settings={settings} onSaved={onSaved} onDone={onDone} />}
          >
            {settings.server_ips.length > 0 ? (
              <code>{settings.server_ips.join(', ')}</code>
            ) : (
              <span>{t({ defaultMessage: 'Not set. The records to enter then leave the addresses out.' })}</span>
            )}
          </SettingRow>
          <SettingRow
            label={t({ defaultMessage: 'Postmaster address' })}
            description={t({ defaultMessage: 'Other mail servers send reports about problems to postmaster@ and abuse@; they go on to this address.' })}
            form={(onDone) => <PostmasterForm settings={settings} onSaved={onSaved} onDone={onDone} />}
          >
            {settings.postmaster_address ? <span>{settings.postmaster_address}</span> : <span>{t({ defaultMessage: 'Not set' })}</span>}
          </SettingRow>
        </ul>
      </Section>
      <Section title={t({ defaultMessage: 'Receiving' })} description={t({ defaultMessage: 'How mail from other mail servers reaches this one.' })}>
        <ul className="mail-settings" aria-label={t({ defaultMessage: 'Receiving' })}>
          <SettingRow
            label={t({ defaultMessage: 'Relays for incoming mail' })}
            description={t({
              defaultMessage:
                "Where incoming mail can't reach this server directly (some internet providers block it at home), or to keep mail while it is down, another server can receive it and hand it on. Only the addresses entered here may do that.",
            })}
            form={(onDone) => <IncomingRelaysForm settings={settings} onSaved={onSaved} onDone={onDone} />}
          >
            <span>{incomingRelaysText(settings.mail_incoming_relays)}</span>
          </SettingRow>
        </ul>
      </Section>
      <Section title={t({ defaultMessage: 'Sending' })} description={t({ defaultMessage: 'How mail from your domains reaches other mail servers.' })}>
        <ul className="mail-settings" aria-label={t({ defaultMessage: 'Sending' })}>
          <SettingRow
            label={t({ defaultMessage: 'Relay for outgoing mail' })}
            description={t({ defaultMessage: "Some hosting providers block the port mail servers send on. Then a mail provider's server can send the mail on for this one. Add that provider's servers to the SPF record of each domain, as the provider describes." })}
            form={(onDone) => <RelayForm settings={settings} onSaved={onSaved} onDone={onDone} />}
          >
            <span>{relayText(settings.mail_relay)}</span>
          </SettingRow>
          <SettingRow
            label={t({ defaultMessage: 'Checking service for test messages' })}
            description={t({ defaultMessage: "A domain's settings can send a test message here; the service answers with how the message was received." })}
            form={(onDone) => <CheckServiceForm settings={settings} onSaved={onSaved} onDone={onDone} />}
          >
            <span>
              {settings.mail_check_service}
              {settings.mail_check_service_default ? ' ' + t({ defaultMessage: '(built in)' }) : ''}
            </span>
          </SettingRow>
          <SettingRow
            label={t({ defaultMessage: 'Checking service for the ports' })}
            description={t({ defaultMessage: 'Server status can ask it to connect to the mail ports from outside. It gets only the name of this server, when you start the check.' })}
            locked={settings.reach_check_off}
            form={(onDone) => <ReachServiceForm settings={settings} onSaved={onSaved} onDone={onDone} />}
          >
            {settings.reach_check_off ? (
              <span>{t({ defaultMessage: 'Turned off on this server' })}</span>
            ) : settings.reach_check_url ? (
              <code>{settings.reach_check_url}</code>
            ) : (
              <span>{t({ defaultMessage: 'Not set' })}</span>
            )}
          </SettingRow>
        </ul>
      </Section>
      <Section title={t({ defaultMessage: 'Spam checks' })} description={t({ defaultMessage: 'How incoming mail is checked before it reaches a mailbox.' })}>
        <SpamChecksForm key={JSON.stringify(spamDraft(settings))} settings={settings} onSaved={onSaved} />
      </Section>
      <Section title={t({ defaultMessage: 'Certificate' })} description={t({ defaultMessage: 'Keeps connections of mail programs and other mail servers private.' })}>
        <ul className="mail-settings" aria-label={t({ defaultMessage: 'Certificate' })}>
          <li className="mail-setting">
            <div className="mail-setting-main">
              <h3>{t({ defaultMessage: 'How it is issued' })}</h3>
              <p>{certificateText()[settings.tls_mode] ?? t({ defaultMessage: 'Set when the server starts.' })}</p>
              <p className="muted">{t({ defaultMessage: 'Set when the server starts.' })}</p>
            </div>
          </li>
          {settings.tls_mode === 'acme' || settings.tls_mode === 'auto' ? (
            <SettingRow
              label={certificateLabel()}
              description={t({ defaultMessage: 'The service that issues the certificate may write to this address, for example before it expires.' })}
              locked={settings.acme_email_locked}
              form={(onDone) => <CertificateEmailForm settings={settings} onSaved={onSaved} onDone={onDone} />}
            >
              {settings.acme_email ? <span>{settings.acme_email}</span> : <span>{t({ defaultMessage: 'Not set' })}</span>}
            </SettingRow>
          ) : null}
        </ul>
      </Section>
    </>
  )
}

function ServerSettingsTab() {
  const settings = useQuery(settingsQuery)
  const queryClient = useQueryClient()
  const onSaved = (next: ServerSettings) => queryClient.setQueryData(settingsKey, next)
  return (
    <>
      {settings.status === 'pending' ? <LoadingState label={t({ defaultMessage: 'Loading settings…' })} /> : null}
      {settings.status === 'error' ? (
        <ErrorState title={t({ defaultMessage: "Couldn't load the settings" })} message={errorMessage(settings.error)} onRetry={() => settings.refetch()} />
      ) : null}
      {settings.status === 'success' ? <SettingsForms settings={settings.data} onSaved={onSaved} /> : null}
    </>
  )
}

export function SettingsPage({ segments }: ModuleProps) {
  const tab = segments[0] === 'updates' ? 'updates' : segments[0] === 'error-reports' ? 'error-reports' : 'server'
  const titles = {
    server: AREA.settings,
    updates: t({ defaultMessage: 'Updates · {settings}' }, { settings: AREA.settings }),
    'error-reports': t({ defaultMessage: 'Error reports · {settings}' }, { settings: AREA.settings }),
  }
  usePageTitle(titles[tab])
  const descriptions = {
    server: t({ defaultMessage: "The mail server's name, addresses, spam checks and certificate." }),
    updates: t({ defaultMessage: 'The version of OwnMail, new versions and how this server updates.' }),
    'error-reports': t({ defaultMessage: 'Whether OwnMail tells its developers when something goes wrong.' }),
  }

  return (
    <>
      <PageHeader title={AREA.settings} description={descriptions[tab]} />
      <PageTabs
        label={t({ defaultMessage: 'Pages of the settings' })}
        current={tab}
        tabs={[
          { id: 'server', label: t({ defaultMessage: 'Mail server' }), href: hrefFor('settings') },
          { id: 'updates', label: t({ defaultMessage: 'Updates' }), href: hrefFor('settings', 'updates') },
          { id: 'error-reports', label: t({ defaultMessage: 'Error reports' }), href: hrefFor('settings', 'error-reports') },
        ]}
      />
      {tab === 'updates' ? <UpdatesSection /> : tab === 'error-reports' ? <ErrorReportsSection /> : <ServerSettingsTab />}
    </>
  )
}

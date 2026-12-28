import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { Radio, RadioGroup, RadioIndicator } from '@ui-sdk/react/radio'
import { useState, type FormEvent } from 'react'
import { ApiError, errorMessage } from '../shared/api/index.ts'
import { usePageTitle } from '../shared/hooks/index.ts'
import { useMutation } from '../shared/query/index.ts'
import {
  completeSetup,
  loadSession,
  needsHttps,
  PASSWORD_MIN,
  validateEmail,
  validatePasswordPair,
} from '../shared/session/index.ts'
import { guideHref } from '../shared/routing/index.ts'
import { HttpsNotice, PasswordField } from '../shared/ui/index.ts'
import { Brand } from './Brand.tsx'
import { FormattedMessage, LanguageSwitch, t } from '../shared/i18n/index.ts'

type Errors = { code?: string; email?: string; password?: string; repeat?: string; reports?: string; form?: string }

// errorReportsOffered: this server can send anonymous error reports, so the person setting it up chooses; nothing
// is chosen for them.
export function SetupScreen({ errorReportsOffered = false }: { errorReportsOffered?: boolean }) {
  const [code, setCode] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [repeat, setRepeat] = useState('')
  const [reports, setReports] = useState<'on' | 'off' | ''>('')
  const [errors, setErrors] = useState<Errors>({})
  const [busy, setBusy] = useState(false)
  const createAdmin = useMutation({
    mutationFn: (input: { code: string; email: string; password: string; reports?: boolean }) =>
      completeSetup(input.code, input.email, input.password, input.reports),
  })
  usePageTitle(t({ defaultMessage: 'Set up' }))

  function clear(field: keyof Errors) {
    setErrors((current) => ({ ...current, [field]: undefined, form: undefined }))
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const next: Errors = {}
    if (!code.trim()) next.code = t({ defaultMessage: 'Enter the setup code.' })
    const emailError = validateEmail(email)
    if (emailError) next.email = emailError
    Object.assign(next, validatePasswordPair(password, repeat))
    if (errorReportsOffered && !reports) next.reports = t({ defaultMessage: 'Choose whether to send error reports.' })
    if (next.code || next.email || next.password || next.repeat || next.reports) {
      setErrors(next)
      return
    }
    setErrors({})
    setBusy(true)
    try {
      await createAdmin.mutateAsync({
        code: code.trim(),
        email: email.trim(),
        password,
        reports: errorReportsOffered ? reports === 'on' : undefined,
      })
    } catch (caught) {
      if (caught instanceof ApiError && caught.status === 409) {
        await loadSession(t({ defaultMessage: 'This mail server is already set up. Sign in to continue.' }))
        return
      }
      setErrors({ form: errorMessage(caught) })
      setBusy(false)
    }
  }

  return (
    <div className="gate">
      <form className="gate-card" onSubmit={submit} noValidate>
        <div className="gate-head">
          <Brand />
          <h1>{t({ defaultMessage: 'Set up your mail server' })}</h1>
          <p className="muted">
            <FormattedMessage
              defaultMessage="Create the first administrator. The one-time setup code was written to the server's log when it started: look for it next to <code>setup_code</code> in the log."
              values={{ code: (chunks) => <code>{chunks}</code> }}
            />
          </p>
        </div>
        {needsHttps() ? <HttpsNotice testSetup /> : null}
        <div className="form">
          <Field name="setup-code" invalid={errors.code ? true : undefined}>
            <FieldLabel>{t({ defaultMessage: 'Setup code' })}</FieldLabel>
            <Input
              value={code}
              autoComplete="off"
              autoCapitalize="characters"
              spellCheck={false}
              autoFocus
              onValueChange={(value) => {
                setCode(value)
                clear('code')
              }}
            />
            {errors.code ? <FieldError match>{errors.code}</FieldError> : null}
          </Field>
          <Field name="email" invalid={errors.email ? true : undefined}>
            <FieldLabel>{t({ defaultMessage: 'Your e-mail address' })}</FieldLabel>
            <Input
              type="email"
              value={email}
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              onValueChange={(value) => {
                setEmail(value)
                clear('email')
              }}
            />
            <FieldDescription>{t({ defaultMessage: 'You sign in with this. It can be an address somewhere else.' })}</FieldDescription>
            {errors.email ? <FieldError match>{errors.email}</FieldError> : null}
          </Field>
          <PasswordField
            name="password"
            label={t({ defaultMessage: 'Password' })}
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
            label={t({ defaultMessage: 'Repeat password' })}
            autoComplete="new-password"
            value={repeat}
            error={errors.repeat}
            onValueChange={(value) => {
              setRepeat(value)
              clear('repeat')
            }}
          />
          {errorReportsOffered ? (
            <Field name="error-reports" invalid={errors.reports ? true : undefined}>
              <FieldLabel>{t({ defaultMessage: 'Error reports' })}</FieldLabel>
              <FieldDescription>
                {t({
                  defaultMessage:
                    'When something goes wrong inside OwnMail, it can tell its developers where in the program it happened. Nothing about your mail, your domains or the people using this server is sent. You can change this later in the settings.',
                })}{' '}
                <a href={guideHref('ErrorReports')} target="_blank" rel="noreferrer">
                  {t({ defaultMessage: 'What is sent' })}
                </a>
              </FieldDescription>
              <RadioGroup
                value={reports || null}
                onValueChange={(value) => {
                  setReports(value === 'on' || value === 'off' ? value : '')
                  clear('reports')
                }}
              >
                <Field>
                  <Radio value="on">
                    <RadioIndicator />
                  </Radio>
                  <div className="choice-text">
                    <FieldLabel>{t({ defaultMessage: 'Send anonymous error reports' })}</FieldLabel>
                  </div>
                </Field>
                <Field>
                  <Radio value="off">
                    <RadioIndicator />
                  </Radio>
                  <div className="choice-text">
                    <FieldLabel>{t({ defaultMessage: 'Don’t send error reports' })}</FieldLabel>
                  </div>
                </Field>
              </RadioGroup>
              {errors.reports ? <FieldError match>{errors.reports}</FieldError> : null}
            </Field>
          ) : null}
          {errors.form ? (
            <p className="form-error" role="alert">
              {errors.form}
            </p>
          ) : null}
          <Button type="submit" data-variant="solid" disabled={busy}>
            {busy ? t({ defaultMessage: 'Setting up…' }) : t({ defaultMessage: 'Create administrator' })}
          </Button>
        </div>
        <div className="gate-language">
          <LanguageSwitch />
        </div>
      </form>
    </div>
  )
}

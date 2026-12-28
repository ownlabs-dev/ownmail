import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { useState, type FormEvent, type ReactNode } from 'react'
import { BrandMark } from '../app/Brand.tsx'
import { useMutation } from '../shared/query/index.ts'
import { HttpsNotice, PasswordField } from '../shared/ui/index.ts'
import { AccountError, accountErrorMessage, CODE_NEEDED, signIn, verifySignIn, type Me } from './api.ts'
import { signInErrors, type SignInErrors } from './rules.ts'
import { LanguageSwitch, t } from '../shared/i18n/index.ts'

type SignInProps = {
  host: string
  notice: string | null
  onSignedIn: (me: Me) => void
  // Another heading and introduction, e.g. when a program asks to be connected.
  title?: string
  lead?: ReactNode
}

// Signing in to the mailbox area: the password, and with two-factor sign-in on a code next. A program asking
// to be connected signs in here too, so it gets the same second step.
export function SignInForm(props: SignInProps) {
  // Set once the password was right and a code is needed next.
  const [codeNeeded, setCodeNeeded] = useState(false)
  const [expired, setExpired] = useState<string | null>(null)
  if (codeNeeded) {
    return (
      <CodeForm
        host={props.host}
        onSignedIn={props.onSignedIn}
        onExpired={(message) => {
          setExpired(message)
          setCodeNeeded(false)
        }}
        onBack={() => setCodeNeeded(false)}
      />
    )
  }
  return (
    <PasswordForm
      {...props}
      notice={expired ?? props.notice}
      onCodeNeeded={() => {
        setExpired(null)
        setCodeNeeded(true)
      }}
    />
  )
}

function PasswordForm({
  host,
  notice,
  onSignedIn,
  title = t({ defaultMessage: 'Sign in to your mailbox' }),
  lead,
  onCodeNeeded,
}: SignInProps & { onCodeNeeded: () => void }) {
  const [address, setAddress] = useState('')
  const [password, setPassword] = useState('')
  const [errors, setErrors] = useState<SignInErrors>({})
  const [busy, setBusy] = useState(false)
  // Sends the password: not kept after the answer.
  const startSession = useMutation({
    mutationFn: ({ address, password }: { address: string; password: string }) => signIn(address, password),
    gcTime: 0,
  })

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const found = signInErrors(address, password)
    if (found.address || found.password) {
      setErrors(found)
      return
    }
    setErrors({})
    setBusy(true)
    try {
      const answer = await startSession.mutateAsync({ address: address.trim(), password })
      if (answer === CODE_NEEDED) onCodeNeeded()
      else onSignedIn(answer)
    } catch (error) {
      setErrors({ form: accountErrorMessage(error) })
      setBusy(false)
    }
  }

  return (
    <div className="gate">
      <form className="gate-card" onSubmit={submit} noValidate>
        <div className="gate-head">
          <span className="brand">
            <BrandMark />
            {host}
          </span>
          <h1>{title}</h1>
          {lead ?? (
            <p className="muted">
              {t({ defaultMessage: 'Change your password, create passwords for your phone and mail programs, and see how much room your mail takes.' })}
            </p>
          )}
          {/* This area refuses every sign-in from an http:// page. */}
          {globalThis.location?.protocol === 'http:' ? (
            <HttpsNotice />
          ) : notice ? (
            <p className="notice" role="status">
              {notice}
            </p>
          ) : null}
        </div>
        <Field name="address" invalid={errors.address ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'E-mail address' })}</FieldLabel>
          <Input
            type="email"
            value={address}
            autoComplete="username"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            onValueChange={(value) => {
              setAddress(value)
              setErrors({})
            }}
          />
          {errors.address ? <FieldError match>{errors.address}</FieldError> : null}
        </Field>
        <PasswordField
          name="password"
          label={t({ defaultMessage: 'Password' })}
          autoComplete="current-password"
          value={password}
          error={errors.password}
          onValueChange={(value) => {
            setPassword(value)
            setErrors({})
          }}
        />
        {errors.form ? (
          <p className="form-error" role="alert">
            {errors.form}
          </p>
        ) : null}
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Signing in…' }) : t({ defaultMessage: 'Sign in' })}
        </Button>
        <p className="muted account-gate-note">
          {t({
            defaultMessage:
              'Use your mailbox password here; app passwords only work in mail programs. Forgot it? The people who manage this server can set a new one.',
          })}
        </p>
        {lead === undefined ? (
          <p className="gate-foot muted">
            {t({ defaultMessage: 'Manage this mail server?' })} <a href="/admin/">{t({ defaultMessage: 'Sign in to the administration' })}</a>
          </p>
        ) : null}
        <div className="gate-language">
          <LanguageSwitch />
        </div>
      </form>
    </div>
  )
}

type CodeFormProps = {
  host: string
  onSignedIn: (me: Me) => void
  onExpired: (message: string) => void
  onBack: () => void
}

// The second step: a code from the authenticator app, or one of the backup codes.
function CodeForm({ host, onSignedIn, onExpired, onBack }: CodeFormProps) {
  const [code, setCode] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const checkCode = useMutation({ mutationFn: verifySignIn, gcTime: 0 })

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!code.trim()) {
      setError(t({ defaultMessage: 'Enter the code from your app or one of your backup codes.' }))
      return
    }
    setBusy(true)
    setError(null)
    try {
      onSignedIn(await checkCode.mutateAsync(code.trim()))
    } catch (caught) {
      if (caught instanceof AccountError && caught.code === 'sign_in_expired') {
        onExpired(accountErrorMessage(caught))
        return
      }
      setError(accountErrorMessage(caught))
      setBusy(false)
    }
  }

  return (
    <div className="gate">
      <form className="gate-card" onSubmit={submit} noValidate>
        <div className="gate-head">
          <span className="brand">
            <BrandMark />
            {host}
          </span>
          <h1>{t({ defaultMessage: 'Enter your code' })}</h1>
          <p className="muted">{t({ defaultMessage: 'Open your authenticator app and enter the 6-digit code it shows for OwnMail.' })}</p>
        </div>
        <Field name="code" invalid={error ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'Code' })}</FieldLabel>
          <Input
            value={code}
            autoComplete="one-time-code"
            autoCapitalize="none"
            spellCheck={false}
            autoFocus
            onValueChange={(value) => {
              setCode(value)
              setError(null)
            }}
          />
          <FieldDescription>{t({ defaultMessage: 'No phone at hand? Enter one of your backup codes instead.' })}</FieldDescription>
          {error ? <FieldError match>{error}</FieldError> : null}
        </Field>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Checking…' }) : t({ defaultMessage: 'Sign in' })}
        </Button>
        <p className="muted account-gate-note">
          {t({ defaultMessage: 'Lost your phone and your backup codes? The people who manage this server can turn this step off for your mailbox.' })}
        </p>
        <p className="gate-foot">
          <button type="button" className="link-button" onClick={onBack}>
            {t({ defaultMessage: 'Back to sign in' })}
          </button>
        </p>
      </form>
    </div>
  )
}

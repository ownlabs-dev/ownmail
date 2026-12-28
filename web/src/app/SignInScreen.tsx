import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { useState, type FormEvent } from 'react'
import { ApiError } from '../shared/api/index.ts'
import { usePageTitle } from '../shared/hooks/index.ts'
import { useMutation } from '../shared/query/index.ts'
import { codeErrorMessage, signIn, needsHttps, signInErrorMessage, verifySignIn } from '../shared/session/index.ts'
import { HttpsNotice, PasswordField } from '../shared/ui/index.ts'
import { Brand } from './Brand.tsx'
import { FormattedMessage, LanguageSwitch, t } from '../shared/i18n/index.ts'

export function SignInScreen({ notice }: { notice: string | null }) {
  // Set once the password was right and a code is needed next.
  const [codeNeeded, setCodeNeeded] = useState(false)
  const [expired, setExpired] = useState<string | null>(null)
  if (codeNeeded) {
    return (
      <CodeForm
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
      notice={expired ?? notice}
      onCodeNeeded={() => {
        setExpired(null)
        setCodeNeeded(true)
      }}
    />
  )
}

type PasswordFormProps = {
  notice: string | null
  onCodeNeeded: () => void
}

function PasswordForm({ notice, onCodeNeeded }: PasswordFormProps) {
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [missing, setMissing] = useState<'email' | 'password' | null>(null)
  const [busy, setBusy] = useState(false)
  const signInWithPassword = useMutation({
    mutationFn: (input: { email: string; password: string }) => signIn(input.email, input.password),
  })
  usePageTitle(t({ defaultMessage: 'Sign in' }))

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const trimmed = email.trim()
    if (!trimmed || !password) {
      setMissing(!trimmed ? 'email' : 'password')
      setError(!trimmed ? t({ defaultMessage: 'Enter your e-mail address.' }) : t({ defaultMessage: 'Enter your password.' }))
      return
    }
    setMissing(null)
    setError(null)
    setBusy(true)
    try {
      if ((await signInWithPassword.mutateAsync({ email: trimmed, password })) === 'codeNeeded') onCodeNeeded()
    } catch (caught) {
      setError(signInErrorMessage(caught))
      setBusy(false)
    }
  }

  return (
    <div className="gate">
      <form className="gate-card" onSubmit={submit} noValidate>
        <div className="gate-head">
          <Brand />
          <h1>{t({ defaultMessage: 'Sign in' })}</h1>
          <p className="muted">{t({ defaultMessage: 'Manage the domains, mailboxes and settings of this mail server.' })}</p>
        </div>
        {needsHttps() ? (
          <HttpsNotice testSetup />
        ) : notice ? (
          <p className="notice" role="status">
            {notice}
          </p>
        ) : null}
        <div className="form">
          <Field name="email" invalid={missing === 'email' ? true : undefined}>
            <FieldLabel>{t({ defaultMessage: 'E-mail address' })}</FieldLabel>
            <Input
              type="email"
              value={email}
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              autoFocus
              onValueChange={(value) => {
                setEmail(value)
                setError(null)
              }}
            />
            {missing === 'email' && error ? <FieldError match>{error}</FieldError> : null}
          </Field>
          <PasswordField
            name="password"
            label={t({ defaultMessage: 'Password' })}
            autoComplete="current-password"
            value={password}
            error={missing === 'password' && error ? error : undefined}
            onValueChange={(value) => {
              setPassword(value)
              setError(null)
            }}
          />
          {error && missing === null ? (
            <p className="form-error" role="alert">
              {error}
            </p>
          ) : null}
          <Button type="submit" data-variant="solid" disabled={busy}>
            {busy ? t({ defaultMessage: 'Signing in…' }) : t({ defaultMessage: 'Sign in' })}
          </Button>
        </div>
        <p className="gate-foot muted">
          <FormattedMessage
            defaultMessage="Forgot your password? Someone with access to the server can set a new one with <code>ownmail admin reset-password</code>."
            values={{ code: (chunks) => <code>{chunks}</code> }}
          />
        </p>
        <p className="gate-foot muted">
          {t({ defaultMessage: 'Looking for your own mailbox?' })} <a href="/">{t({ defaultMessage: 'Sign in to your mailbox' })}</a>
        </p>
        <div className="gate-language">
          <LanguageSwitch />
        </div>
      </form>
    </div>
  )
}

type CodeFormProps = {
  onExpired: (message: string) => void
  onBack: () => void
}

// The second step: a code from the authenticator app, or one of the backup codes.
function CodeForm({ onExpired, onBack }: CodeFormProps) {
  const [code, setCode] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const checkCode = useMutation({ mutationFn: verifySignIn })
  usePageTitle(t({ defaultMessage: 'Enter your code' }))

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!code.trim()) {
      setError(t({ defaultMessage: 'Enter the code from your app or one of your backup codes.' }))
      return
    }
    setBusy(true)
    setError(null)
    try {
      await checkCode.mutateAsync(code.trim())
    } catch (caught) {
      if (caught instanceof ApiError && caught.code === 'sign_in_expired') {
        onExpired(codeErrorMessage(caught))
        return
      }
      setError(codeErrorMessage(caught))
      setBusy(false)
    }
  }

  return (
    <div className="gate">
      <form className="gate-card" onSubmit={submit} noValidate>
        <div className="gate-head">
          <Brand />
          <h1>{t({ defaultMessage: 'Enter your code' })}</h1>
          <p className="muted">{t({ defaultMessage: 'Open your authenticator app and enter the 6-digit code it shows for OwnMail.' })}</p>
        </div>
        <div className="form">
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
        </div>
        <p className="gate-foot muted">
          <FormattedMessage
            defaultMessage="Lost your phone and your backup codes? Someone with access to the server can set a new password with <code>ownmail admin reset-password</code>; that also turns this step off."
            values={{ code: (chunks) => <code>{chunks}</code> }}
          />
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

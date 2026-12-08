import { OverlayHost } from '@ui-sdk/react/overlays'
import { useEffect, useSyncExternalStore } from 'react'
import { PendingRecoveryKey } from '../shared/backups/index.ts'
import { ErrorState, LoadingState } from '../shared/ui/index.ts'
import { getSessionState, loadSession, SessionProvider, subscribeSession } from '../shared/session/index.ts'
import { connectStep } from '../modules/tokens/connect.ts'
import { ConnectError, ConnectScreen } from './ConnectScreen.tsx'
import { SetupScreen } from './SetupScreen.tsx'
import { Shell } from './Shell.tsx'
import { SignInScreen } from './SignInScreen.tsx'
import { t } from '../shared/i18n/index.ts'

function Screen() {
  const state = useSyncExternalStore(subscribeSession, getSessionState)

  useEffect(() => {
    void loadSession()
  }, [])

  switch (state.status) {
    case 'loading':
      return (
        <div className="gate">
          <LoadingState label={t({ defaultMessage: 'Loading…' })} />
        </div>
      )
    case 'unreachable':
      return (
        <div className="gate">
          <ErrorState title={t({ defaultMessage: "Can't open OwnMail" })} message={state.message} onRetry={() => void loadSession()} />
        </div>
      )
    case 'setup':
      return <SetupScreen errorReportsOffered={state.errorReportsOffered} />
    case 'signedOut': {
      const step = connectStep(window.location.search)
      if (step.kind === 'error') return <ConnectError message={step.message} />
      const notice = step.kind === 'return' ? t({ defaultMessage: 'Sign in to connect a program to this mail server.' }) : null
      return <SignInScreen notice={state.notice ?? notice} />
    }
    case 'signedIn': {
      // A program connecting by sign-in: back to the authorization server, or its consent page.
      const step = connectStep(window.location.search)
      if (step.kind === 'return') return <ReturnTo to={step.to} />
      if (step.kind === 'request') return <ConnectScreen id={step.id} />
      if (step.kind === 'error') return <ConnectError message={step.message} />
      return (
        <SessionProvider admin={state.admin}>
          <Shell />
        </SessionProvider>
      )
    }
  }
}

function ReturnTo({ to }: { to: string }) {
  useEffect(() => {
    window.location.replace(to)
  }, [to])
  return (
    <div className="gate">
      <LoadingState label={t({ defaultMessage: 'Going back to the program…' })} />
    </div>
  )
}

export function App() {
  return (
    <>
      <Screen />
      {/* Above the pages, so going back or being signed out can't lose a new recovery key. */}
      <PendingRecoveryKey serverName={window.location.hostname} />
      <OverlayHost />
    </>
  )
}

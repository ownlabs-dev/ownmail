import { ApiError, errorMessage, request, setUnauthorizedHandler } from '../api/index.ts'
import type { Admin, SessionInfo } from './types.ts'
import { t } from '../i18n/index.ts'

export type SessionState =
  | { status: 'loading' }
  | { status: 'unreachable'; message: string }
  | { status: 'setup'; errorReportsOffered: boolean }
  | { status: 'signedOut'; notice: string | null }
  | { status: 'signedIn'; admin: Admin }

export const signedOutNotice = () => t({ defaultMessage: 'You were signed out. Sign in again to continue where you left off.' })
export const passwordChangedNotice = () => t({ defaultMessage: 'Your password was changed. Sign in with the new one.' })

// Set when this page was opened over http:// although the server's sign-in only lasts over https://: signing in
// would lead straight back to the sign-in screen, so that screen says why.
let httpsNeeded = false

export function needsHttps(): boolean {
  return httpsNeeded
}

export function lacksHttps(info: SessionInfo, protocol: string): boolean {
  return info.secure_cookie === true && protocol === 'http:'
}

const listeners = new Set<() => void>()
let state: SessionState = { status: 'loading' }

function update(next: SessionState) {
  state = next
  listeners.forEach((listener) => listener())
}

export function getSessionState(): SessionState {
  return state
}

export function subscribeSession(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

export function toSessionState(info: SessionInfo, notice: string | null = null): SessionState {
  if (info.admin) return { status: 'signedIn', admin: info.admin }
  if (info.setup_required) return { status: 'setup', errorReportsOffered: info.error_reports_offered === true }
  return { status: 'signedOut', notice }
}

export async function loadSession(notice: string | null = null): Promise<void> {
  try {
    const info = await request<SessionInfo>('/session', { silentUnauthorized: true })
    httpsNeeded = lacksHttps(info, globalThis.location?.protocol ?? '')
    update(toSessionState(info, notice))
  } catch (error) {
    if (state.status === 'loading' || state.status === 'unreachable') {
      update({ status: 'unreachable', message: errorMessage(error) })
    }
  }
}

// What signing in with a password led to: signed in, or a code is needed next (two-factor sign-in is on; the
// server keeps the waiting sign-in in a cookie the page can't read, so verifySignIn needs only the code).
export type SignInResult = 'signedIn' | 'codeNeeded'

export async function signIn(email: string, password: string): Promise<SignInResult> {
  const answer = await request<Admin | { code: string }>('/session', {
    method: 'POST',
    body: { email, password },
    silentUnauthorized: true,
  })
  if ('code' in answer && answer.code === 'two_factor_required') return 'codeNeeded'
  update({ status: 'signedIn', admin: answer as Admin })
  return 'signedIn'
}

// Finishes a sign-in that needed a code: one from the authenticator app or a backup code.
export async function verifySignIn(code: string): Promise<void> {
  const admin = await request<Admin>('/session/two-factor', { method: 'POST', body: { code }, silentUnauthorized: true })
  update({ status: 'signedIn', admin })
}

// Updates the signed-in admin as shown, e.g. after turning two-factor sign-in on or off.
export function updateOwnAdmin(changes: Partial<Admin>) {
  if (state.status === 'signedIn') update({ ...state, admin: { ...state.admin, ...changes } })
}

// Saves the language of the mails the server writes to the signed-in admin (the one of the interface).
export async function saveLanguage(language: string): Promise<void> {
  const admin = await request<Admin>('/session/language', { method: 'PUT', body: { language }, changesNoData: true })
  updateOwnAdmin({ language: admin.language })
}

// Creates the first admin with the one-time code from the server's log and signs them in. errorReports is the
// choice about anonymous error reports, left out where the server doesn't ask.
export async function completeSetup(code: string, email: string, password: string, errorReports?: boolean): Promise<void> {
  const admin = await request<Admin>('/setup', {
    method: 'POST',
    body: errorReports === undefined ? { code, email, password } : { code, email, password, error_reports: errorReports },
    silentUnauthorized: true,
  })
  update({ status: 'signedIn', admin })
}

export async function signOutNow(): Promise<void> {
  await request<void>('/session', { method: 'DELETE', silentUnauthorized: true, changesNoData: true })
  update({ status: 'signedOut', notice: null })
}

export function endSession() {
  if (state.status !== 'signedIn') return
  update({ status: 'signedOut', notice: signedOutNotice() })
}

export async function changePassword(current: string, next: string): Promise<void> {
  try {
    await request<void>('/session/password', {
      method: 'PUT',
      body: { current, new: next },
      silentUnauthorized: true,
    })
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) {
      // A 401 here can mean a wrong current password or an ended session; ask which.
      try {
        const info = await request<SessionInfo>('/session', { silentUnauthorized: true })
        if (!info.admin) endSession()
      } catch {
        // Could not tell; the original message is shown.
      }
    }
    throw error
  }
}

setUnauthorizedHandler(endSession)

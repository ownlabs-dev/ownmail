import { afterEach, describe, expect, it, vi } from 'vitest'
import { signInErrorMessage } from './messages.ts'
import {
  changePassword,
  completeSetup,
  getSessionState,
  lacksHttps,
  loadSession,
  signIn,
  verifySignIn,
  signOutNow,
  signedOutNotice,
  toSessionState,
} from './store.ts'
import type { Admin } from './types.ts'
import { request } from '../api/index.ts'

const anna: Admin = { id: '1', email: 'anna@example.com', created_at: '2026-01-01T00:00:00Z', all_domains: true, domains: [], two_factor: false, notices: true }

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function mockFetch(...responses: Array<Response | Error>) {
  const queue = [...responses]
  const fn = vi.fn(async (_url: string, _init?: RequestInit) => {
    const next = queue.shift() ?? json({})
    if (next instanceof Error) throw next
    return next
  })
  vi.stubGlobal('fetch', fn)
  return fn
}

const call = (fn: ReturnType<typeof mockFetch>, index: number) => fn.mock.calls[index] as [string, RequestInit]

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('toSessionState', () => {
  it('maps the three states the server can report', () => {
    expect(toSessionState({ setup_required: true, admin: null })).toEqual({ status: 'setup', errorReportsOffered: false })
    expect(toSessionState({ setup_required: true, error_reports_offered: true, admin: null })).toEqual({
      status: 'setup',
      errorReportsOffered: true,
    })
    expect(toSessionState({ setup_required: false, admin: null })).toEqual({ status: 'signedOut', notice: null })
    expect(toSessionState({ setup_required: false, admin: anna })).toEqual({ status: 'signedIn', admin: anna })
  })
})

describe('lacksHttps', () => {
  it('is true only on an http:// page of a server that signs in over https://', () => {
    const info = { setup_required: false, admin: null }
    expect(lacksHttps({ ...info, secure_cookie: true }, 'http:')).toBe(true)
    expect(lacksHttps({ ...info, secure_cookie: true }, 'https:')).toBe(false)
    expect(lacksHttps({ ...info, secure_cookie: false }, 'http:')).toBe(false)
    expect(lacksHttps(info, 'http:')).toBe(false)
  })
})

describe('session', () => {
  it('reports an unreachable server instead of a sign-in screen', async () => {
    mockFetch(new TypeError('Failed to fetch'))
    await loadSession()
    expect(getSessionState()).toMatchObject({ status: 'unreachable', message: expect.stringMatching(/can't reach/i) })
  })

  it('creates the first admin with the setup code', async () => {
    const fetch = mockFetch(json(anna, 201))
    await completeSetup('ABCD-EFGH', 'anna@example.com', 'a long password')
    const [url, init] = call(fetch, 0)
    expect(url).toBe('/api/setup')
    expect(init.method).toBe('POST')
    expect(JSON.parse(String(init.body))).toEqual({ code: 'ABCD-EFGH', email: 'anna@example.com', password: 'a long password' })
    expect(getSessionState()).toEqual({ status: 'signedIn', admin: anna })
  })

  it('sends the choice about error reports along with the setup', async () => {
    const fetch = mockFetch(json(anna, 201))
    await completeSetup('ABCD-EFGH', 'anna@example.com', 'a long password', false)
    expect(JSON.parse(String(call(fetch, 0)[1].body))).toEqual({
      code: 'ABCD-EFGH',
      email: 'anna@example.com',
      password: 'a long password',
      error_reports: false,
    })
  })

  it('signs in and out', async () => {
    const fetch = mockFetch(json(anna), new Response(null, { status: 204 }))
    await signIn('anna@example.com', 'a long password')
    expect(call(fetch, 0)[0]).toBe('/api/session')
    expect(getSessionState()).toEqual({ status: 'signedIn', admin: anna })
    await signOutNow()
    expect(call(fetch, 1)[1].method).toBe('DELETE')
    expect(getSessionState()).toEqual({ status: 'signedOut', notice: null })
  })

  it('asks for a code after the password when two-factor sign-in is on', async () => {
    await signOutNow().catch(() => {})
    const withCode = { ...anna, two_factor: true }
    const fetch = mockFetch(
      json({ error: 'Enter the code from your authenticator app or one of your backup codes', code: 'two_factor_required' }, 202),
      json(withCode),
    )
    expect(await signIn('anna@example.com', 'a long password')).toBe('codeNeeded')
    expect(getSessionState().status).not.toBe('signedIn')
    await verifySignIn('123456')
    const [url, init] = call(fetch, 1)
    expect(url).toBe('/api/session/two-factor')
    expect(JSON.parse(String(init.body))).toEqual({ code: '123456' })
    expect(getSessionState()).toEqual({ status: 'signedIn', admin: withCode })
  })

  it('signs out with a notice when a request finds the session gone', async () => {
    mockFetch(json(anna), json({ error: 'Sign in first' }, 401))
    await signIn('anna@example.com', 'a long password')
    await expect(request('/mail/domains')).rejects.toThrow()
    expect(getSessionState()).toEqual({ status: 'signedOut', notice: signedOutNotice() })
  })

  it('keeps the session when only the current password was wrong', async () => {
    const fetch = mockFetch(
      json(anna),
      json({ error: 'The current password is wrong' }, 401),
      json({ setup_required: false, admin: anna }),
    )
    await signIn('anna@example.com', 'a long password')
    await expect(changePassword('wrong', 'another long password')).rejects.toThrow(/current password/)
    expect(call(fetch, 1)[0]).toBe('/api/session/password')
    expect(getSessionState()).toEqual({ status: 'signedIn', admin: anna })
  })
})

describe('signInErrorMessage', () => {
  it('explains a wrong combination', async () => {
    mockFetch(json({ error: 'wrong' }, 401))
    const error = await signIn('a@b.c', 'x').catch((e: unknown) => e)
    expect(signInErrorMessage(error)).toMatch(/don't match/)
  })
})

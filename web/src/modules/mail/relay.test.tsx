import { renderToStaticMarkup } from 'react-dom/server'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient, withQuery } from '../../shared/query/testing.tsx'
import { setMailDomainRelay, testMailDomainRelay } from './api.ts'
import { DomainRelaySection } from './DomainRelaySection.tsx'
import { mailKeys } from './queries.ts'
import { domainRelayText } from './relay.ts'
import { RelayPage } from './RelayPage.tsx'
import type { MailDomain } from './types.ts'

const ui = vi.hoisted(() => ({ request: vi.fn() }))
vi.mock('../../shared/api/index.ts', async (original) => ({
  ...(await original<typeof import('../../shared/api/index.ts')>()),
  request: ui.request,
}))

const domain: MailDomain = {
  domain: 'example.com',
  active: true,
  activated_at: null,
  checked_at: null,
  problem: '',
  mailboxes: 1,
  aliases: 0,
  dkim_selector: '',
  dkim_record: '',
  created_at: '2026-11-20T10:00:00Z',
  organisation: null,
  relay: null,
}
const relay = { host: 'smtp.provider.example', port: 587, username: 'me', password_set: true }

describe('server for outgoing mail of a domain', () => {
  beforeEach(() => vi.clearAllMocks())

  it('says whether the domain has its own', () => {
    expect(domainRelayText(null)).toContain('whole server')
    expect(domainRelayText(relay)).toBe('Through smtp.provider.example:587 as me')
    expect(domainRelayText({ ...relay, username: '', password_set: false })).toBe('Through smtp.provider.example:587')
  })

  it('links to its page from the settings', () => {
    let html = renderToStaticMarkup(<DomainRelaySection mail={domain} />)
    expect(html).toContain('Server for outgoing mail')
    expect(html).toContain('Set up')
    expect(html).toContain('#/domains/example.com/relay')
    html = renderToStaticMarkup(<DomainRelaySection mail={{ ...domain, relay }} />)
    expect(html).toContain('Change')
    expect(html).toContain('smtp.provider.example:587')
  })

  it('shows the saved server on its page, never a password, and offers to stop using it', () => {
    const client = createTestQueryClient()
    client.setQueryData(mailKeys.domain('example.com'), { ...domain, relay })
    const html = renderToStaticMarkup(withQuery(<RelayPage domain="example.com" />, client))
    expect(html).toContain('value="smtp.provider.example"')
    expect(html).toContain('value="587"')
    expect(html).toContain('value="me"')
    expect(html).toContain('Leave it empty to keep the saved password.')
    expect(html).toContain('Stop using it')
    expect(html).toContain('Test connection')
  })

  it('has nothing to stop without one', () => {
    const client = createTestQueryClient()
    client.setQueryData(mailKeys.domain('example.com'), domain)
    const html = renderToStaticMarkup(withQuery(<RelayPage domain="example.com" />, client))
    expect(html).not.toContain('Stop using it')
    expect(html).toContain('value="465"')
  })

  it('sends and tests it for the domain', async () => {
    ui.request.mockResolvedValue({ ...domain, relay })
    const input = { host: 'smtp.provider.example', port: 587, username: 'me', password: 'pw' }
    const next = await setMailDomainRelay('example.com', input)
    expect(ui.request).toHaveBeenCalledWith('/mail/domains/example.com/relay', { method: 'PUT', body: input })
    expect(next.relay).toEqual(relay)
    ui.request.mockResolvedValue({ ok: true })
    expect(await testMailDomainRelay('example.com', input)).toEqual({ ok: true })
    expect(ui.request).toHaveBeenLastCalledWith('/mail/domains/example.com/relay/test', { method: 'POST', body: input })
  })
})

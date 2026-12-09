import { renderToStaticMarkup } from 'react-dom/server'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { withQuery } from '../../shared/query/testing.tsx'
import { setMailDomainPlusAddressing } from './api.ts'
import { DomainPlusAddressingSection } from './DomainPlusAddressingSection.tsx'
import { takesTaggedAddresses } from './plusAddressing.ts'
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
  plus_addressing: true,
}

describe('addresses with a tag', () => {
  beforeEach(() => vi.clearAllMocks())

  it('are taken unless the server says otherwise', () => {
    expect(takesTaggedAddresses({ plus_addressing: true })).toBe(true)
    expect(takesTaggedAddresses({ plus_addressing: undefined })).toBe(true)
    expect(takesTaggedAddresses({ plus_addressing: false })).toBe(false)
  })

  it('shows the switch with an example of the domain', () => {
    let html = renderToStaticMarkup(withQuery(<DomainPlusAddressingSection mail={domain} />))
    expect(html).toContain('Take addresses with a tag')
    expect(html).toContain('name+anything@example.com')
    expect(html).toContain('aria-checked="true"')
    html = renderToStaticMarkup(withQuery(<DomainPlusAddressingSection mail={{ ...domain, plus_addressing: false }} />))
    expect(html).toContain('aria-checked="false"')
  })

  it('sends the switch', async () => {
    ui.request.mockResolvedValue({ ...domain, plus_addressing: false })
    const next = await setMailDomainPlusAddressing('example.com', false)
    expect(ui.request).toHaveBeenCalledWith('/mail/domains/example.com/plus-addressing', { method: 'PUT', body: { on: false } })
    expect(next.plus_addressing).toBe(false)
  })
})

import type { QueryClient } from '@tanstack/react-query'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../shared/api/index.ts'
import de from '../../shared/i18n/lang/de.json'
import { setCurrentIntl, toMessages, type Catalog } from '../../shared/i18n/messages.ts'
import { createTestQueryClient, withQuery } from '../../shared/query/testing.tsx'
import { mailHealthKey, settingsKey, type MailHealth } from '../../shared/settings/index.ts'
import { settingsFixture } from '../../shared/settings/testing.ts'
import { buttonsOf, textOf } from '../../shared/testing.ts'
import { listenerName, reachKey, serviceStatusKey, type ReachCheck, type ServiceStatus } from './api.ts'
import { StatusPage } from './StatusPage.tsx'

const request = vi.hoisted(() => vi.fn())
vi.mock('../../shared/api/index.ts', async (original) => ({
  ...(await original<typeof import('../../shared/api/index.ts')>()),
  request,
}))

const { getServiceStatus } = await import('./api.ts')

const settings = settingsFixture({ mail_host: 'mail.example.com', postmaster_address: 'postmaster@example.com' })
// The key MailHealthList asks with for these settings.
const healthKey = [...mailHealthKey, 'mail.example.com|postmaster@example.com|zen.spamhaus.org']

const running: ServiceStatus = {
  mail_host: 'mail.example.com',
  service_set_up: true,
  reachable: true,
  in_sync: true,
  problem: '',
  listeners: [
    { name: 'smtp', address: ':25', listening: true, error: '' },
    { name: 'imaps', address: ':993', listening: true, error: '' },
  ],
  certificate_expires: '2027-02-01T00:00:00Z',
  queue_length: 1234,
}

const healthy: MailHealth = {
  mail_host: 'mail.example.com',
  checks: [
    { id: 'service', state: 'ok', found: [], expected: [], detail: '' },
    { id: 'mail_host_dns', state: 'ok', found: [], expected: [], detail: '' },
  ],
}

type Answers = { service?: ServiceStatus | Error; health?: MailHealth | Error; reach?: ReachCheck | Error; settings?: boolean }

// Fills in what the server answered (or leaves it pending), then renders the page as it shows.
async function page({ service, health, reach, settings: withSettings = true }: Answers = {}) {
  const client: QueryClient = createTestQueryClient()
  if (withSettings) client.setQueryData(settingsKey, settings)
  for (const [key, answer] of [[serviceStatusKey, service], [healthKey, health], [reachKey, reach]] as const) {
    if (answer instanceof Error) {
      await client.prefetchQuery({ queryKey: key, queryFn: () => Promise.reject(answer) })
      // Shown as it is after the failed load, instead of loading again for the first render.
      client.setQueryDefaults(key, { retryOnMount: false })
    } else if (answer) client.setQueryData(key, answer)
  }
  const html = renderToStaticMarkup(withQuery(<StatusPage />, client))
  return { html, text: textOf(html) }
}

beforeEach(() => {
  request.mockReset()
})

describe('the server status page', () => {
  it('says the mail service runs when all is fine', async () => {
    const { html, text } = await page({ service: running, health: healthy })
    expect(html).toContain('<h1>Server status</h1>')
    expect(html).toMatch(/data-tone="positive"[^>]*>.*?Running/)
    expect(text).toContain('The mail service runs with the latest changes.')
    expect(text).toContain('Waiting to be sent 1,234')
    expect(text).toContain('Certificate valid until Feb 1, 2027')
    expect(text).toContain('Name mail.example.com')
    expect(text).toContain('Receiving mail from other servers :25 , accepting connections')
    expect(text).toContain('Reading mail in mail programs :993')
    expect(text).not.toContain('Not accepting connections')
    expect(text).toContain('The mail service runs. Fine')
    expect(text).toContain('mail.example.com points to this server. Fine')
    expect(buttonsOf(html)).toEqual(['Ask again', 'Check again'])
  })

  it('warns while the mail service catches up with changes', async () => {
    const { html, text } = await page({ service: { ...running, in_sync: false }, health: healthy })
    expect(html).toMatch(/data-tone="warning"[^>]*>.*?Catching up/)
    expect(text).toContain('hasn’t taken over the latest changes yet')
  })

  it('warns when the mail service does not answer, and shows why', async () => {
    const { html, text } = await page({
      service: { ...running, reachable: false, problem: 'dial unix admin.sock: connection refused' },
      health: healthy,
    })
    expect(html).toMatch(/data-tone="warning"[^>]*>.*?Can&#x27;t be reached/)
    expect(text).toContain('No mail is received or sent until it does.')
    expect(html).toContain('<p class="notice">dial unix admin.sock: connection refused</p>')
  })

  it('says when the server runs without a mail service', async () => {
    const { html, text } = await page({ service: { ...running, service_set_up: false, mail_host: '', certificate_expires: null }, health: healthy })
    expect(html).toMatch(/data-tone="neutral"[^>]*>.*?Not running/)
    expect(text).toContain('This server runs without its mail service.')
    expect(text).toContain('Certificate valid until —')
    expect(text).toContain('Name Not set')
  })

  it('names a connection that is not accepted, with the reason', async () => {
    const { text } = await page({
      service: {
        ...running,
        listeners: [
          { name: 'smtp', address: ':25', listening: false, error: 'address already in use' },
          { name: 'submission', address: ':587', listening: false, error: '' },
        ],
      },
      health: healthy,
    })
    expect(text).toContain('Receiving mail from other servers :25 address already in use')
    expect(text).toContain('Sending from mail programs :587 Not accepting connections')
    expect(text).not.toContain('accepting connections ,')
  })

  it('shows checks that need fixing next to the fine ones', async () => {
    const { html, text } = await page({
      service: running,
      health: {
        mail_host: 'mail.example.com',
        checks: [...healthy.checks, { id: 'outbound_port', state: 'error', found: [], expected: [], detail: 'port 25 is blocked' }],
      },
    })
    expect(text).toContain("This server can't reach other mail servers. Needs fixing")
    expect(text).toContain('port 25 is blocked')
    expect(html.match(/data-tone="warning"/g)).toHaveLength(1)
  })

  it('shows loading while the answers are on their way', async () => {
    const { html, text } = await page({ settings: false })
    expect(text).toContain('Asking the mail service…')
    expect(text).toContain('Loading…')
    expect(html.match(/role="status"/g)).toHaveLength(3)
    expect(text).not.toContain('Running')
  })

  it('checks the mail server once the settings are there', async () => {
    const { text } = await page({ service: running })
    expect(text).toContain('Checking the mail server…')
  })

  it('says when the mail service could not be asked, and offers to try again', async () => {
    const { html, text } = await page({ service: new ApiError(502, 'the mail service did not answer'), health: healthy })
    expect(text).toContain("Couldn't ask the mail service")
    expect(text).toContain('the mail service did not answer')
    expect(buttonsOf(html)).toContain('Try again')
    expect(text).not.toContain('Waiting to be sent')
    // The checks are their own part of the page and still show.
    expect(text).toContain('The mail service runs. Fine')
  })

  it('never shows the details of an unexpected failure', async () => {
    const { text } = await page({ service: new TypeError("Cannot read properties of undefined (reading 'x')"), health: healthy })
    expect(text).toContain('Something went wrong. Try again.')
    expect(text).not.toContain('undefined')
  })

  it('says when the checks could not be made', async () => {
    const { text } = await page({ service: running, health: new ApiError(500, 'lookup failed') })
    expect(text).toContain("Couldn't check the mail server.")
    expect(text).toContain('lookup failed')
  })
})

const reachResult = (checks: ReachCheck['result'] extends infer R ? (R extends { checks: infer C } ? C : never) : never, error?: string): ReachCheck => ({
  available: true,
  configured: true,
  service: 'check.example.org',
  running: false,
  result: { host: 'mail.example.com', finished: '2026-12-09T10:00:00Z', error, checks },
})

describe('reachable from outside', () => {
  it('says when no checking service is set, and links to the settings', async () => {
    const { html, text } = await page({ service: running, health: healthy, reach: { available: true, configured: false, running: false, result: null } })
    expect(html).toMatch(/<h2 id="[^"]+">Reachable from outside<\/h2>/)
    expect(text).toContain('Not set up yet: no checking service is set.')
    expect(html).toContain('href="#/settings"')
    expect(buttonsOf(html)).not.toContain('Check from outside')
  })

  it('says when the check is turned off for good', async () => {
    const { html, text } = await page({ service: running, health: healthy, reach: { available: false, configured: false, running: false, result: null } })
    expect(text).toContain('Checking from outside is turned off on this server.')
    expect(buttonsOf(html)).not.toContain('Check from outside')
    expect(html).not.toContain('href="#/settings"')
  })

  it('offers the check and says what is sent before the first one', async () => {
    const { html, text } = await page({ service: running, health: healthy, reach: { available: true, configured: true, service: 'check.example.org', running: false, result: null } })
    expect(buttonsOf(html)).toContain('Check from outside')
    expect(text).toContain('The checking service check.example.org gets the name of this server')
  })

  it('shows that a check runs', async () => {
    const { html, text } = await page({ service: running, health: healthy, reach: { available: true, configured: true, running: true, result: null } })
    expect(text).toContain('Checking from outside… This takes up to a minute.')
    expect(html).toMatch(/<button[^>]*disabled[^>]*>Check from outside/)
  })

  it('shows each state of each port with what to check', async () => {
    const { html, text } = await page({
      service: running,
      health: healthy,
      reach: reachResult([
        { port: 25, family: 'ipv4', state: 'open', certificate: 'fits' },
        { port: 25, family: 'ipv6', state: 'filtered' },
        { port: 465, family: 'ipv4', state: 'mismatch', problem: 'certificate', certificate: 'wrong' },
        { port: 465, family: 'ipv6', state: 'no_address' },
        { port: 587, family: 'ipv4', state: 'closed' },
        { port: 993, family: 'ipv4', state: 'mismatch', problem: 'greeting_name' },
        { port: 4190, family: 'ipv4', state: 'untested' },
        { port: 443, family: 'ipv4', state: 'mismatch', problem: 'other_program' },
      ]),
    })
    expect(text).toContain('5 ports can’t be reached properly from outside.')
    expect(text).toContain('Receiving mail from other servers port 25 IPv4: Reachable IPv6: No answer')
    expect(text).toContain('Other mail servers get no answer over IPv6, so mail to your domains does not arrive.')
    expect(text).toContain("port 465 IPv4: Doesn't fit")
    expect(text).toContain('the certificate does not fit mail.example.com')
    expect(text).toContain('Connections over IPv4 are refused. Open the port in the server’s firewall')
    expect(text).toContain('a mail server answers with another name than mail.example.com')
    expect(text).toContain('IPv4: Not checked')
    expect(text).toContain('cannot reach IPv4 addresses itself')
    expect(text).toContain('Administration and setting up mail programs port 443')
    expect(text).toContain('another program answers on this port')
    expect(text).not.toContain('IPv6: No address')
    expect(text).toContain('Checked Dec 9, 2026')
    expect(text).toContain('for mail.example.com by check.example.org.')
    expect(buttonsOf(html)).toContain('Check again')
  })

  it('says when every port is reachable', async () => {
    const { text } = await page({
      service: running,
      health: healthy,
      reach: reachResult([
        { port: 25, family: 'ipv4', state: 'open' },
        { port: 25, family: 'ipv6', state: 'no_address' },
      ]),
    })
    expect(text).toContain('Other mail servers and mail programs can reach every port.')
    expect(text).toContain('mail.example.com has no IPv6 address, so nothing was checked over IPv6.')
  })

  it('says why a check could not be made', async () => {
    const { text } = await page({ service: running, health: healthy, reach: reachResult([], 'token_refused') })
    expect(text).toContain("Couldn't check")
    expect(text).toContain('could not confirm that it reached this server at https://mail.example.com')
  })

  it('says port 25 is not needed when mail arrives through a relay, without advice', async () => {
    const { html, text } = await page({
      service: running,
      health: healthy,
      reach: {
        ...reachResult([
          { port: 25, family: 'ipv4', state: 'closed', not_needed: true },
          { port: 25, family: 'ipv6', state: 'filtered', not_needed: true },
          { port: 993, family: 'ipv4', state: 'open' },
        ]),
        incoming_relay: { backup: false, names: ['Inbound'] },
      },
    })
    expect(text).toContain('Other mail servers and mail programs can reach every port.')
    expect(text).toContain('port 25 IPv4: Not needed IPv6: Not needed')
    expect(text.split('Not needed: mail from other servers arrives through the relay Inbound.').length).toBe(2)
    expect(text).not.toContain('Open the port')
    expect(text).not.toContain('A firewall drops')
    expect(html).not.toMatch(/data-tone="warning"[^>]*>IPv/)
  })

  it('still asks for port 25 with a backup MX, and says it keeps mail', async () => {
    const { text } = await page({
      service: running,
      health: healthy,
      reach: { ...reachResult([{ port: 25, family: 'ipv4', state: 'filtered' }]), incoming_relay: { backup: true, names: ['Backup'] } },
    })
    expect(text).toContain('1 port can’t be reached properly from outside.')
    expect(text).toContain('A firewall drops the connections')
    expect(text).toContain('Until then, the backup relay Backup keeps mail for your domains.')
  })

  it('names several relays as a list', async () => {
    const { text } = await page({
      service: running,
      health: healthy,
      reach: { ...reachResult([{ port: 25, family: 'ipv4', state: 'closed', not_needed: true }]), incoming_relay: { backup: false, names: ['A', 'B'] } },
    })
    expect(text).toContain('Not needed: mail from other servers arrives through the relays A and B.')
  })

  it('says it in German', async () => {
    setCurrentIntl('de', toMessages(de as Catalog))
    try {
      const { text } = await page({ service: running, health: healthy, reach: reachResult([{ port: 25, family: 'ipv4', state: 'closed' }]) })
      expect(text).toContain('Von außen erreichbar')
      expect(text).toContain('IPv4: Abgewiesen')
      const relay = await page({
        service: running,
        health: healthy,
        reach: { ...reachResult([{ port: 25, family: 'ipv4', state: 'closed', not_needed: true }]), incoming_relay: { backup: false, names: ['Inbound'] } },
      })
      expect(relay.text).toContain('IPv4: Nicht nötig')
      expect(relay.text).toContain('Nicht nötig: Mail von anderen Servern kommt über den weiterleitenden Server Inbound an.')
      const two = await page({
        service: running,
        health: healthy,
        reach: { ...reachResult([{ port: 25, family: 'ipv4', state: 'closed', not_needed: true }]), incoming_relay: { backup: false, names: ['A', 'B'] } },
      })
      expect(two.text).toContain('kommt über die weiterleitenden Server A und B an.')
      const backup = await page({
        service: running,
        health: healthy,
        reach: { ...reachResult([{ port: 25, family: 'ipv4', state: 'filtered' }]), incoming_relay: { backup: true, names: ['Ersatz'] } },
      })
      expect(backup.text).toContain('Bis dahin behält der Ersatzserver Ersatz die Mails für deine Domains.')
    } finally {
      setCurrentIntl('en', {})
    }
  })
})

describe('the answer about the mail service', () => {
  it('fills in what an older server leaves out', async () => {
    request.mockResolvedValue({ ...running, listeners: null, problem: null, queue_length: undefined })
    const status = await getServiceStatus()
    expect(request).toHaveBeenCalledWith('/mail/status')
    expect(status).toMatchObject({ listeners: [], problem: '', queue_length: 0 })
  })
})

describe('listenerName', () => {
  it('says what a connection is for, whatever the case', () => {
    expect(listenerName('SMTP')).toBe('Receiving mail from other servers')
    expect(listenerName('submissions')).toBe('Sending from mail programs (encrypted)')
    expect(listenerName('imap')).toBe(listenerName('imaps'))
    expect(listenerName('sieve')).toBe('Filters from mail programs')
  })

  it('keeps a name it does not know', () => {
    expect(listenerName('caldav')).toBe('caldav')
  })
})

describe('in German', () => {
  afterEach(() => {
    setCurrentIntl('en', {})
  })

  it('says in German when the checks could not be made', async () => {
    setCurrentIntl('de', toMessages(de as Catalog))
    const { text } = await page({ service: running, health: new ApiError(500, 'lookup failed') })
    expect(text).not.toContain("Couldn't check the mail server")
    expect(text).toContain('lookup failed')
  })
})

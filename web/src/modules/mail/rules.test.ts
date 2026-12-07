import { describe, expect, it } from 'vitest'
import { checkSenders,
  accessFacts,
  clientHostSentence,
  suggestedClientHost,
  validateClientHost,
  SENDER_POLICIES,
  senderPolicyText,
  aliasTitle,
  cacheTimeText,
  appPasswordUse,
  organisationDomainsText,
  organisationSentence,
  validateAppPasswordName,
  validateDisplayName,
  validateOrganisationName,
  clientRows,
  domainState,
  formatBytes,
  limitsChange,
  addressSuggestions,
  checkTargets,
  TARGETS_MAX,
  isSetupRecord,
  recordName,
  recommendedOpen,
  recordPurpose,
  recordStatus,
  recordsNeedWork,
  setupProgress,
  sortAliases,
  usageText,
  fullness,
  fullnessText,
  validateLocalPart,
  validateMailDomain,
  tlsReportSummary,
  checkLabel,
  checkOutcome,
  deliverabilitySummary,
  tlsResultText,
} from './rules.ts'

const GB = 1024 ** 3

describe('domainState', () => {
  it('says an active domain receives mail', () => {
    expect(domainState({ domain: 'example.com', active: true, problem: '' })).toMatchObject({
      tone: 'positive',
      label: 'Receives mail',
    })
  })

  it('says an inactive domain waits for its mail records', () => {
    const state = domainState({ domain: 'example.com', active: false, problem: 'The MX record points elsewhere.' })
    expect(state.tone).toBe('warning')
    expect(state.label).toBe('Waiting for its mail records')
    expect(state.sentence).toContain("the domain's mail records point to this server")
  })
})

describe('sizes', () => {
  it('formats bytes for people', () => {
    expect(formatBytes(5 * GB)).toBe('5 GB')
    expect(formatBytes(1.5 * GB)).toBe('1.5 GB')
    expect(formatBytes(12 * GB)).toBe('12 GB')
    expect(formatBytes(300 * 1024 ** 2)).toBe('300 MB')
    expect(formatBytes(2048)).toBe('2 KB')
    expect(formatBytes(10)).toBe('10 bytes')
  })

  it('describes usage with and without a quota or usage', () => {
    const usage = { used_bytes: 512 * 1024 ** 2, messages: 3, blocked: false, blocked_reason: '', blocked_at: null }
    expect(usageText({ quota_bytes: 5 * GB, usage })).toBe('512 MB of 5 GB used')
    expect(usageText({ quota_bytes: 0, usage })).toBe('512 MB used, no storage limit')
    expect(usageText({ quota_bytes: 5 * GB, usage: null })).toBe('Room for 5 GB')
  })

  it('tells full and nearly full mailboxes apart, never without a quota', () => {
    const usage = { messages: 1, blocked: false, blocked_reason: '', blocked_at: null }
    expect(fullness({ quota_bytes: 1000, usage: { ...usage, used_bytes: 950, nearly_full: true } })).toBe('nearly')
    expect(fullness({ quota_bytes: 1000, usage: { ...usage, used_bytes: 1000, nearly_full: true } })).toBe('full')
    expect(fullness({ quota_bytes: 1000, usage: { ...usage, used_bytes: 1200 } })).toBe('full')
    expect(fullness({ quota_bytes: 1000, usage: { ...usage, used_bytes: 800, nearly_full: false } })).toBeNull()
    expect(fullness({ quota_bytes: 0, usage: { ...usage, used_bytes: 5000, nearly_full: false } })).toBeNull()
    expect(fullness({ quota_bytes: 1000, usage: null })).toBeNull()
    expect(fullnessText('nearly')).toBe('Nearly full')
    expect(fullnessText('full')).toBe('Full')
  })
})

describe('limitsChange', () => {
  const current = { quota_bytes: 5 * GB, send_per_hour: 100, send_per_day: 500 }

  it('sends only what changed', () => {
    expect(limitsChange(current, { quotaGb: '5', perHour: 100, perDay: 500 }, false).change).toEqual({})
    expect(limitsChange(current, { quotaGb: '2,5', perHour: 50, perDay: 500 }, false).change).toEqual({
      quota_bytes: 2.5 * GB,
      send_per_hour: 50,
    })
  })

  it('lets only admins remove the storage limit', () => {
    expect(limitsChange(current, { quotaGb: '', perHour: 100, perDay: 500 }, true).change).toEqual({ quota_bytes: 0 })
    expect(limitsChange(current, { quotaGb: '', perHour: 100, perDay: 500 }, false).errors.quota).toBeTruthy()
  })

  it('rejects numbers that make no sense', () => {
    const { errors } = limitsChange(current, { quotaGb: 'lots', perHour: 0, perDay: null }, true)
    expect(errors.quota).toBeTruthy()
    expect(errors.perHour).toBeTruthy()
    expect(errors.perDay).toBeTruthy()
  })
})

describe('addresses', () => {
  it('checks the part before the @', () => {
    expect(validateLocalPart('info')).toBeNull()
    expect(validateLocalPart('First.Last+news')).toBeNull()
    expect(validateLocalPart('')).toBeTruthy()
    expect(validateLocalPart('info@example.com')).toBe('Enter only the part before the @.')
    expect(validateLocalPart('two words')).toBeTruthy()
    expect(validateLocalPart('.dot')).toBeTruthy()
  })

  it('checks a domain for e-mail', () => {
    expect(validateMailDomain('Example.com.')).toBeNull()
    expect(validateMailDomain('')).toBeTruthy()
    expect(validateMailDomain('you@example.com')).toBeTruthy()
    expect(validateMailDomain('203.0.113.5')).toBeTruthy()
  })

  it('checks the addresses to forward to', () => {
    expect(checkTargets(['a@example.com'])).toBeNull()
    expect(checkTargets([])).toBe('Add at least one address to deliver to.')
    expect(checkTargets(Array.from({ length: TARGETS_MAX + 1 }, (_, i) => `a${i}@example.com`))).toBe(
      'Add at most 50 addresses.',
    )
  })

  it('suggests every mailbox and forwarding address, but not catch-alls', () => {
    expect(
      addressSuggestions(
        [{ address: 'Bob@example.com' }, { address: 'anna@example.org' }],
        [
          { address: 'sales@example.com', catch_all: false },
          { address: '*@example.com', catch_all: true },
          { address: 'bob@example.com', catch_all: false },
        ],
      ),
    ).toEqual([
      { address: 'anna@example.org', hint: 'Mailbox' },
      { address: 'bob@example.com', hint: 'Mailbox' },
      { address: 'sales@example.com', hint: 'Forwarding' },
    ])
  })

  it('names the catch-all and lists it last', () => {
    const all = { catch_all: true, address: '*@example.com', domain: 'example.com' }
    const sales = { catch_all: false, address: 'sales@example.com', domain: 'example.com' }
    expect(aliasTitle(all)).toBe('All other addresses @example.com')
    expect(aliasTitle(sales)).toBe('sales@example.com')
    expect(sortAliases([all, sales])).toEqual([sales, all])
  })
})

describe('settings for mail programs', () => {
  it('lists the server, the ports and the words mail programs use', () => {
    const rows = clientRows({
      server: 'mail.example.com',
      imap_port: 993,
      smtp_port: 465,
      smtp_starttls_port: 587,
      user_name_is_address: true,
    })
    expect(rows[0]).toEqual({ label: 'Server (incoming and outgoing)', value: 'mail.example.com', copy: 'the server name' })
    expect(rows.map((row) => row.value)).toContain('Port 993, SSL/TLS')
    expect(rows.map((row) => row.value)).toContain('Port 465, SSL/TLS, or port 587, STARTTLS')
    expect(rows.map((row) => row.value)).toContain('The full e-mail address')
  })

  it('names what each Copy button copies, and the user name for one mailbox', () => {
    const client = {
      server: 'mail.example.com',
      imap_port: 993,
      smtp_port: 465,
      smtp_starttls_port: 587,
      user_name_is_address: true,
      dav_url: 'https://mail.example.com/dav/',
    }
    const copies = clientRows(client).filter((row) => row.copy).map((row) => row.copy)
    expect(new Set(copies).size).toBe(copies.length)
    const user = clientRows(client, 'info@example.com').find((row) => row.label === 'User name')
    expect(user).toEqual({ label: 'User name', value: 'info@example.com', copy: 'the user name' })
  })
})

describe('DNS records', () => {
  it('maps the status of a record', () => {
    expect(recordStatus('ok')).toEqual({ tone: 'positive', label: 'Set up' })
    expect(recordStatus('different').tone).toBe('warning')
    expect(recordStatus('something new')).toEqual(recordStatus('unknown'))
  })

  it('names the domain itself @ and counts what is left to do', () => {
    expect(recordName({ name: '' })).toBe('@')
    expect(recordName({ name: '_dmarc' })).toBe('_dmarc')
    expect(recordsNeedWork([{ status: 'ok' }, { status: 'missing' }, { status: 'unknown' }])).toBe(2)
  })

  it('keeps recommended records apart from the ones mail needs', () => {
    const records = [
      { status: 'ok' },
      { status: 'missing', optional: true },
      { status: 'different', optional: true },
      { status: 'ok', optional: true },
    ]
    expect(recordsNeedWork(records)).toBe(0)
    expect(recommendedOpen(records)).toBe(2)
    expect(recordStatus('missing', true)).toEqual({ tone: 'neutral', label: 'Recommended' })
    expect(recordStatus('ok', true).label).toBe('Set up')
    expect(recordStatus('unknown', true).label).toBe("Couldn't check")
    expect(recordPurpose('autoconfig')).toBe('Lets mail programs set themselves up')
    expect(recordPurpose('autodiscover')).toBe('Lets Outlook set itself up')
  })

  it('groups the records for setting up programs and says how far they are', () => {
    expect(isSetupRecord({ kind: 'srv-imaps' })).toBe(true)
    expect(isSetupRecord({ kind: 'txt-carddav' })).toBe(true)
    expect(isSetupRecord({ kind: 'mx' })).toBe(false)
    expect(isSetupRecord({ kind: 'mail-host-a' })).toBe(false)
    expect(setupProgress([{ status: 'missing' }, { status: 'missing' }])).toEqual({ tone: 'neutral', label: 'Recommended' })
    expect(setupProgress([{ status: 'ok' }, { status: 'different' }, { status: 'missing' }])).toEqual({
      tone: 'neutral',
      label: '1 of 3 set up',
    })
    expect(setupProgress([{ status: 'ok' }, { status: 'ok' }])).toEqual({ tone: 'positive', label: 'All set up' })
  })

  it('says how long a value may be kept in words', () => {
    expect(cacheTimeText(3600)).toBe('1 hour')
    expect(cacheTimeText(300)).toBe('5 minutes')
    expect(cacheTimeText(86400)).toBe('1 day')
    expect(cacheTimeText(0)).toBe('Default')
  })
})

describe('sender names, app passwords and organisations', () => {
  it('accepts what the mail server accepts as a sender name', () => {
    expect(validateDisplayName('')).toBeNull()
    expect(validateDisplayName('  Anna Muster  ')).toBeNull()
    expect(validateDisplayName('a'.repeat(64))).toBeNull()
    expect(validateDisplayName('a'.repeat(65))).toMatch(/64/)
    expect(validateDisplayName('Anna\nMuster')).toBe('Use a single line.')
    expect(validateDisplayName('Anna <a@x>')).toMatch(/Leave out/)
    expect(validateDisplayName('Anna; Max')).toMatch(/Leave out/)
    expect(validateDisplayName('"Anna"')).toMatch(/Leave out/)
  })

  it('needs a name for an app password and an organisation', () => {
    expect(validateAppPasswordName(' ')).toMatch(/Enter/)
    expect(validateAppPasswordName('Phone')).toBeNull()
    expect(validateAppPasswordName('x'.repeat(65))).toMatch(/64/)
    expect(validateOrganisationName('')).toMatch(/Enter/)
    expect(validateOrganisationName('Acme')).toBeNull()
  })

  it('tells when an app password was last used', () => {
    const format = (value: string) => `at ${value}`
    expect(appPasswordUse({ last_used_at: null, last_used_network: '' }, format)).toBe('Not used yet')
    expect(appPasswordUse({ last_used_at: 'T', last_used_network: '203.0.113.0/24' }, format)).toBe(
      'Last used at T from 203.0.113.0/24',
    )
    expect(appPasswordUse({ last_used_at: 'T', last_used_network: '' }, format)).toBe('Last used at T')
  })

  it('describes the organisation of a domain', () => {
    expect(organisationSentence(null)).toBe('This domain stands alone.')
    const organisation = { id: 'o1', name: 'Acme', own: true, domains: ['acme.org', 'acme.net'] }
    expect(organisationSentence(organisation)).toBe('Part of Acme.')
    expect(organisationDomainsText(organisation)).toBe('Together with acme.org, acme.net.')
    expect(organisationDomainsText({ ...organisation, domains: [] })).toBe('No other domains you can see belong to it.')
  })
})

describe('shared mailboxes', () => {
  const person = (address: string) => ({ mailbox_id: '1', address, display_name: '', rights: ['read'], active: true })
  const box = (address: string) => ({ mailbox_id: '2', address, kind: 'shared' as const, rights: ['read'], active: true })

  it('sums up who uses a shared mailbox', () => {
    expect(accessFacts({ kind: 'shared', shared_with: [], access_to: [] })).toEqual(['Nobody has access yet'])
    expect(
      accessFacts({
        kind: 'shared',
        shared_with: [person('a@x.com'), person('b@x.com'), person('c@x.com')],
        access_to: [],
      }),
    ).toEqual(['Used by a@x.com, b@x.com and 1 more'])
  })

  it('sums up what a personal mailbox uses and who it is shared with, and says nothing when there is nothing', () => {
    expect(accessFacts({ kind: 'personal', shared_with: [], access_to: [] })).toEqual([])
    expect(accessFacts({ kind: 'personal', shared_with: [person('ben@x.com')], access_to: [box('info@x.com')] })).toEqual([
      'Has access to info@x.com',
      'Shared with ben@x.com',
    ])
  })

  it('names who may write to an address only when it is limited', () => {
    expect(senderPolicyText('anyone')).toBe('')
    expect(senderPolicyText('organisation')).toBe('Only the organisation may write to it')
    expect(senderPolicyText('members')).toBe('Only its members may write to it')
    expect(senderPolicyText('chosen')).toBe('Only chosen senders may write to it')
    expect(SENDER_POLICIES().map((policy) => policy.value)).toEqual(['anyone', 'organisation', 'members', 'chosen'])
  })

  it('checks the chosen senders', () => {
    expect(checkSenders([])).toBe('Add at least one address or domain that may write.')
    expect(checkSenders(['partner.com'])).toBeNull()
    expect(checkSenders(Array.from({ length: 101 }, (_, i) => `a${i}@x.com`))).toBe('Add at most 100 addresses and domains.')
  })
})

describe('own name for mail programs', () => {
  it('suggests and checks the name', () => {
    expect(suggestedClientHost('example.com')).toBe('mail.example.com')
    expect(validateClientHost('Mail.Example.com.', 'example.com')).toBeUndefined()
    expect(validateClientHost('', 'example.com')).toMatch(/Enter a name/)
    expect(validateClientHost('example.com', 'example.com')).toMatch(/must end in .example.com/)
    expect(validateClientHost('mail.other.com', 'example.com')).toMatch(/must end in/)
    expect(validateClientHost('mail example.com', 'example.com')).toMatch(/no spaces/)
  })

  it('says what mail programs use', () => {
    expect(clientHostSentence(null, 'mx.host.net')).toBe('Mail programs connect to mx.host.net, the name of the mail server.')
    expect(clientHostSentence({ name: 'mail.example.com', record: 'cname', in_use: true }, 'mx.host.net')).toBe(
      'Mail programs of this domain connect to mail.example.com.',
    )
    expect(clientHostSentence({ name: 'mail.example.com', record: 'address', in_use: false }, 'mx.host.net')).toMatch(
      /keep connecting to mx.host.net until mail.example.com points to this server/,
    )
    expect(recordPurpose('client-host-a')).toMatch(/own name/)
  })
})

describe('reports about encrypted delivery', () => {
  it('sums up how deliveries went', () => {
    expect(tlsReportSummary({ days: 30, reports: 0, success: 0, failure: 0 })).toEqual({
      tone: 'neutral',
      label: 'No reports',
      text: 'No reports from other servers in the last 30 days.',
    })
    expect(tlsReportSummary({ days: 30, reports: 1, success: 120, failure: 0 }).text).toBe(
      'All 120 connections were encrypted (1 report in the last 30 days).',
    )
    const bad = tlsReportSummary({ days: 30, reports: 3, success: 90, failure: 10 })
    expect(bad.tone).toBe('warning')
    expect(bad.text).toBe('10 of 100 connections could not be encrypted (3 reports in the last 30 days).')
  })

  it('says what a failure means', () => {
    expect(tlsResultText('certificate-expired')).toBe('The certificate had expired')
    expect(tlsResultText('something-new')).toBe('Reported as “something-new”')
  })
})

describe('the deliverability check', () => {
  const result = (name: string, state: string, value = 'pass') => ({ name, result: value, state })

  it('sums up the last check', () => {
    expect(deliverabilitySummary({ domain: 'example.org', state: 'none', results: [] }).label).toBe('Not checked')
    expect(deliverabilitySummary({ domain: 'example.org', state: 'waiting', results: [] }).label).toBe('Waiting')
    expect(deliverabilitySummary({ domain: 'example.org', state: 'no_answer', results: [] }).tone).toBe('warning')
    const fine = deliverabilitySummary({
      domain: 'example.org',
      state: 'answered',
      results: [result('spf', 'ok'), result('dkim', 'ok'), result('x-new', 'unknown', 'odd')],
    })
    expect(fine).toEqual({ tone: 'positive', label: 'Passed', text: 'Receivers can tell that mail from example.org is genuine.' })
    const bad = deliverabilitySummary({
      domain: 'example.org',
      state: 'answered',
      results: [result('spf', 'ok'), result('dmarc', 'error', 'fail'), result('iprev', 'warning', 'fail')],
    })
    expect(bad.tone).toBe('warning')
    expect(bad.text).toBe('2 checks did not pass: receivers may put mail from example.org in spam or refuse it.')
  })

  it('names checks and their outcome without the technical names', () => {
    expect(checkLabel('spf')).toBe('Sent from a server the domain allows')
    expect(checkLabel('x-new')).toBe('x-new')
    expect(checkOutcome(result('dkim', 'error', 'fail'))).toEqual({ tone: 'warning', label: 'Failed' })
    expect(checkOutcome(result('spamassassin', 'ok', 'ham')).label).toBe('Not spam')
    expect(checkOutcome(result('spamassassin', 'error', 'spam')).label).toBe('Looks like spam')
    expect(checkOutcome(result('x-new', 'unknown', 'odd'))).toEqual({ tone: 'neutral', label: 'odd' })
  })
})

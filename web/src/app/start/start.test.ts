import { describe, expect, it } from 'vitest'
import type { BackupRun, BackupStatus, BackupTarget } from '../../modules/backups/api.ts'
import type { MailDomain, Mailbox } from '../../modules/mail/types.ts'
import type { ServiceStatus } from '../../modules/status/api.ts'
import type { MailHealth } from '../../shared/settings/index.ts'
import {
  addDomainHref,
  attention,
  daysUntil,
  domainCounts,
  domainsDetail,
  firstSteps,
  healthVersion,
  lastBackup,
  relativeTime,
  share,
  showFirstSteps,
  stepsProgress,
  storage,
} from './start.ts'

const NOW = new Date('2026-11-30T12:00:00Z')

function domain(name: string, over: Partial<MailDomain> = {}): MailDomain {
  return {
    domain: name,
    active: true,
    activated_at: null,
    checked_at: null,
    problem: '',
    mailboxes: 0,
    aliases: 0,
    dkim_selector: '',
    dkim_record: '',
    created_at: '2026-01-01T00:00:00Z',
    organisation: null,
    ...over,
  }
}

function mailbox(address: string, used: number, over: Partial<Mailbox> = {}, blocked = false): Mailbox {
  const [local, dom] = address.split('@')
  return {
    id: address,
    address,
    domain: dom,
    local_part: local,
    quota_bytes: 0,
    send_per_hour: 100,
    send_per_day: 500,
    created_at: '2026-01-01T00:00:00Z',
    usage: { used_bytes: used, messages: 1, blocked, blocked_reason: blocked ? 'sent too much' : '', blocked_at: null },
    display_name: '',
    app_passwords_only: false,
    kind: 'personal',
    keep_sent_copy: false,
    shared_with: [],
    access_to: [],
    ...over,
  }
}

function status(over: Partial<ServiceStatus> = {}): ServiceStatus {
  return {
    mail_host: 'mail.example.com',
    service_set_up: true,
    reachable: true,
    in_sync: true,
    problem: '',
    listeners: [],
    certificate_expires: '2027-02-01T00:00:00Z',
    queue_length: 0,
    ...over,
  }
}

function run(status: BackupRun['status'], finished: string): BackupRun {
  return {
    id: finished,
    trigger: 'schedule',
    status,
    started_at: finished,
    finished_at: finished,
    snapshot_id: '',
    files: 1,
    bytes: 1,
    new_bytes: 1,
    uploaded: 1,
    pruned: 0,
    error: status === 'failed' ? 'boom' : '',
  }
}

function target(name: string, over: Partial<BackupTarget> = {}): BackupTarget {
  return {
    id: name,
    name,
    type: 'local',
    description: '',
    settings: {} as BackupTarget['settings'],
    credentials_set: null,
    repository_id: '',
    schedule: { times: ['03:00'], alert_after_days: 3 },
    retention: { last: 0, daily: 7, weekly: 4, monthly: 6 },
    parts: ['server', 'mail'],
    restore_only: false,
    next_run: null,
    last_run: null,
    last_success: null,
    overdue: false,
    running: null,
    checked_at: null,
    check_error: '',
    created_at: '',
    updated_at: '',
    ...over,
  }
}

const backups = (targets: BackupTarget[], over: Partial<BackupStatus> = {}): BackupStatus => ({
  recovery_key_set: true,
  targets,
  ...over,
})

describe('first steps', () => {
  it('starts with adding a domain on a new server', () => {
    const steps = firstSteps({ domains: [], backupPlaces: 0 })
    expect(steps.map((step) => step.done)).toEqual([false, false, false, false])
    expect(steps[0].href).toBe(addDomainHref())
    expect(addDomainHref()).toBe('#/domains?new=1')
    expect(showFirstSteps(steps)).toBe(true)
    expect(stepsProgress(steps)).toBe('0 of 4 done')
  })

  it('leads to the records of the domain that waits for them', () => {
    const steps = firstSteps({ domains: [domain('a.example', { active: true }), domain('b.example', { active: false })], backupPlaces: null })
    const records = steps.find((step) => step.id === 'records')
    expect(records?.done).toBe(true)
    const waiting = firstSteps({ domains: [domain('b.example', { active: false })], backupPlaces: null }).find((step) => step.id === 'records')
    expect(waiting).toMatchObject({ done: false, href: '#/domains/b.example/dns' })
  })

  it('go away once a domain receives mail and has a mailbox, even without backups', () => {
    const steps = firstSteps({ domains: [domain('a.example', { mailboxes: 1 })], backupPlaces: 0 })
    expect(steps.find((step) => step.id === 'backups')?.done).toBe(false)
    expect(showFirstSteps(steps)).toBe(false)
  })
})

describe('needs attention', () => {
  it('is empty when everything works', () => {
    expect(
      attention({
        now: NOW,
        domains: [domain('a.example', { mailboxes: 1 })],
        mailboxes: [mailbox('me@a.example', 10)],
        status: status(),
        health: { mail_host: 'mail.example.com', checks: [{ id: 'ptr', state: 'ok', found: [], expected: [], detail: '' }] },
        backups: backups([target('box', { last_success: run('succeeded', '2026-11-30T03:00:00Z'), last_run: run('succeeded', '2026-11-30T03:00:00Z') })]),
        firstSteps: false,
      }),
    ).toEqual([])
  })

  it('adds nothing for data that has not loaded', () => {
    expect(attention({ now: NOW, firstSteps: false })).toEqual([])
  })

  it('names domains waiting for their records with a link to them, but not while the first steps show', () => {
    const domains = [domain('a.example'), domain('b.example', { active: false, problem: 'MX points elsewhere' })]
    const items = attention({ now: NOW, domains, firstSteps: false })
    expect(items).toEqual([
      expect.objectContaining({
        id: 'domain:b.example',
        detail: 'MX points elsewhere',
        action: { label: 'Show records', href: '#/domains/b.example/dns' },
      }),
    ])
    expect(attention({ now: NOW, domains, firstSteps: true })).toEqual([])
  })

  it('links blocked mailboxes to their page to allow sending again', () => {
    const items = attention({ now: NOW, mailboxes: [mailbox('ok@a.example', 1), mailbox('spam@a.example', 1, {}, true)], firstSteps: false })
    expect(items).toEqual([
      expect.objectContaining({
        id: 'mailbox:spam@a.example',
        detail: 'sent too much',
        action: { label: 'Allow sending', href: '#/domains/a.example/mailboxes/spam' },
      }),
    ])
  })

  it('puts failing server checks first when they stop mail, and sends settings problems to the settings', () => {
    const health: MailHealth = {
      mail_host: 'mail.example.com',
      checks: [
        { id: 'blocklists', state: 'warning', found: ['list.example'], expected: [], detail: '' },
        { id: 'ptr', state: 'warning', found: [], expected: [], detail: '' },
        { id: 'outbound_port', state: 'error', found: [], expected: [], detail: '' },
        { id: 'certificate', state: 'unknown', found: [], expected: [], detail: '' },
      ],
    }
    const items = attention({ now: NOW, health, firstSteps: false })
    expect(items.map((item) => [item.id, item.severity])).toEqual([
      ['outbound_port', 'stops'],
      ['ptr', 'warning'],
      ['blocklists', 'warning'],
    ])
    expect(items[0].action.href).toBe('#/status')
    expect(items[2].action.href).toBe('#/settings')
    expect(items[0].title).toBe("This server can't reach other mail servers.")
  })

  it('warns about a certificate that runs out soon or has run out, and a growing queue', () => {
    const soon = attention({ now: NOW, status: status({ certificate_expires: '2026-12-05T12:00:00Z', queue_length: 51 }), firstSteps: false })
    expect(soon.map((item) => [item.id, item.severity, item.title])).toEqual([
      ['certificate', 'warning', 'The certificate of mail.example.com runs out in 5 days.'],
      ['queue', 'warning', '51 messages are waiting to be sent.'],
    ])
    expect(soon[1].action.href).toBe('#/queue')
    const gone = attention({ now: NOW, status: status({ certificate_expires: '2026-11-01T00:00:00Z', queue_length: 50 }), firstSteps: false })
    expect(gone.map((item) => [item.id, item.severity])).toEqual([['certificate', 'stops']])
  })

  it("prefers the server's check over the service's report of the same thing", () => {
    const items = attention({
      now: NOW,
      status: status({ reachable: false }),
      health: { mail_host: '', checks: [{ id: 'service', state: 'error', found: [], expected: [], detail: '' }] },
      firstSteps: false,
    })
    expect(items).toHaveLength(1)
    expect(items[0].title).toBe("The mail service isn't running or can't be reached.")
  })

  it('says nothing about a server that runs without its mail service', () => {
    expect(attention({ now: NOW, status: status({ service_set_up: false, reachable: false }), firstSteps: false })).toEqual([])
  })

  it('asks for backups once the first steps are gone, and names failed and overdue places', () => {
    expect(attention({ now: NOW, backups: backups([]), firstSteps: true })).toEqual([])
    expect(attention({ now: NOW, backups: backups([target('old', { restore_only: true })]), firstSteps: false })).toEqual([
      expect.objectContaining({ id: 'backups', action: { label: 'Set up backups', href: '#/backups' } }),
    ])
    const items = attention({
      now: NOW,
      backups: backups(
        [
          target('box', { last_run: run('failed', '2026-11-30T03:00:00Z'), last_success: run('succeeded', '2026-11-28T03:00:00Z') }),
          target('nas', { overdue: true }),
          target('busy', { overdue: true, running: { started_at: '' } as BackupTarget['running'] }),
        ],
        { recovery_key_unconfirmed: true },
      ),
      firstSteps: false,
    })
    expect(items.map((item) => item.title)).toEqual([
      'The last backup to box failed.',
      'No backup to nas for a while.',
      'Nobody has confirmed yet that the recovery key is kept safe.',
    ])
    expect(items[0].detail).toBe('The last one that worked was 2 days ago.')
  })
})

describe('at a glance', () => {
  it('counts domains, mailboxes and forwarding addresses', () => {
    const counts = domainCounts([domain('a.example', { mailboxes: 2, aliases: 1 }), domain('b.example', { active: false, mailboxes: 1 })])
    expect(counts).toEqual({ domains: 2, active: 1, waiting: 1, mailboxes: 3, aliases: 1 })
    expect(domainsDetail(counts)).toBe('1 receive mail, 1 waiting')
    expect(domainsDetail(domainCounts([]))).toBe('None yet')
    expect(domainsDetail(domainCounts([domain('a.example')]))).toBe('Receives mail')
  })

  it('adds up storage and lists the largest mailboxes', () => {
    const result = storage(
      [mailbox('a@x.example', 10), mailbox('b@x.example', 30), mailbox('c@x.example', 0), mailbox('d@x.example', 0, { usage: null }), mailbox('e@x.example', 30, {}, true)],
      2,
    )
    expect(result.used).toBe(70)
    expect(result.largest.map((m) => m.address)).toEqual(['b@x.example', 'e@x.example'])
    expect(result.blocked).toBe(1)
  })

  it('finds the newest backup that worked', () => {
    expect(lastBackup(backups([]))).toBeNull()
    expect(
      lastBackup(
        backups([
          target('a', { last_success: run('succeeded', '2026-11-29T03:00:00Z') }),
          target('b', { last_success: run('succeeded', '2026-11-30T03:00:00Z') }),
          target('c', { restore_only: true, last_success: run('succeeded', '2026-11-30T10:00:00Z') }),
        ]),
      ),
    ).toEqual({ at: '2026-11-30T03:00:00Z', place: 'b' })
  })

  it('counts days until a date', () => {
    expect(daysUntil(null, NOW)).toBeNull()
    expect(daysUntil('0001-01-01T00:00:00Z', NOW)).toBeNull()
    expect(daysUntil('2026-12-10T12:00:00Z', NOW)).toBe(10)
    expect(daysUntil('2026-11-29T12:00:00Z', NOW)).toBe(-1)
  })

  it('says times relative to now', () => {
    expect(relativeTime('2026-11-30T11:59:50Z', NOW)).toBe('just now')
    expect(relativeTime('2026-11-30T11:55:00Z', NOW)).toBe('5 minutes ago')
    expect(relativeTime('2026-11-30T09:00:00Z', NOW)).toBe('3 hours ago')
    expect(relativeTime('2026-11-29T12:00:00Z', NOW)).toBe('yesterday')
    expect(relativeTime('nonsense', NOW)).toBe('at an unknown time')
  })

  it('keys the checks like Server status does', () => {
    expect(healthVersion({ mail_host: 'mail.example.com', postmaster_address: 'pm@example.com', mail_blocklists: ['a', 'b'] })).toBe(
      'mail.example.com|pm@example.com|a,b',
    )
  })

  it('bounds shares', () => {
    expect(share(5, 10)).toBe(0.5)
    expect(share(5, 0)).toBe(0)
    expect(share(20, 10)).toBe(1)
  })
})

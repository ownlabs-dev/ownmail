import { describe, expect, it } from 'vitest'
import { describeActivity, describeActor, describeDetail, nextLimit } from './sentences.ts'

const entry = (action: string, target = '') => ({ actor: 'anna', action, target })

describe('describeActivity', () => {
  it.each([
    ['setup', '', 'anna set up the mail server'],
    ['session.create', '', 'anna signed in'],
    ['admin.create', 'max@example.com', 'anna added the administrator max@example.com'],
    ['admin.delete', 'max@example.com', 'anna removed the administrator max@example.com'],
    ['admin.password', '', 'anna changed their password'],
    ['admin.two-factor-on', 'anna@example.com', 'anna turned on two-factor sign-in'],
    ['admin.two-factor-off', 'anna@example.com', 'anna turned off two-factor sign-in'],
    ['admin.backup-codes', 'anna@example.com', 'anna made new backup codes for two-factor sign-in'],
    ['admin.notices', 'anna@example.com', 'anna changed whether they get mails about problems'],
    ['token.create', 'AI assistant', 'anna added the access token AI assistant'],
    ['token.delete', 'AI assistant', 'anna deleted the access token AI assistant'],
    ['settings.update', '', 'anna changed the settings'],
    ['backup.target_add', 'Storage Box', 'anna added Storage Box as a place for backups'],
    ['backup.run', 'Storage Box', 'A backup to Storage Box ended'],
    ['notice.sent', 'ops@example.com', 'ops@example.com was told by mail about problems on the server'],
    ['backup.recovery_key_shown', '', 'anna looked at the recovery key of the backups'],
    ['mailbox.backup_excluded', 'info@example.com', 'anna changed whether info@example.com is backed up'],
    ['mail.mailbox.restored', 'info@example.com', 'Mail of info@example.com was brought back from a backup'],
    ['settings.updates', '', 'anna changed how the server updates'],
    ['update.start', '0.2.0', 'anna started the update to version 0.2.0'],
  ])('describes %s', (action, target, sentence) => {
    expect(describeActivity(entry(action, target))).toBe(sentence)
  })

  it('falls back to a neutral sentence for unknown actions', () => {
    expect(describeActivity(entry('something.new', 'example.com'))).toBe('anna made a change to example.com')
    expect(describeActivity(entry('something.new'))).toBe('anna made a change')
  })

  it('copes with a missing target and a missing actor', () => {
    expect(describeActivity(entry('mail.mailbox.create'))).toBe('anna created a mailbox')
    expect(describeActivity({ actor: '', action: 'session.create', target: '' })).toBe('Someone signed in')
  })
})

describe('e-mail activity', () => {
  it.each([
    ['settings.update', '', 'anna changed the settings'],
    ['mail.domain.enable', 'example.com', 'anna added the domain example.com'],
    ['mail.domain.delete', 'example.com', 'anna deleted the domain example.com'],
    ['mail.mailbox.create', 'info@example.com', 'anna created the mailbox info@example.com'],
    ['mail.mailbox.password', 'info@example.com', 'anna changed the password of info@example.com'],
    ['mail.mailbox.limits', 'info@example.com', 'anna changed the limits of info@example.com'],
    ['mail.mailbox.delete', 'info@example.com', 'anna deleted the mailbox info@example.com'],
    ['mail.mailbox.unblock', 'info@example.com', 'anna let info@example.com send again'],
    ['mail.alias.create', 'sales@example.com', 'anna added forwarding for sales@example.com'],
    ['mail.alias.update', '*@example.com', 'anna changed the forwarding of all other addresses @example.com'],
    ['mail.alias.delete', 'sales@example.com', 'anna deleted the forwarding of sales@example.com'],
    ['mail.domain.relay', 'example.com', 'anna changed the server mail from example.com goes out through'],
  ])('describes %s', (action, target, sentence) => {
    expect(describeActivity(entry(action, target))).toBe(sentence)
  })

  it('describes what the system and the mail server did', () => {
    expect(describeActivity({ actor: 'system', action: 'mail.domain.activate', target: 'example.com' })).toBe(
      'example.com started receiving mail here',
    )
    expect(describeActivity({ actor: 'mail', action: 'mail.mailbox.blocked', target: 'info@example.com' })).toBe(
      'The mail server stopped info@example.com from sending',
    )
    expect(describeActivity({ actor: 'mail', action: 'mail.delivery.bounced', target: 'info@example.com' })).toBe(
      'Mail from info@example.com could not be delivered',
    )
    expect(describeActivity({ actor: 'mail', action: 'mail.mailbox.send-limit', target: 'info@example.com' })).toBe(
      'info@example.com reached its sending limit',
    )
    expect(describeActivity({ actor: 'mail', action: 'mail.mailbox.sign-in-failures', target: 'info@example.com' })).toBe(
      'Many failed sign-ins to info@example.com',
    )
  })

  it('turns the details into plain words', () => {
    expect(describeDetail({ action: 'mail.mailbox.create', detail: 'quota 5120 MiB, 100 messages per hour, 500 per day' })).toBe(
      'Storage 5 GB · 100 messages an hour · 500 a day',
    )
    expect(describeDetail({ action: 'mail.mailbox.limits', detail: 'no quota, 50 messages per hour, 200 per day' })).toBe(
      'No storage limit · 50 messages an hour · 200 a day',
    )
    expect(describeDetail({ action: 'mail.domain.enable', detail: 'DKIM selector op202611' })).toBe('')
    expect(describeDetail({ action: 'mail.domain.activate', detail: 'MX points to mail.example.com' })).toBe(
      'Its mail records point to mail.example.com',
    )
    expect(describeDetail({ action: 'mail.domain.delete', detail: '2 mailboxes, 1 aliases' })).toBe(
      '2 mailboxes, 1 forwarding address',
    )
    expect(describeDetail({ action: 'mail.alias.update', detail: 'was a@example.com; to b@example.org' })).toBe(
      'Was a@example.com · To b@example.org',
    )
  })
})

describe('nextLimit', () => {
  it('steps from 50 to 100 to 200 and then stops', () => {
    expect(nextLimit(50)).toBe(100)
    expect(nextLimit(100)).toBe(200)
    expect(nextLimit(200)).toBeNull()
  })
})

describe('describeActor', () => {
  it('names someone when the actor is unknown', () => {
    expect(describeActor('anna')).toBe('anna')
    expect(describeActor('')).toBe('Someone')
  })
})

describe('describeDetail', () => {
  it.each([
    ['setup', 'first admin created', /^$/],
    ['token.create', 'write access, expires after 90 days', /^Read and change · Stops working after 90 days$/],
    ['token.create', 'read access, never expires', /^Read only · Never expires$/],
    [
      'token.create',
      'write access, expires after 1 days, may forward mail to outside addresses',
      /^Read and change · Stops working after 1 day · May forward mail to outside addresses$/,
    ],
    ['admin.notices', 'off', /^Off$/],
    ['mail.alias.update', 'was *@example.com; to b@example.org; hidden from the address book', /^Was all other addresses @example.com · To b@example.org · Hidden from the address book$/],
    [
      'mail.delivery.not-forwarded',
      'a message to sales@example.com was not forwarded to a@example.net, b@example.net: it was judged as junk (score 6.5)',
      /^To a@example\.net, b@example\.net · It looked like spam$/,
    ],
    [
      'mail.delivery.not-forwarded',
      'a message to sales@example.com was not forwarded to a@example.net: the domain example.com reached its limit of 300 messages per hour',
      /^To a@example\.net · example\.com reached its limit of 300 messages an hour$/,
    ],
    [
      'mail.delivery.not-forwarded',
      'a delivery report for x@example.com was not passed on: it was judged as junk (score 9)',
      /^Delivery report · It looked like spam$/,
    ],
    ['mail.blocklist.refused', 'the blocklist zen.spamhaus.org refused to answer', /^Incoming mail is not checked/],
    ['unknown.action', 'raw', /^raw$/],
  ])('%s %s', (action, detail, want) => {
    expect(describeDetail({ action, detail })).toMatch(want)
  })
})

describe('mail service sentences', () => {
  it('describes lists that stop answering and mail that was not forwarded', () => {
    expect(describeActivity({ actor: 'mail', action: 'mail.blocklist.refused', target: 'zen.spamhaus.org' })).toBe(
      'The list of spam senders zen.spamhaus.org stopped answering this server',
    )
    expect(describeActivity({ actor: 'mail', action: 'mail.delivery.not-forwarded', target: '*@example.com' })).toBe(
      'Mail to all other addresses @example.com was not forwarded',
    )
    expect(describeActivity({ actor: 'mail', action: 'mail.delivery.not-forwarded', target: '' })).toBe(
      'Mail was not forwarded',
    )
  })
})

describe('organisations, display names and app passwords', () => {
  it.each([
    ['mail.organisation.create', 'Acme', 'anna created the organisation Acme'],
    ['mail.organisation.rename', 'Acme Ltd', 'anna renamed an organisation to Acme Ltd'],
    ['mail.organisation.delete', 'Acme', 'anna deleted the organisation Acme'],
    ['mail.domain.organisation', 'example.com', 'anna changed the organisation of example.com'],
    ['mail.mailbox.display-name', 'info@example.com', 'anna changed the display name of info@example.com'],
    ['mail.mailbox.app-passwords-only', 'info@example.com', 'anna changed how mail programs sign in to info@example.com'],
    ['mail.mailbox.app-password-create', 'info@example.com', 'anna created an app password for info@example.com'],
    ['mail.mailbox.app-password-revoke', 'info@example.com', 'anna deleted an app password of info@example.com'],
    ['mail.mailbox.sending-key-create', 'info@example.com', 'anna created a sending key for info@example.com'],
  ])('describes %s', (action, target, sentence) => {
    expect(describeActivity(entry(action, target))).toBe(sentence)
  })

  it('describes what a mailbox changed itself', () => {
    const self = (action: string) =>
      describeActivity({ actor: 'info@example.com', action, target: 'info@example.com' })
    expect(self('mail.mailbox.password-changed')).toBe('info@example.com changed its password')
    expect(self('mail.mailbox.display-name-changed')).toBe('info@example.com changed its display name')
    expect(self('mail.mailbox.app-passwords-only')).toBe('info@example.com changed how mail programs sign in to it')
    expect(self('mail.mailbox.app-password-created')).toBe('info@example.com created an app password')
    expect(self('mail.mailbox.sending-key-created')).toBe('info@example.com created a sending key')
    expect(describeActivity({ actor: 'mail', action: 'mail.mailbox.mcp-granted', target: 'info@example.com' })).toBe(
      'A program was connected to info@example.com',
    )
    expect(describeActivity({ actor: 'mail', action: 'mail.mailbox.mcp-revoked', target: '' })).toBe(
      'A connected program was removed from a mailbox',
    )
    expect(self('mail.mailbox.app-password-revoked')).toBe('info@example.com deleted an app password')
    expect(describeActivity({ actor: 'mail', action: 'mail.mailbox.two-factor-on', target: 'info@example.com' })).toBe(
      'info@example.com turned on two-factor sign-in',
    )
    expect(describeActivity({ actor: 'mail', action: 'mail.mailbox.two-factor-off', target: '' })).toBe(
      'A mailbox turned off two-factor sign-in',
    )
    expect(describeActivity({ actor: 'mail', action: 'mail.mailbox.backup-codes', target: 'info@example.com' })).toBe(
      'info@example.com made new backup codes for two-factor sign-in',
    )
    expect(describeActivity({ actor: 'anna', action: 'mail.mailbox.two-factor-reset', target: 'info@example.com' })).toBe(
      'anna turned off two-factor sign-in for info@example.com',
    )
    expect(describeActivity({ actor: 'mail', action: 'mail.mailbox.app-password-revoked', target: '' })).toBe(
      'An app password was deleted',
    )
  })

  it.each([
    ['mail.organisation.create', '', ''],
    ['mail.organisation.rename', 'was Acme', 'Was Acme'],
    ['mail.organisation.delete', 'its domains now stand alone: a.org, b.org', 'Its domains now stand alone: a.org, b.org'],
    ['mail.organisation.delete', '', ''],
    ['mail.domain.organisation', 'stands alone', 'Stands alone'],
    ['mail.domain.organisation', 'into Acme', 'Now part of Acme'],
    ['mail.domain.organisation', 'into Acme with a.org, b.org', 'Now part of Acme · Together with a.org, b.org'],
    [
      'mail.domain.organisation',
      'into Acme with a.org (domains of different owners)',
      'Now part of Acme · Together with a.org · Domains of different owners',
    ],
    ['mail.domain.organisation', 'into Acme (domains of different owners)', 'Now part of Acme · Domains of different owners'],
    ['mail.mailbox.display-name', 'now Anna Muster', 'Now Anna Muster'],
    ['mail.mailbox.display-name', 'removed', 'Removed'],
    ['mail.mailbox.display-name-changed', 'now Anna', 'Now Anna'],
    [
      'mail.mailbox.display-name-changed',
      'now Anna (not taken: changed in the panel at the same time)',
      'Now Anna · Not taken: it was changed here at the same time',
    ],
    ['mail.mailbox.app-passwords-only', 'on', 'Only app passwords work in mail programs'],
    ['mail.mailbox.app-passwords-only', 'off', 'The mailbox password works in mail programs again'],
    [
      'mail.mailbox.app-passwords-only',
      'on (not taken: changed in the panel at the same time)',
      'Only app passwords work in mail programs · Not taken: it was changed here at the same time',
    ],
    ['mail.mailbox.app-password-create', 'Phone', 'Phone'],
    ['mail.mailbox.app-password-revoke', 'Laptop', 'Laptop'],
    ['mail.mailbox.app-password-created', 'Phone', 'Phone'],
    ['mail.mailbox.sending-key-create', 'Shop', 'Shop'],
    ['mail.mailbox.sending-key-created', 'Shop', 'Shop'],
    [
      'mail.mailbox.mcp-granted',
      '"Claude" (name given by the program) from claude.ai may now read mail',
      '"Claude" (name given by the program) from claude.ai may now read mail',
    ],
    ['mail.mailbox.mcp-revoked', 'x from y was disconnected: removed', 'X from y was disconnected: removed'],
    [
      'mail.mailbox.app-password-revoked',
      'Phone (not taken: changed in the panel at the same time)',
      'Phone · Not taken: it was changed here at the same time',
    ],
    [
      'mail.mailbox.password-changed',
      '(not taken: changed in the panel at the same time)',
      'Not taken: it was changed here at the same time',
    ],
  ])('%s %s', (action, detail, want) => {
    expect(describeDetail({ action, detail })).toBe(want)
  })
})

describe('moving mail in and out', () => {
  it.each([
    ['mail.mailbox.import-started', 'anna started importing mail into info@example.com'],
    ['mail.mailbox.import-cancelled', 'anna cancelled an import into info@example.com'],
    ['mail.mailbox.exported', 'anna downloaded all mail of info@example.com'],
  ])('describes %s', (action, sentence) => {
    expect(describeActivity({ actor: 'anna', action, target: 'info@example.com' })).toBe(sentence)
  })

  it('describes how imports ended', () => {
    const say = (action: string, target = 'info@example.com') => describeActivity({ actor: 'mail', action, target })
    expect(say('mail.mailbox.import-finished')).toBe('Importing mail into info@example.com finished')
    expect(say('mail.mailbox.import-failed')).toBe('Importing mail into info@example.com failed')
    expect(say('mail.mailbox.import-paused')).toBe(
      'Importing mail into info@example.com paused until the other server allows more downloads',
    )
    expect(say('mail.mailbox.import-interrupted')).toBe('Importing mail into info@example.com was interrupted by a restart')
    expect(say('mail.mailbox.import-finished', '')).toBe('Importing mail finished')
  })

  it('names the source and the counts, never more', () => {
    expect(describeDetail({ action: 'mail.mailbox.import-started', detail: 'import 3 from me@old.example at imap.old.example' })).toBe(
      'From me@old.example on imap.old.example',
    )
    expect(
      describeDetail({ action: 'mail.mailbox.import-started', detail: 'import 3 from me@old.example at imap.old.example (continued)' }),
    ).toBe('From me@old.example on imap.old.example · Continued')
    expect(describeDetail({ action: 'mail.mailbox.import-started', detail: 'import 4 from file Takeout.zip' })).toBe(
      'From the file Takeout.zip',
    )
    expect(
      describeDetail({ action: 'mail.mailbox.import-finished', detail: 'import 4 from old.mbox: 12 copied, 3 already there, 0 failed' }),
    ).toBe('From old.mbox · 12 copied · 3 already there')
    expect(
      describeDetail({
        action: 'mail.mailbox.import-failed',
        detail: 'import 5 from me at imap.old.example: 0 copied, 0 already there, 2 failed: the other server refused the sign-in',
      }),
    ).toBe('From me on imap.old.example · 0 copied · 2 not copied · The other server refused the sign-in')
    expect(describeDetail({ action: 'mail.mailbox.exported', detail: '' })).toBe('')
    expect(describeDetail({ action: 'mail.mailbox.import-paused', detail: 'something else' })).toBe('something else')
  })
})

describe('changes to mailboxes made here', () => {
  it.each([
    ['mail.domain.activate-manually', 'example.com', 'anna let example.com receive mail here without waiting for its records'],
    ['mail.mailbox.kind', 'info@example.com', 'anna changed what kind of mailbox info@example.com is'],
    ['mail.mailbox.booking', 'room@example.com', 'anna changed the booking rules of room@example.com'],
    ['mail.mailbox.out-of-office', 'info@example.com', 'anna changed the out-of-office reply of info@example.com'],
    ['mail.mailbox.forwarding', 'info@example.com', 'anna changed the forwarding of info@example.com'],
    ['mail.mailbox.may-forward', 'info@example.com', 'anna changed whether the filters of info@example.com may forward mail'],
    ['mail.mailbox.may-use-ai', 'info@example.com', 'anna changed whether connected programs may use info@example.com'],
    ['mail.domain.may-use-ai', 'example.com', 'anna changed whether connected programs may use the mailboxes of example.com'],
    ['mail.mailbox.keep-sent-copy', 'team@example.com', 'anna changed whether team@example.com keeps copies of the mail sent for it'],
    ['mail.mailbox.grant-remove', 'team@example.com', "anna took away someone's access to team@example.com"],
  ])('describes %s', (action, target, sentence) => {
    expect(describeActivity(entry(action, target))).toBe(sentence)
  })

  it.each([
    ['mail.mailbox.create', 'shared; no quota, 100 messages per hour, 500 per day', 'Shared mailbox · No storage limit · 100 messages an hour · 500 a day'],
    ['mail.mailbox.create', 'a room or equipment; quota 1024 MiB, 10 messages per hour, 50 per day', 'Room or equipment · Storage 1 GB · 10 messages an hour · 50 a day'],
    ['mail.mailbox.kind', 'now shared: its password and app passwords were removed and it was signed out everywhere', 'Now a shared mailbox · Its password and app passwords were removed and it was signed out everywhere'],
    ['mail.mailbox.kind', 'now personal, with a new password', 'Now a personal mailbox · With a new password'],
    ['mail.mailbox.out-of-office', 'on from 2026-12-01 to -', 'On from 2026-12-01'],
    ['mail.mailbox.out-of-office', 'off; filters written in a mail program replaced', 'Off · Filters written in a mail program replaced'],
    ['mail.mailbox.forwarding', 'to a@example.org, keeping a copy', 'To a@example.org · A copy stays in the mailbox'],
    ['mail.mailbox.may-forward', 'turned off', 'Off'],
    ['mail.mailbox.keep-sent-copy', 'on', 'On'],
    ['mail.mailbox.grant-remove', 'anna@example.com', 'Taken from anna@example.com'],
    ['mail.mailbox.booking', 'room, bookings are accepted at once; everyone of the organisation may book', 'Room · Bookings are accepted at once · Everyone of the organisation may book'],
  ])('%s: %s', (action, detail, want) => {
    expect(describeDetail({ action, detail })).toBe(want)
  })
})

describe('settings changes', () => {
  it('lists each change in plain words', () => {
    expect(
      describeDetail({
        action: 'settings.update',
        detail: 'mail goes to Junk from spam score 6; mail from unknown senders is delayed briefly (spam protection on)',
      }),
    ).toBe('Mail goes to Junk from spam score 6 · Mail from unknown senders is delayed briefly (spam protection on)')
  })

  it('words the server a domain sends through', () => {
    expect(describeDetail({ action: 'mail.domain.relay', detail: 'smtp.provider.example:587 as me' })).toBe('Through smtp.provider.example:587 as me')
    expect(describeDetail({ action: 'mail.domain.relay', detail: 'smtp.provider.example:465' })).toBe('Through smtp.provider.example:465')
    expect(describeDetail({ action: 'mail.domain.relay', detail: 'removed' })).toBe('Goes out like the mail of the other domains again')
  })
})

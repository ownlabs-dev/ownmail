import { describe, expect, it } from 'vitest'
import type { Email, Mailbox } from './jmap.ts'
import { answerIdentity, forwardSubject, listDate, mailboxTree, quoted, replyRecipients, replySubject } from './text.ts'

const box = (id: string, name: string, parentId: string | null = null, role: string | null = null) =>
  ({ id, name, parentId, role }) as Mailbox

function email(over: Partial<Email>): Email {
  return {
    id: 'e1', threadId: 't', mailboxIds: {}, keywords: {}, from: [], to: [], subject: 'Hello', receivedAt: '2026-03-02T10:00:00Z',
    preview: '', hasAttachment: false, cc: null, bcc: null, replyTo: null, sentAt: '2026-03-02T10:00:00Z', messageId: ['a@x'],
    inReplyTo: null, references: null, attachments: [], textBody: [{ partId: '1', blobId: null, size: 1, name: null, type: 'text/plain', disposition: null, cid: null }],
    bodyValues: { '1': { value: 'line one\n> older\n', isTruncated: false } }, ...over,
  }
}

describe('mail text', () => {
  it('keeps one prefix', () => {
    expect(replySubject('Re: AW: Fwd: Plans')).toBe('Re: Plans')
    expect(forwardSubject('Re: Plans')).toBe('Fwd: Plans')
    expect(replySubject(null)).toBe('Re: ')
  })

  it('orders folders as a tree', () => {
    const tree = mailboxTree([box('a', 'Work'), box('b', 'Apollo', 'a'), box('c', 'Inbox', null, 'inbox')])
    expect(tree.map((x) => `${x.depth}:${x.mailbox.name}`)).toEqual(['0:Work', '1:Apollo', '0:Inbox'])
  })

  it('answers the right people', () => {
    const e = email({
      from: [{ name: 'Ann', email: 'ann@x.test' }],
      replyTo: [{ name: null, email: 'list@x.test' }],
      to: [{ name: null, email: 'me@example.org' }, { name: null, email: 'bob@x.test' }],
      cc: [{ name: null, email: 'ME@example.org' }, { name: null, email: 'cat@x.test' }],
    })
    expect(replyRecipients(e, false, ['me@example.org'])).toEqual({ to: ['list@x.test'], cc: [] })
    expect(replyRecipients(e, true, ['me@example.org'])).toEqual({ to: ['list@x.test'], cc: ['bob@x.test', 'cat@x.test'] })
    // Answering one's own message goes to its recipients again.
    const mine = email({ from: [{ name: null, email: 'me@example.org' }], to: [{ name: null, email: 'bob@x.test' }] })
    expect(replyRecipients(mine, false, ['me@example.org']).to).toEqual(['bob@x.test'])
  })

  it('quotes the original', () => {
    const q = quoted(email({ from: [{ name: 'Ann', email: 'ann@x.test' }] }), { locale: 'en-US', timeZone: 'UTC' })
    expect(q).toContain('Ann wrote:')
    expect(q).toContain('> line one\n>> older')
  })

  it('picks the identity a message was sent to', () => {
    const ids = [{ id: '1', name: '', email: 'me@example.org' }, { id: '2', name: '', email: 'team@example.org' }]
    expect(answerIdentity(email({ to: [{ name: null, email: 'team@example.org' }] }), ids)?.id).toBe('2')
    expect(answerIdentity(null, ids)?.id).toBe('1')
  })

  it('shows the time for today and the date otherwise', () => {
    const now = new Date('2026-03-02T15:00:00Z')
    const o = { locale: 'de-DE', timeZone: 'UTC' }
    expect(listDate('2026-03-02T10:00:00Z', now, o)).toBe('10:00')
    expect(listDate('2026-02-27T10:00:00Z', now, o)).toBe('27.02.2026')
  })
})

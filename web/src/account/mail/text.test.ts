import { describe, expect, it } from 'vitest'
import type { Email, Mailbox } from './jmap.ts'
import { answerIdentity, folderTree, forwardSubject, holds, listDate, mailboxTitle, mailboxTree, quoted, replyRecipients, replySubject, unreadBelow, withSignature, type FolderNode } from './text.ts'

const box = (id: string, name: string, parentId: string | null = null, role: string | null = null, unreadEmails = 0) =>
  ({ id, name, parentId, role, unreadEmails }) as Mailbox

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

  it('groups folders whose names have levels without folders of their own', () => {
    const tree = folderTree([
      box('i', 'Inbox', null, 'inbox', 3),
      box('w', 'Work'),
      box('a', 'Apollo', 'w', null, 2),
      box('s1', 'Shared/hello@example.com/INBOX', null, null, 24),
      box('s2', 'Shared/hello@example.com/Sent'),
      box('s3', 'Shared/invoices@example.com/INBOX', null, null, 1),
      box('j', 'Junk', null, 'junk', 9),
    ])
    const show = (nodes: FolderNode[], depth = 0): string[] =>
      nodes.flatMap((n) => [`${depth}:${n.mailbox ? n.label : `[${n.label}]`}`, ...show(n.children, depth + 1)])
    expect(show(tree)).toEqual([
      '0:Inbox', '0:Work', '1:Apollo', '0:[Shared]', '1:[hello@example.com]', '2:INBOX', '2:Sent', '1:[invoices@example.com]', '2:INBOX', '0:Junk',
    ])
    const shared = tree[2]
    expect(unreadBelow(shared)).toBe(25)
    expect(unreadBelow(tree[3])).toBe(0) // Junk does not count
    expect(holds(shared, 's3')).toBe(true)
    expect(holds(shared, 'a')).toBe(false)
    expect(mailboxTitle(box('x', 'Shared/hello@example.com/INBOX'))).toBe('INBOX · hello@example.com')
    expect(mailboxTitle(box('y', 'Work'))).toBe('Work')
  })

  it('puts the signature below the place to write, above what is quoted', () => {
    expect(withSignature('', 'Anna\nExample Ltd')).toBe('\n\n--\u00a0\nAnna\nExample Ltd')
    expect(withSignature('\n\nOn Monday, Bob wrote:\n> Hi\n', 'Anna')).toBe('\n\n--\u00a0\nAnna\n\nOn Monday, Bob wrote:\n> Hi\n')
    expect(withSignature('\n\nOn Monday, Bob wrote:\n', '  ')).toBe('\n\nOn Monday, Bob wrote:\n')
    expect(withSignature('x', undefined)).toBe('x')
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

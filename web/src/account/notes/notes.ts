import { call, checkSet, uploadFile, type Mailbox } from '../mail/jmap.ts'

// Notes in the browser are kept as mail programs keep them: messages in the folder "Notes" of the mailbox, marked
// as notes (X-Uniform-Type-Identifier: com.apple.mail-note), so the notes of iPhone, iPad and Mac (and any mail
// program, as plain messages) show the same. A note's first line is its title. A change stores the note anew and
// removes the old message.

export const NOTES_FOLDER = 'Notes'
export const NOTE_TYPE = 'com.apple.mail-note'

export type Note = {
  id: string
  uuid: string
  title: string
  preview: string
  updated: string
}

export type NoteText = Note & { text: string; created: string }

export async function notesFolder(accountId: string, create: boolean): Promise<string | null> {
  const r = await call(['Mailbox/get', { accountId, properties: ['name', 'parentId', 'role'] }, 'm'])
  const list = r.m.list as Pick<Mailbox, 'id' | 'name' | 'parentId' | 'role'>[]
  const found = list.find((m) => m.parentId === null && m.name === NOTES_FOLDER)
  if (found) return found.id
  if (!create) return null
  const c = await call(['Mailbox/set', { accountId, create: { notes: { name: NOTES_FOLDER } } }, 's'])
  checkSet(c.s)
  return (c.s.created as Record<string, { id: string }>).notes.id
}

const LIST_PROPS = ['subject', 'preview', 'receivedAt', 'header:X-Universally-Unique-Identifier:asText']

export async function loadNotes(accountId: string): Promise<Note[]> {
  const folder = await notesFolder(accountId, false)
  if (!folder) return []
  const r = await call(
    ['Email/query', { accountId, filter: { inMailbox: folder }, sort: [{ property: 'receivedAt', isAscending: false }], limit: 1000 }, 'q'],
    ['Email/get', { accountId, '#ids': { resultOf: 'q', name: 'Email/query', path: '/ids' }, properties: LIST_PROPS }, 'g'],
  )
  return (r.g.list as Record<string, unknown>[]).map((e) => ({
    id: String(e.id),
    uuid: String(e['header:X-Universally-Unique-Identifier:asText'] ?? '').trim(),
    title: String(e.subject ?? ''),
    preview: String(e.preview ?? ''),
    updated: String(e.receivedAt ?? ''),
  }))
}

// The text of a note: HTML (as Apple's notes are written) as lines of text.
export function htmlToText(html: string): string {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const out: string[] = []
  const walk = (node: Node, line: string[]): void => {
    for (const child of Array.from(node.childNodes)) {
      if (child.nodeType === Node.TEXT_NODE) {
        line.push(child.textContent ?? '')
        continue
      }
      if (child.nodeType !== Node.ELEMENT_NODE) continue
      const tag = (child as Element).tagName.toLowerCase()
      if (tag === 'script' || tag === 'style' || tag === 'head' || tag === 'title') continue
      if (tag === 'br') {
        out.push(line.splice(0).join(''))
        continue
      }
      const block = ['div', 'p', 'li', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'tr', 'blockquote', 'pre'].includes(tag)
      if (block && line.length) out.push(line.splice(0).join(''))
      if (tag === 'li') line.push('- ')
      walk(child, line)
      if (block && line.length) out.push(line.splice(0).join(''))
    }
  }
  const line: string[] = []
  walk(doc.body, line)
  if (line.length) out.push(line.join(''))
  return out.join('\n').replace(/ /g, ' ').replace(/\n{3,}/g, '\n\n').trim()
}

export async function loadNote(accountId: string, id: string): Promise<NoteText | null> {
  const r = await call([
    'Email/get',
    {
      accountId,
      ids: [id],
      properties: [...LIST_PROPS, 'textBody', 'htmlBody', 'bodyValues', 'header:X-Mail-Created-Date:asText'],
      fetchAllBodyValues: true,
      maxBodyValueBytes: 1 << 20,
    },
    'g',
  ])
  const e = (r.g.list as Record<string, unknown>[])[0]
  if (!e) return null
  const values = e.bodyValues as Record<string, { value: string }>
  const html = (e.htmlBody as { partId: string; type: string }[]).find((p) => p.type === 'text/html')
  const plain = (e.textBody as { partId: string; type: string }[]).find((p) => p.type === 'text/plain')
  const text = html ? htmlToText(values[html.partId]?.value ?? '') : plain ? values[plain.partId]?.value ?? '' : ''
  return {
    id,
    uuid: String(e['header:X-Universally-Unique-Identifier:asText'] ?? '').trim(),
    title: String(e.subject ?? ''),
    preview: String(e.preview ?? ''),
    updated: String(e.receivedAt ?? ''),
    created: String(e['header:X-Mail-Created-Date:asText'] ?? '').trim(),
    text: text.replace(/\r\n/g, '\n'),
  }
}

export function titleOf(text: string): string {
  return text.trim().split('\n')[0].trim().slice(0, 200)
}

function escapeHTML(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

function base64(s: string): string {
  const bytes = new TextEncoder().encode(s)
  let bin = ''
  for (const b of bytes) bin += String.fromCharCode(b)
  return btoa(bin).replace(/.{76}/g, '$&\r\n')
}

// A header value: plain when it is ASCII, else as an encoded word.
function headerText(s: string): string {
  const clean = s.replace(/[\r\n]+/g, ' ')
  // eslint-disable-next-line no-control-regex
  return /^[\x20-\x7e]*$/.test(clean) ? clean : `=?UTF-8?B?${base64(clean).replace(/\r\n/g, '')}?=`
}

function rfc2822(d: Date): string {
  return d.toUTCString().replace('GMT', '+0000')
}

export function newUUID(): string {
  return crypto.randomUUID().toUpperCase()
}

// The message of a note.
export function noteMessage(text: string, from: string, uuid: string, created: string, now = new Date()): string {
  const lines = text.replace(/\r\n/g, '\n').split('\n')
  const html = `<html><head></head><body>${lines.map((l) => (l ? `<div>${escapeHTML(l)}</div>` : '<div><br></div>')).join('')}</body></html>`
  return [
    `From: ${from}`,
    `Date: ${rfc2822(now)}`,
    `Subject: ${headerText(titleOf(text))}`,
    `X-Uniform-Type-Identifier: ${NOTE_TYPE}`,
    `X-Universally-Unique-Identifier: ${uuid}`,
    `X-Mail-Created-Date: ${created || rfc2822(now)}`,
    'MIME-Version: 1.0',
    'Content-Type: text/html; charset=utf-8',
    'Content-Transfer-Encoding: base64',
    '',
    base64(html),
    '',
  ].join('\r\n')
}

// Stores a note (a new one, or anew in place of the old message) and returns its message id.
export async function saveNote(
  accountId: string,
  from: string,
  text: string,
  previous: { id: string; uuid: string; created: string } | null,
): Promise<string> {
  const folder = await notesFolder(accountId, true)
  if (!folder) throw new Error('no notes folder')
  const message = noteMessage(text, from, previous?.uuid || newUUID(), previous?.created ?? '')
  const blob = await uploadFile(accountId, new File([message], 'note.eml', { type: 'message/rfc822' }))
  const r = await call(
    ['Email/import', { accountId, emails: { note: { blobId: blob.blobId, mailboxIds: { [folder]: true }, keywords: { $seen: true } } } }, 'i'],
    ...(previous ? [['Email/set', { accountId, destroy: [previous.id] }, 'd'] as [string, Record<string, unknown>, string]] : []),
  )
  checkSet(r.i)
  return (r.i.created as Record<string, { id: string }>).note.id
}

export async function deleteNote(accountId: string, id: string): Promise<void> {
  const r = await call(['Email/set', { accountId, destroy: [id] }, 'd'])
  checkSet(r.d)
}

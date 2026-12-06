import { describe, expect, it } from 'vitest'
import { noteMessage, titleOf } from './notes.ts'

describe('notes', () => {
  it('writes a note as mail programs keep them', () => {
    const msg = noteMessage('Einkauf für Montag\n\nMilch & <Brot>', 'a@example.org', 'U-1', '', new Date('2026-03-01T12:00:00Z'))
    expect(msg).toContain('X-Uniform-Type-Identifier: com.apple.mail-note\r\n')
    expect(msg).toContain('X-Universally-Unique-Identifier: U-1\r\n')
    expect(msg).toMatch(/Subject: =\?UTF-8\?B\?[A-Za-z0-9+/=]+\?=\r\n/)
    const body = msg.split('\r\n\r\n')[1].replace(/\r\n/g, '')
    const html = new TextDecoder().decode(Uint8Array.from(atob(body), (c) => c.charCodeAt(0)))
    expect(html).toContain('<div>Milch &amp; &lt;Brot&gt;</div>')
    expect(html).toContain('<div><br></div>')
  })

  // Reading notes written elsewhere (HTML) needs a browser: checked end to end.
  it('takes the first line as the title', () => {
    expect(titleOf('  First line \nrest')).toBe('First line')
  })
})

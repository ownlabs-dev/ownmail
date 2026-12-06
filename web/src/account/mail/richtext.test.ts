import { describe, expect, it } from 'vitest'
import { blocksToHTML, blocksToText, isFormatted, messageHTML, safeHref, textToBlocks, type Block } from './richtext.ts'

const doc: Block[] = [
  { kind: 'line', children: [{ kind: 'text', text: 'Hello ' }, { kind: 'b', children: [{ kind: 'text', text: 'Bob' }] }, { kind: 'text', text: ',' }] },
  { kind: 'line', children: [] },
  { kind: 'ul', items: [[{ kind: 'line', children: [{ kind: 'text', text: 'one' }] }], [{ kind: 'line', children: [{ kind: 'i', children: [{ kind: 'text', text: 'two' }] }] }]] },
  { kind: 'ol', items: [[{ kind: 'line', children: [{ kind: 'text', text: 'first' }] }], [{ kind: 'line', children: [{ kind: 'text', text: 'second' }] }]] },
  { kind: 'line', children: [{ kind: 'a', href: 'https://x.example/p?a=1&b=2', children: [{ kind: 'text', text: 'the plan' }] }, { kind: 'text', text: ' <here>' }] },
  { kind: 'quote', blocks: [{ kind: 'line', children: [{ kind: 'text', text: 'said before' }] }, { kind: 'quote', blocks: [{ kind: 'line', children: [{ kind: 'text', text: 'and earlier' }] }] }] },
]

describe('formatted messages', () => {
  it('writes clean HTML', () => {
    const html = blocksToHTML(doc)
    expect(html).toContain('<div>Hello <b>Bob</b>,</div><div><br></div>')
    expect(html).toContain('<ul><li>one</li><li><i>two</i></li></ul>')
    expect(html).toContain('<ol><li>first</li><li>second</li></ol>')
    expect(html).toContain('<a href="https://x.example/p?a=1&amp;b=2">the plan</a> &lt;here&gt;')
    expect(html).toContain('<blockquote><div>said before</div><blockquote><div>and earlier</div></blockquote></blockquote>')
    const message = messageHTML(doc)
    expect(message.startsWith('<!DOCTYPE html>')).toBe(true)
    expect(message).toContain('<blockquote type="cite"')
  })

  it('writes the plain text that goes with it', () => {
    expect(blocksToText(doc)).toBe(
      ['Hello Bob,', '', '- one', '- two', '1. first', '2. second', 'the plan <https://x.example/p?a=1&b=2> <here>', '> said before', '>> and earlier'].join('\n'),
    )
    const mail: Block[] = [{ kind: 'line', children: [{ kind: 'a', href: 'mailto:bob@example.org', children: [{ kind: 'text', text: 'bob@example.org' }] }] }]
    expect(blocksToText(mail)).toBe('bob@example.org')
    expect(blocksToText([{ kind: 'line', children: [{ kind: 'text', text: 'a\u00a0 b' }] }])).toBe('a  b')
  })

  it('reads plain text with quotes', () => {
    const blocks = textToBlocks('Thanks!\n\nOn Monday, Bob wrote:\n> Hi\n> >earlier\n> there')
    expect(blocks.map((b) => b.kind)).toEqual(['line', 'line', 'line', 'quote'])
    expect(blocksToText(blocks)).toBe('Thanks!\n\nOn Monday, Bob wrote:\n> Hi\n>> earlier\n> there')
    expect(blocksToHTML(textToBlocks('a <b> & c'))).toBe('<div>a &lt;b&gt; &amp; c</div>')
  })

  it('tells formatted text from plain', () => {
    expect(isFormatted(doc)).toBe(true)
    expect(isFormatted(textToBlocks('plain\n> quoted'))).toBe(false)
  })

  it('keeps only links to the web and to mail addresses', () => {
    expect(safeHref('https://x.example')).toBe('https://x.example')
    expect(safeHref('mailto:a@b.example')).toBe('mailto:a@b.example')
    expect(safeHref('javascript:alert(1)')).toBeNull()
    expect(safeHref('data:text/html,x')).toBeNull()
    expect(safeHref('https://x.example/"onmouseover=x')).toBeNull()
  })
})

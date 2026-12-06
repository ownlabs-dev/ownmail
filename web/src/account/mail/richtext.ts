// Formatted messages: what the editor holds, read into a small tree of the few things a message may have (bold,
// italic, links, lists, quotes, lines), and written out again as clean HTML and as the plain text that goes with
// it. Everything else (styles, scripts, pictures, other elements) is dropped on the way: what is sent, saved or
// pasted is only ever rebuilt from this tree.

export type Inline = { kind: 'text'; text: string } | { kind: 'br' } | { kind: 'b' | 'i'; children: Inline[] } | { kind: 'a'; href: string; children: Inline[] }

export type Block =
  | { kind: 'line'; children: Inline[] }
  | { kind: 'quote'; blocks: Block[] }
  | { kind: 'ul' | 'ol'; items: Block[][] }

// Links that may be kept: to the web and to mail addresses.
export function safeHref(href: string): string | null {
  const h = href.trim()
  return /^(https?:\/\/|mailto:)[^\s"<>]+$/i.test(h) && h.length <= 2000 ? h : null
}

function escapeHTML(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
}

// --- From plain text (an answer's quoted original, a forwarded message, an old draft) ---

// Lines starting with ">" become quotes (one level per ">"), the others lines.
export function textToBlocks(text: string): Block[] {
  const lines = text.replace(/\r\n/g, '\n').split('\n')
  const out: Block[] = []
  let quoted: string[] = []
  const flush = () => {
    if (quoted.length) out.push({ kind: 'quote', blocks: textToBlocks(quoted.join('\n')) })
    quoted = []
  }
  for (const l of lines) {
    if (l.startsWith('>')) {
      quoted.push(l.replace(/^> ?/, ''))
      continue
    }
    flush()
    out.push({ kind: 'line', children: l ? [{ kind: 'text', text: l }] : [] })
  }
  flush()
  return out
}

// --- To HTML (the editor's content, the message's HTML part) ---

function inlineHTML(list: Inline[]): string {
  return list
    .map((n) => {
      switch (n.kind) {
        case 'text':
          return escapeHTML(n.text)
        case 'br':
          return '<br>'
        case 'b':
        case 'i':
          return `<${n.kind}>${inlineHTML(n.children)}</${n.kind}>`
        case 'a':
          return `<a href="${escapeHTML(n.href)}">${inlineHTML(n.children)}</a>`
      }
    })
    .join('')
}

export function blocksToHTML(blocks: Block[]): string {
  return blocks
    .map((b) => {
      switch (b.kind) {
        case 'line':
          return b.children.length ? `<div>${inlineHTML(b.children)}</div>` : '<div><br></div>'
        case 'quote':
          return `<blockquote>${blocksToHTML(b.blocks)}</blockquote>`
        case 'ul':
        case 'ol':
          return `<${b.kind}>${b.items.map((it) => `<li>${blocksToHTML(it).replace(/^<div>([\s\S]*)<\/div>$/, '$1')}</li>`).join('')}</${b.kind}>`
      }
    })
    .join('')
}

// The HTML part of a message: the blocks in a document of their own, with quotes marked as programs show them.
export function messageHTML(blocks: Block[]): string {
  const body = blocksToHTML(blocks).replace(/<blockquote>/g, '<blockquote type="cite" style="margin:0 0 0 .8ex;border-left:2px solid #ccc;padding-left:1ex">')
  return `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body>${body}</body></html>`
}

// --- To plain text (the message's text part) ---

function inlineText(list: Inline[]): string {
  return list
    .map((n) => {
      switch (n.kind) {
        case 'text':
          // Spaces the editor keeps from collapsing are plain spaces in the text.
          return n.text.replace(/\u00a0/g, ' ')
        case 'br':
          return '\n'
        case 'b':
        case 'i':
          return inlineText(n.children)
        case 'a': {
          const label = inlineText(n.children)
          const target = n.href.replace(/^mailto:/i, '')
          return label.trim() === target || label.trim() === n.href ? n.href.replace(/^mailto:/i, '') : `${label} <${target}>`
        }
      }
    })
    .join('')
}

export function blocksToText(blocks: Block[]): string {
  const out: string[] = []
  for (const b of blocks) {
    switch (b.kind) {
      case 'line':
        out.push(inlineText(b.children))
        break
      case 'quote':
        out.push(...blocksToText(b.blocks).split('\n').map((l) => (l.startsWith('>') ? `>${l}` : `> ${l}`)))
        break
      case 'ul':
      case 'ol':
        b.items.forEach((item, i) => {
          const mark = b.kind === 'ul' ? '- ' : `${i + 1}. `
          const lines = blocksToText(item).split('\n')
          out.push(mark + lines[0], ...lines.slice(1).map((l) => ' '.repeat(mark.length) + l))
        })
        break
    }
  }
  return out.join('\n')
}

// Whether the blocks have formatting a plain text can't carry (quotes and line breaks it can).
export function isFormatted(blocks: Block[]): boolean {
  const inline = (list: Inline[]): boolean => list.some((n) => n.kind === 'b' || n.kind === 'i' || n.kind === 'a' || ('children' in n && inline(n.children)))
  return blocks.some((b) => {
    switch (b.kind) {
      case 'line':
        return inline(b.children)
      case 'quote':
        return isFormatted(b.blocks)
      default:
        return true
    }
  })
}

// --- From the browser's DOM (the editor, pasted content, a saved draft's HTML) ---

const BLOCK_TAGS = new Set(['DIV', 'P', 'H1', 'H2', 'H3', 'H4', 'H5', 'H6', 'PRE', 'SECTION', 'ARTICLE', 'HEADER', 'FOOTER', 'TABLE', 'TR', 'TBODY', 'THEAD'])
const SKIP_TAGS = new Set(['SCRIPT', 'STYLE', 'HEAD', 'TITLE', 'TEMPLATE', 'IFRAME', 'OBJECT', 'EMBED', 'SVG', 'MATH', 'NOSCRIPT', 'IMG', 'VIDEO', 'AUDIO', 'CANVAS', 'INPUT', 'BUTTON', 'SELECT', 'TEXTAREA'])

// Reads a DOM tree (in an inert document or the editor) into blocks. Only what Block and Inline describe is kept.
export function domToBlocks(root: Node): Block[] {
  const blocks: Block[] = []
  let line: Inline[] | null = null
  const endLine = () => {
    if (line !== null) blocks.push({ kind: 'line', children: trimLine(line) })
    line = null
  }
  const add = (n: Inline) => {
    if (line === null) line = []
    line.push(n)
  }
  const inlines = (node: Node): Inline[] => {
    const out: Inline[] = []
    node.childNodes.forEach((c) => {
      if (c.nodeType === 3) out.push({ kind: 'text', text: (c.textContent ?? '').replace(/[\r\n\t ]+/g, ' ') })
      else if (c.nodeType === 1) out.push(...inlineOf(c as Element))
    })
    return out
  }
  const inlineOf = (el: Element): Inline[] => {
    const tag = el.tagName.toUpperCase()
    if (SKIP_TAGS.has(tag)) return []
    if (tag === 'BR') return [{ kind: 'br' }]
    if (tag === 'B' || tag === 'STRONG') return [{ kind: 'b', children: inlines(el) }]
    if (tag === 'I' || tag === 'EM') return [{ kind: 'i', children: inlines(el) }]
    if (tag === 'A') {
      const href = safeHref(el.getAttribute('href') ?? '')
      return href ? [{ kind: 'a', href, children: inlines(el) }] : inlines(el)
    }
    // Bold or italic set as a style (pasted from other programs).
    const style = (el.getAttribute('style') ?? '').toLowerCase()
    let kids = inlines(el)
    if (/font-weight:\s*(bold|[6-9]00)/.test(style)) kids = [{ kind: 'b', children: kids }]
    if (/font-style:\s*italic/.test(style)) kids = [{ kind: 'i', children: kids }]
    return kids
  }
  const walk = (node: Node) => {
    node.childNodes.forEach((c) => {
      if (c.nodeType === 3) {
        const text = (c.textContent ?? '').replace(/[\r\n\t ]+/g, ' ')
        if (text.trim() || line !== null) add({ kind: 'text', text })
        return
      }
      if (c.nodeType !== 1) return
      const el = c as Element
      const tag = el.tagName.toUpperCase()
      if (SKIP_TAGS.has(tag)) return
      if (tag === 'BR') {
        if (line === null) line = []
        endLine()
        return
      }
      if (tag === 'BLOCKQUOTE') {
        endLine()
        blocks.push({ kind: 'quote', blocks: domToBlocks(el) })
        return
      }
      if (tag === 'UL' || tag === 'OL') {
        endLine()
        const items: Block[][] = []
        el.childNodes.forEach((li) => {
          if (li.nodeType === 1 && (li as Element).tagName.toUpperCase() === 'LI') items.push(domToBlocks(li))
        })
        if (items.length) blocks.push({ kind: tag === 'UL' ? 'ul' : 'ol', items })
        return
      }
      if (BLOCK_TAGS.has(tag) || tag === 'LI') {
        endLine()
        const inner = domToBlocks(el)
        blocks.push(...(inner.length ? inner : [{ kind: 'line', children: [] } as Block]))
        return
      }
      for (const n of inlineOf(el)) add(n)
    })
  }
  walk(root)
  endLine()
  return blocks
}

// A line's text without spaces only the HTML had at its ends.
function trimLine(list: Inline[]): Inline[] {
  const out = list.slice()
  const first = out[0]
  if (first?.kind === 'text') out[0] = { kind: 'text', text: first.text.replace(/^ +/, '') }
  const last = out[out.length - 1]
  if (last?.kind === 'text') out[out.length - 1] = { kind: 'text', text: last.text.replace(/ +$/, '') }
  return out.filter((n) => !(n.kind === 'text' && n.text === ''))
}

// Reads HTML (pasted, or a saved draft's) without loading anything it names: parsed into an inert document.
export function htmlToBlocks(html: string): Block[] {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  return domToBlocks(doc.body)
}

import { Button } from '@ui-sdk/react/button'
import { Input } from '@ui-sdk/react/input'
import { useEffect, useRef, useState, type ClipboardEvent, type KeyboardEvent, type ReactNode } from 'react'
import { t } from '../../shared/i18n/index.ts'
import { blocksToHTML, domToBlocks, htmlToBlocks, safeHref, type Block } from './richtext.ts'

// The text of a message, with simple formatting: bold, italic, lists, quotes and links. The browser does the editing
// (a field one can write in); what it holds is read back into the few things a message may have after every change
// (richtext.ts), and pasted content goes through the same before it is put in, so nothing else gets into a message.

type Command = 'bold' | 'italic' | 'insertUnorderedList' | 'insertOrderedList'

// The browser's editing commands are deprecated as a standard but are what every browser still implements for an
// editable field; there is no replacement short of a whole editor library.
function exec(command: string, value?: string) {
  document.execCommand(command, false, value)
}

function Tool({ label, pressed, onClick, children }: { label: string; pressed?: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" className="mail-icon-button" aria-label={label} data-tip={label} aria-pressed={pressed}
      // Keeps the selection in the text while the button is clicked.
      onMouseDown={(e) => e.preventDefault()} onClick={onClick}>
      {children}
    </button>
  )
}

const icon = { width: 18, height: 18, viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', strokeWidth: 1.8, strokeLinecap: 'round', strokeLinejoin: 'round', 'aria-hidden': true } as const

export function RichEditor({ initial, labelledBy, onChange, autoFocusStart }: {
  initial: Block[]
  labelledBy: string
  onChange: (blocks: Block[]) => void
  autoFocusStart: boolean
}) {
  const area = useRef<HTMLDivElement>(null)
  const saved = useRef<Range | null>(null)
  const [active, setActive] = useState<Record<string, boolean>>({})
  const [linking, setLinking] = useState<string | null>(null)
  const [linkError, setLinkError] = useState(false)

  // The starting text is put in once; after that the field holds it.
  useEffect(() => {
    const el = area.current
    if (!el) return
    el.innerHTML = blocksToHTML(initial.length ? initial : [{ kind: 'line', children: [] }])
    exec('defaultParagraphSeparator', 'div')
    if (autoFocusStart) {
      el.focus()
      const r = document.createRange()
      r.setStart(el, 0)
      r.collapse(true)
      const sel = window.getSelection()
      sel?.removeAllRanges()
      sel?.addRange(r)
      el.scrollTop = 0
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // Which formatting the cursor is in, for the buttons.
  useEffect(() => {
    const update = () => {
      const el = area.current
      const sel = window.getSelection()
      if (!el || !sel || !sel.anchorNode || !el.contains(sel.anchorNode)) return
      const state: Record<string, boolean> = {}
      for (const c of ['bold', 'italic', 'insertUnorderedList', 'insertOrderedList']) state[c] = document.queryCommandState(c)
      let n: Node | null = sel.anchorNode
      while (n && n !== el) {
        if (n.nodeType === 1 && (n as Element).tagName === 'BLOCKQUOTE') state.quote = true
        if (n.nodeType === 1 && (n as Element).tagName === 'A') state.link = true
        n = n.parentNode
      }
      setActive(state)
    }
    document.addEventListener('selectionchange', update)
    return () => document.removeEventListener('selectionchange', update)
  }, [])

  const changed = () => {
    if (area.current) onChange(domToBlocks(area.current))
  }
  const run = (command: Command) => {
    area.current?.focus()
    exec(command)
    changed()
  }
  const quote = () => {
    area.current?.focus()
    if (active.quote) exec('outdent')
    else exec('formatBlock', 'blockquote')
    changed()
  }
  const clear = () => {
    area.current?.focus()
    exec('removeFormat')
    exec('unlink')
    changed()
  }
  const startLink = () => {
    const sel = window.getSelection()
    saved.current = sel && sel.rangeCount ? sel.getRangeAt(0).cloneRange() : null
    setLinkError(false)
    setLinking('https://')
  }
  const addLink = () => {
    const href = safeHref(linking ?? '')
    if (!href) {
      setLinkError(true)
      return
    }
    const el = area.current
    el?.focus()
    const sel = window.getSelection()
    if (saved.current && sel) {
      sel.removeAllRanges()
      sel.addRange(saved.current)
    }
    // Selected text becomes the link; without a selection the address is put in as one.
    if (sel && !sel.isCollapsed) exec('createLink', href)
    else exec('insertHTML', blocksToHTML([{ kind: 'line', children: [{ kind: 'a', href, children: [{ kind: 'text', text: href.replace(/^mailto:/i, '') }] }] }]).replace(/^<div>|<\/div>$/g, ''))
    setLinking(null)
    changed()
  }
  const onPaste = (e: ClipboardEvent) => {
    e.preventDefault()
    const html = e.clipboardData.getData('text/html')
    if (html) exec('insertHTML', blocksToHTML(htmlToBlocks(html)))
    else exec('insertText', e.clipboardData.getData('text/plain'))
    changed()
  }
  const onKeyDown = (e: KeyboardEvent) => {
    const mod = e.metaKey || e.ctrlKey
    if (mod && e.key.toLowerCase() === 'k') {
      e.preventDefault()
      startLink()
    }
  }

  return (
    <div className="mail-editor">
      <div className="mail-editor-tools" role="toolbar" aria-label={t({ defaultMessage: 'Formatting' })}>
        <Tool label={t({ defaultMessage: 'Bold' })} pressed={!!active.bold} onClick={() => run('bold')}>
          <svg {...icon}><path d="M7 5h6a3.5 3.5 0 0 1 0 7H7zM7 12h7a3.5 3.5 0 0 1 0 7H7z" /></svg>
        </Tool>
        <Tool label={t({ defaultMessage: 'Italic' })} pressed={!!active.italic} onClick={() => run('italic')}>
          <svg {...icon}><path d="M14 5h-4M14 19h-4M14 5l-4 14" /><path d="M10 5h6M8 19h6" /></svg>
        </Tool>
        <span className="mail-editor-gap" aria-hidden="true" />
        <Tool label={t({ defaultMessage: 'Bulleted list' })} pressed={!!active.insertUnorderedList} onClick={() => run('insertUnorderedList')}>
          <svg {...icon}><path d="M9 6h11M9 12h11M9 18h11" /><circle cx="4.5" cy="6" r=".9" /><circle cx="4.5" cy="12" r=".9" /><circle cx="4.5" cy="18" r=".9" /></svg>
        </Tool>
        <Tool label={t({ defaultMessage: 'Numbered list' })} pressed={!!active.insertOrderedList} onClick={() => run('insertOrderedList')}>
          <svg {...icon}><path d="M10 6h10M10 12h10M10 18h10" /><path d="M4 5h1.5v4M4 9h3M4 14.5a1.5 1.5 0 0 1 3 0c0 1.2-3 2-3 3.5h3" /></svg>
        </Tool>
        <Tool label={t({ defaultMessage: 'Quote' })} pressed={!!active.quote} onClick={quote}>
          <svg {...icon}><path d="M5 6v12M9 8h10M9 12h10M9 16h6" /></svg>
        </Tool>
        <Tool label={t({ defaultMessage: 'Link' })} pressed={!!active.link} onClick={startLink}>
          <svg {...icon}><path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1" /><path d="M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1" /></svg>
        </Tool>
        <span className="mail-editor-gap" aria-hidden="true" />
        <Tool label={t({ defaultMessage: 'Remove formatting' })} onClick={clear}>
          <svg {...icon}><path d="M6 5h12M12 5l-3 14M4 20 20 4" /></svg>
        </Tool>
      </div>
      {linking !== null ? (
        <div className="mail-editor-link">
          <Input value={linking} onValueChange={(v) => { setLinking(v); setLinkError(false) }} aria-label={t({ defaultMessage: 'Link address' })}
            aria-invalid={linkError || undefined} autoFocus
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault()
                addLink()
              }
              if (e.key === 'Escape') {
                e.preventDefault()
                setLinking(null)
                area.current?.focus()
              }
            }} />
          <Button onClick={addLink}>{t({ defaultMessage: 'Add link' })}</Button>
          <Button onClick={() => { setLinking(null); area.current?.focus() }}>{t({ defaultMessage: 'Cancel' })}</Button>
          {linkError ? <p className="mail-editor-link-error" role="alert">{t({ defaultMessage: 'Enter a web address (https://…) or a mail address (mailto:…).' })}</p> : null}
        </div>
      ) : null}
      <div ref={area} className="mail-text mail-editor-area" contentEditable suppressContentEditableWarning role="textbox" aria-multiline="true"
        aria-labelledby={labelledBy} spellCheck onInput={changed} onPaste={onPaste} onKeyDown={onKeyDown}
        onDrop={(e) => e.preventDefault()} />
    </div>
  )
}

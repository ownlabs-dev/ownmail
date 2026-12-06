import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Input } from '@ui-sdk/react/input'
import { Textarea } from '@ui-sdk/react/textarea'
import { toast } from '@ui-sdk/react/toast'
import { useEffect, useRef, useState, type FormEvent, type MouseEvent } from 'react'
import { formatDateTime } from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, useQueryClient } from '../../shared/query/index.ts'
import { EmptyState, ErrorState, LoadingState } from '../../shared/ui/index.ts'
import { accountErrorMessage, type Me } from '../api.ts'
import { listDate } from '../mail/text.ts'
import { CloseIcon, PencilIcon, SearchIcon, TrashIcon } from '../mail/icons.tsx'
import { useMailSession } from '../mail/queries.ts'
import { navigate, notesHref, type AccountRoute } from '../router.ts'
import { deleteNote, loadNote, loadNotes, saveNote, titleOf, type Note } from './notes.ts'
import '../mail/mail.css'
import './notes.css'

type NotesRoute = Extract<AccountRoute, { view: 'notes' }>

const notesKey = (account: string) => ['account', 'notes', account] as const
const noteKey = (account: string, id: string) => ['account', 'notes', account, id] as const

function go(href: string) {
  return (event: MouseEvent) => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(href)
  }
}

export function NotesApp({ route, me }: { route: NotesRoute; me: Me }) {
  const session = useMailSession()
  if (session.isPending) return <LoadingState />
  if (session.isError) return <ErrorState message={accountErrorMessage(session.error)} onRetry={() => session.refetch()} />
  const account = session.data.primaryAccounts['urn:ietf:params:jmap:mail']
  return <Notes account={account} route={route} me={me} />
}

function Notes({ account, route, me }: { account: string; route: NotesRoute; me: Me }) {
  const notes = useQuery({ queryKey: notesKey(account), queryFn: () => loadNotes(account) })
  const [text, setText] = useState(route.search)
  if (notes.isPending) return <LoadingState />
  if (notes.isError) return <ErrorState message={accountErrorMessage(notes.error)} onRetry={() => notes.refetch()} />
  const q = text.trim().toLocaleLowerCase()
  const shown = notes.data.filter((n) => !q || `${n.title}\n${n.preview}`.toLocaleLowerCase().includes(q))
  const newHref = notesHref('new', text)
  return (
    <div className={`mail notes${route.note ? ' mail-reading' : ''}`}>
      <section className="mail-list" aria-label={t({ defaultMessage: 'Notes' })}>
        <header className="mail-list-head">
          <div className="contacts-head">
            <h1 className="mail-title">{t({ defaultMessage: 'Notes' })}</h1>
            <Button data-variant="solid" render={<a href={newHref} onClick={go(newHref)} />}>
              <PencilIcon />
              {t({ defaultMessage: 'New note' })}
            </Button>
          </div>
          <form role="search" className="mail-search" onSubmit={(e) => e.preventDefault()}>
            <SearchIcon />
            <Input type="search" value={text} onValueChange={setText} aria-label={t({ defaultMessage: 'Search notes' })}
              placeholder={t({ defaultMessage: 'Search' })} />
          </form>
        </header>
        {shown.length === 0 ? (
          <EmptyState title={q ? t({ defaultMessage: 'Nothing found' }) : t({ defaultMessage: 'No notes yet' })}
            description={q ? undefined : t({ defaultMessage: 'Notes are kept in the folder “Notes” of your mailbox, so they also show in the notes of your iPhone, iPad or Mac.' })} />
        ) : (
          <ul className="mail-messages">
            {shown.map((n) => (
              <NoteRow key={n.id} note={n} current={n.id === route.note} search={text} />
            ))}
          </ul>
        )}
      </section>
      <section className="mail-reader" aria-label={t({ defaultMessage: 'Note' })}>
        {route.note === 'new' ? (
          <NoteEditor key="new" account={account} me={me} id={null} search={text} />
        ) : route.note ? (
          <NoteEditor key={route.note} account={account} me={me} id={route.note} search={text} />
        ) : (
          <EmptyState title={t({ defaultMessage: 'No note open' })} description={t({ defaultMessage: 'Choose a note from the list or write a new one.' })} />
        )}
      </section>
    </div>
  )
}

function NoteRow({ note, current, search }: { note: Note; current: boolean; search: string }) {
  const href = notesHref(note.id, search)
  const rest = note.preview.startsWith(note.title) ? note.preview.slice(note.title.length).trim() : note.preview
  return (
    <li>
      <a href={href} onClick={go(href)} className="mail-row note-row" aria-current={current ? 'true' : undefined}>
        <span className="mail-row-dot" aria-hidden="true" />
        <span className="mail-row-who">{note.title || t({ defaultMessage: '(no title)' })}</span>
        <span className="mail-row-date">{listDate(note.updated)}</span>
        <span className="mail-row-preview">{rest}</span>
      </a>
    </li>
  )
}

function NoteEditor({ account, me, id, search }: { account: string; me: Me; id: string | null; search: string }) {
  const client = useQueryClient()
  const note = useQuery({ queryKey: noteKey(account, id ?? ''), queryFn: () => loadNote(account, id!), enabled: !!id })
  const [text, setText] = useState<string | null>(id ? null : '')
  const [error, setError] = useState<string | null>(null)
  const changed = useRef(false)
  const area = useRef<HTMLTextAreaElement>(null)
  const loaded = note.data?.text
  // The note's text once it is loaded (a draft typed meanwhile is kept).
  const value = text ?? loaded ?? ''
  const refresh = () => client.invalidateQueries({ queryKey: ['account', 'notes', account] })
  const save = useMutation({
    mutationFn: () =>
      saveNote(account, me.address, value, note.data ? { id: note.data.id, uuid: note.data.uuid, created: note.data.created } : null),
    onSettled: refresh,
  })
  const remove = useMutation({ mutationFn: () => deleteNote(account, id!), onSettled: refresh })
  useEffect(() => {
    if (!id) area.current?.focus()
  }, [id])
  useEffect(() => {
    const warn = (event: BeforeUnloadEvent) => {
      if (changed.current) event.preventDefault()
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [])

  if (id && note.isPending) return <LoadingState />
  if (id && note.isError) return <ErrorState message={accountErrorMessage(note.error)} onRetry={() => note.refetch()} />
  if (id && !note.data) return <EmptyState title={t({ defaultMessage: "This note isn't there any more" })} />

  const back = notesHref(undefined, search)
  const onSave = async (event?: FormEvent) => {
    event?.preventDefault()
    if (!value.trim()) {
      setError(t({ defaultMessage: 'Write something first.' }))
      return
    }
    try {
      const newID = await save.mutateAsync()
      changed.current = false
      toast.success(t({ defaultMessage: 'Saved.' }))
      navigate(notesHref(newID, search), true)
    } catch (err) {
      setError(accountErrorMessage(err))
    }
  }
  const onDelete = async () => {
    const yes = await confirm({
      title: t({ defaultMessage: 'Delete this note?' }),
      description: t({ defaultMessage: 'The note is deleted on all your devices.' }),
      confirmLabel: t({ defaultMessage: 'Delete note' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    try {
      await remove.mutateAsync()
      changed.current = false
      navigate(back)
    } catch (err) {
      toast.error(accountErrorMessage(err))
    }
  }
  const onClose = async () => {
    if (changed.current) {
      const yes = await confirm({
        title: t({ defaultMessage: 'Throw away the changes?' }),
        confirmLabel: t({ defaultMessage: 'Throw away' }),
        cancelLabel: t({ defaultMessage: 'Keep writing' }),
      })
      if (!yes) return
    }
    navigate(back)
  }
  return (
    <form className="note-editor" onSubmit={(e) => void onSave(e)}>
      <header className="mail-compose-head">
        <h2>{titleOf(value) || (id ? t({ defaultMessage: 'Note' }) : t({ defaultMessage: 'New note' }))}</h2>
        <div className="mail-toolbar-group">
          {id ? (
            <button type="button" className="mail-icon-button" data-tone="danger" aria-label={t({ defaultMessage: 'Delete note' })}
              data-tip={t({ defaultMessage: 'Delete note' })} onClick={() => void onDelete()}>
              <TrashIcon />
            </button>
          ) : null}
          <button type="button" className="mail-icon-button" aria-label={t({ defaultMessage: 'Close' })} data-tip={t({ defaultMessage: 'Close' })}
            onClick={() => void onClose()}>
            <CloseIcon />
          </button>
        </div>
      </header>
      {note.data?.updated ? (
        <p className="muted note-updated">{t({ defaultMessage: 'Changed {date}' }, { date: formatDateTime(note.data.updated) })}</p>
      ) : null}
      <Textarea ref={area} className="note-text" value={value} aria-label={t({ defaultMessage: 'Note' })}
        placeholder={t({ defaultMessage: 'The first line is the title.' })}
        onValueChange={(v) => {
          setText(v)
          changed.current = true
          setError(null)
        }}
        onKeyDown={(e) => {
          if ((e.metaKey || e.ctrlKey) && e.key === 's') {
            e.preventDefault()
            void onSave()
          }
        }} />
      {error ? <p className="notice" data-tone="danger" role="alert">{error}</p> : null}
      <div className="mail-compose-actions note-actions">
        <Button type="submit" data-variant="solid" disabled={save.isPending}>
          {save.isPending ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save' })}
        </Button>
      </div>
    </form>
  )
}

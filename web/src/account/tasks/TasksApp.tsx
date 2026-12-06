import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Checkbox, CheckboxIndicator } from '@ui-sdk/react/checkbox'
import { Field, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@ui-sdk/react/select'
import { Textarea } from '@ui-sdk/react/textarea'
import { toast } from '@ui-sdk/react/toast'
import { useMemo, useState, type FormEvent, type MouseEvent } from 'react'
import { formatDate, formatDayMonth } from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, useQuery, useQueryClient } from '../../shared/query/index.ts'
import { EmptyState, ErrorState, LoadingState } from '../../shared/ui/index.ts'
import { accountErrorMessage, request } from '../api.ts'
import { deleteEntry, loadEntry, storeEntry, type Calendar } from '../calendar/api.ts'
import { dayKey, parseDay } from '../calendar/dates.ts'
import { newUID } from '../calendar/ical.ts'
import { CloseIcon, TrashIcon } from '../mail/icons.tsx'
import { navigate, tasksHref, type AccountRoute } from '../router.ts'
import { changeTask, newTask, setDone, type TaskFields } from './ical.ts'
import '../mail/mail.css'
import './tasks.css'

type TasksRoute = Extract<AccountRoute, { view: 'tasks' }>

type Task = {
  list: string
  href: string
  etag: string
  uid: string
  summary: string
  description: string
  due: string
  done: boolean
  completed: string
  priority: number
  repeats: boolean
}

type TaskList = { lists: Calendar[]; tasks: Task[]; incomplete: boolean }

const tasksKey = ['account', 'tasks'] as const

async function loadTasks(): Promise<TaskList> {
  const out = await request<TaskList>('/tasks')
  return { ...out, lists: out.lists ?? [], tasks: out.tasks ?? [] }
}

function go(href: string) {
  return (event: MouseEvent) => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(href)
  }
}

// The open tasks of a list, as the folders show their unread messages: nothing when there are none.
function OpenCount({ n }: { n: number }) {
  return n > 0 ? <span className="mail-count">{n}</span> : null
}

function listName(c: Calendar): string {
  if (c.own && c.id === 'own-calendar' && (c.name === 'Calendar' || c.name === 'calendar')) return t({ defaultMessage: 'Your tasks' })
  // The default calendar of another mailbox, as the server names it: "Calendar (<owner>)".
  const other = /^[Cc]alendar \((.+)\)$/.exec(c.name)
  if (!c.own && other) return t({ defaultMessage: 'Tasks of {owner}' }, { owner: other[1] })
  return c.name
}

// The day a task is due, for sorting and showing.
function dueDay(task: Task): string {
  return task.due.length > 10 ? dayKey(new Date(task.due)) : task.due
}

function dueText(task: Task, today: string): string {
  const d = dueDay(task)
  if (!d) return ''
  if (d === today) return t({ defaultMessage: 'Today' })
  return d.slice(0, 4) === today.slice(0, 4) ? formatDayMonth(parseDay(d)) : formatDate(parseDay(d))
}

function priorityText(p: number): string {
  if (p >= 1 && p <= 4) return t({ defaultMessage: 'High' })
  if (p === 5) return t({ defaultMessage: 'Medium' })
  if (p >= 6) return t({ defaultMessage: 'Low' })
  return t({ defaultMessage: 'None', description: 'No priority' })
}

function byDue(a: Task, b: Task): number {
  const da = dueDay(a) || '9999'
  const db = dueDay(b) || '9999'
  return da.localeCompare(db) || (a.priority || 10) - (b.priority || 10) || a.summary.localeCompare(b.summary)
}

export function TasksApp({ route }: { route: TasksRoute }) {
  const client = useQueryClient()
  const data = useQuery({ queryKey: tasksKey, queryFn: loadTasks })
  const [today] = useState(() => dayKey(new Date()))
  const [showDone, setShowDone] = useState(false)
  const [title, setTitle] = useState('')
  const refresh = () => client.invalidateQueries({ queryKey: tasksKey })
  const add = useMutation({
    mutationFn: async ({ list, summary }: { list: Calendar; summary: string }) => {
      const uid = newUID()
      await storeEntry(`${list.href}${encodeURIComponent(uid)}.ics`, newTask({ summary, description: '', due: '', priority: 0 }, uid), null)
    },
    onSettled: refresh,
  })
  const toggle = useMutation({
    mutationFn: async ({ task, done }: { task: Task; done: boolean }) => {
      const entry = await loadEntry(task.href)
      await storeEntry(task.href, setDone(entry.ics, done), entry.etag)
    },
    onSettled: refresh,
  })
  const lists = data.data?.lists ?? []
  const writable = lists.filter((l) => l.writable)
  const current = lists.find((l) => l.id === route.list)
  const target = current?.writable ? current : writable[0]
  const tasks = useMemo(() => (data.data?.tasks ?? []).filter((x) => !route.list || x.list === route.list), [data.data, route.list])
  const open = tasks.filter((x) => !x.done).sort(byDue)
  const done = tasks.filter((x) => x.done).sort((a, b) => b.completed.localeCompare(a.completed))
  const selected = route.task ? (data.data?.tasks ?? []).find((x) => x.href === route.task) : undefined

  if (data.isPending) return <LoadingState />
  if (data.isError) return <ErrorState message={accountErrorMessage(data.error)} onRetry={() => data.refetch()} />

  const onAdd = async (event: FormEvent) => {
    event.preventDefault()
    const summary = title.trim()
    if (!summary || !target) return
    try {
      await add.mutateAsync({ list: target, summary })
      setTitle('')
    } catch (err) {
      toast.error(accountErrorMessage(err))
    }
  }
  const onToggle = async (task: Task, next: boolean) => {
    try {
      await toggle.mutateAsync({ task, done: next })
    } catch (err) {
      toast.error(accountErrorMessage(err))
    }
  }
  const row = (task: Task) => {
    const href = tasksHref(route.list, task.href)
    const due = dueDay(task)
    const list = lists.find((l) => l.id === task.list)
    return (
      <li key={task.href} className="task-row" data-done={task.done || undefined} aria-current={task.href === route.task ? 'true' : undefined}>
        <Checkbox checked={task.done} disabled={!list?.writable} aria-label={task.done ? t({ defaultMessage: 'Mark as not done' }) : t({ defaultMessage: 'Mark as done' })}
          onCheckedChange={(on) => void onToggle(task, on === true)}>
          <CheckboxIndicator />
        </Checkbox>
        <a href={href} onClick={go(href)} className="task-row-main">
          <span className="task-title">{task.summary || t({ defaultMessage: '(no title)' })}</span>
          <span className="task-meta">
            {due ? (
              <span className="task-due" data-late={(!task.done && due < today) || undefined} data-today={due === today || undefined}>
                {dueText(task, today)}
              </span>
            ) : null}
            {task.priority && task.priority <= 4 ? <span className="task-priority">{t({ defaultMessage: 'High' })}</span> : null}
            {!route.list && list ? <span className="muted">{listName(list)}</span> : null}
          </span>
        </a>
      </li>
    )
  }

  return (
    <div className={`tasks${selected ? ' tasks-panel-open' : ''}`}>
      <nav className="tasks-lists" aria-label={t({ defaultMessage: 'Lists' })}>
        <h2 className="mail-account-name">{t({ defaultMessage: 'Lists' })}</h2>
        <ul className="mail-folder-list">
          <li>
            <a href={tasksHref()} onClick={go(tasksHref())} className="mail-folder" aria-current={!route.list ? 'page' : undefined}>
              <span className="mail-folder-name">{t({ defaultMessage: 'All tasks' })}</span>
              <OpenCount n={(data.data?.tasks ?? []).filter((x) => !x.done).length} />
            </a>
          </li>
          {lists.map((l) => (
            <li key={l.id}>
              <a href={tasksHref(l.id)} onClick={go(tasksHref(l.id))} className="mail-folder" aria-current={route.list === l.id ? 'page' : undefined}>
                <span className="mail-folder-name">{listName(l)}</span>
                <OpenCount n={(data.data?.tasks ?? []).filter((x) => x.list === l.id && !x.done).length} />
              </a>
              {l.owner ? <span className="muted calendar-owner">{l.owner}</span> : null}
            </li>
          ))}
        </ul>
      </nav>
      <section className="tasks-main" aria-label={t({ defaultMessage: 'Tasks' })}>
        <header className="mail-list-head">
          <h1 className="mail-title">{current ? listName(current) : t({ defaultMessage: 'All tasks' })}</h1>
          {target ? (
            <form className="task-add" onSubmit={onAdd}>
              <Input value={title} onValueChange={setTitle} placeholder={t({ defaultMessage: 'Add a task' })}
                aria-label={t({ defaultMessage: 'Add a task to {list}' }, { list: listName(target) })} maxLength={500} />
              <Button type="submit" data-variant="solid" disabled={!title.trim() || add.isPending}>{t({ defaultMessage: 'Add' })}</Button>
            </form>
          ) : null}
        </header>
        {open.length === 0 ? (
          <EmptyState title={t({ defaultMessage: 'Nothing to do' })} description={t({ defaultMessage: 'Tasks you add show here.' })} />
        ) : (
          <ul className="task-list">{open.map(row)}</ul>
        )}
        {done.length > 0 ? (
          <div className="task-done">
            <Button onClick={() => setShowDone(!showDone)} aria-expanded={showDone}>
              {showDone
                ? t({ defaultMessage: 'Hide done tasks' })
                : t({ defaultMessage: 'Show {count, plural, one {# done task} other {# done tasks}}' }, { count: done.length })}
            </Button>
            {showDone ? <ul className="task-list">{done.map(row)}</ul> : null}
          </div>
        ) : null}
      </section>
      {selected ? (
        <section className="tasks-panel" aria-label={t({ defaultMessage: 'Task' })}>
          <TaskForm key={selected.href + selected.etag} task={selected} list={lists.find((l) => l.id === selected.list)} back={tasksHref(route.list)} />
        </section>
      ) : null}
    </div>
  )
}

function TaskForm({ task, list, back }: { task: Task; list?: Calendar; back: string }) {
  const client = useQueryClient()
  const [fields, setFields] = useState<TaskFields>({
    summary: task.summary,
    description: task.description,
    due: task.due.length > 10 ? dayKey(new Date(task.due)) : task.due,
    priority: task.priority,
  })
  const [dueChanged, setDueChanged] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const writable = !!list?.writable
  const save = useMutation({
    mutationFn: async () => {
      const entry = await loadEntry(task.href)
      await storeEntry(task.href, changeTask(entry.ics, fields, dueChanged), entry.etag)
    },
    onSettled: () => client.invalidateQueries({ queryKey: tasksKey }),
  })
  const remove = useMutation({
    mutationFn: async () => {
      const entry = await loadEntry(task.href)
      await deleteEntry(task.href, entry.etag)
    },
    onSettled: () => client.invalidateQueries({ queryKey: tasksKey }),
  })
  const set = (patch: Partial<TaskFields>) => {
    setFields({ ...fields, ...patch })
    setError(null)
  }
  const onSubmit = async (event: FormEvent) => {
    event.preventDefault()
    try {
      await save.mutateAsync()
      toast.success(t({ defaultMessage: 'Saved.' }))
      navigate(back)
    } catch (err) {
      setError(accountErrorMessage(err))
    }
  }
  const onDelete = async () => {
    const yes = await confirm({
      title: t({ defaultMessage: 'Delete this task?' }),
      description: t({ defaultMessage: 'The task is deleted on all your devices.' }),
      confirmLabel: t({ defaultMessage: 'Delete task' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    try {
      await remove.mutateAsync()
      toast.success(t({ defaultMessage: 'Deleted.' }))
      navigate(back)
    } catch (err) {
      toast.error(accountErrorMessage(err))
    }
  }
  return (
    <form className="calendar-form" onSubmit={onSubmit} noValidate>
      <header className="mail-compose-head">
        <h2>{t({ defaultMessage: 'Task' })}</h2>
        <div className="mail-toolbar-group">
          {writable ? (
            <button type="button" className="mail-icon-button" data-tone="danger" aria-label={t({ defaultMessage: 'Delete task' })}
              data-tip={t({ defaultMessage: 'Delete task' })} onClick={() => void onDelete()}>
              <TrashIcon />
            </button>
          ) : null}
          <a href={back} onClick={go(back)} className="mail-icon-button" aria-label={t({ defaultMessage: 'Close' })} data-tip={t({ defaultMessage: 'Close' })}>
            <CloseIcon />
          </a>
        </div>
      </header>
      <fieldset className="form task-fields" disabled={!writable}>
        <Field name="summary">
          <FieldLabel>{t({ defaultMessage: 'Title' })}</FieldLabel>
          <Input value={fields.summary} onValueChange={(summary) => set({ summary })} maxLength={500} />
        </Field>
        <div className="calendar-form-times">
          <Field name="due">
            <FieldLabel>{t({ defaultMessage: 'Due' })}</FieldLabel>
            <Input type="date" value={fields.due} onValueChange={(due) => {
              set({ due })
              setDueChanged(true)
            }} />
          </Field>
          <Field name="priority">
            <FieldLabel>{t({ defaultMessage: 'Priority' })}</FieldLabel>
            <Select value={String(fields.priority >= 1 && fields.priority <= 4 ? 1 : fields.priority >= 6 ? 9 : fields.priority)}
              onValueChange={(v) => v !== null && set({ priority: Number(v) })}>
              <SelectTrigger>
                <SelectValue>{priorityText(fields.priority)}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                {[0, 1, 5, 9].map((p) => (
                  <SelectItem key={p} value={String(p)}>{priorityText(p)}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </div>
        <Field name="description">
          <FieldLabel>{t({ defaultMessage: 'Notes' })}</FieldLabel>
          <Textarea value={fields.description} rows={6} onValueChange={(description) => set({ description })} />
        </Field>
        {task.repeats ? <p className="muted">{t({ defaultMessage: 'This task repeats; its repetition is changed in a task program.' })}</p> : null}
        {list ? <p className="muted">{t({ defaultMessage: 'In “{list}”' }, { list: listName(list) })}</p> : null}
        {error ? <p className="notice" data-tone="danger" role="alert">{error}</p> : null}
        {writable ? (
          <div className="mail-compose-actions">
            <Button type="submit" data-variant="solid" disabled={save.isPending}>
              {save.isPending ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save' })}
            </Button>
            <Button render={<a href={back} onClick={go(back)} />}>{t({ defaultMessage: 'Cancel' })}</Button>
          </div>
        ) : null}
      </fieldset>
    </form>
  )
}

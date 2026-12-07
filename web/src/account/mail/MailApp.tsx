import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Input } from '@ui-sdk/react/input'
import { Menu, MenuContent, MenuItem, MenuTrigger } from '@ui-sdk/react/menu'
import { toast } from '@ui-sdk/react/toast'
import { forwardRef, useEffect, useId, useMemo, useState, type ComponentPropsWithoutRef, type FormEvent, type MouseEvent, type ReactNode } from 'react'
import { formatDateTime } from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, wentThrough } from '../../shared/query/index.ts'
import { EmptyState, ErrorState, LoadingState } from '../../shared/ui/index.ts'
import { accountErrorMessage, type Me } from '../api.ts'
import { composeHref, mailHref, navigate, type AccountRoute } from '../router.ts'
import { ComposePage } from './ComposePage.tsx'
import {
  ArchiveIcon,
  BackIcon,
  ChevronIcon,
  ForwardIcon,
  MoveIcon,
  PaperclipIcon,
  PencilIcon,
  ReplyAllIcon,
  ReplyIcon,
  RoleIcon,
  SearchIcon,
  StarIcon,
  TrashIcon,
  UnreadIcon, InboxIcon, JunkIcon, FolderIcon } from './icons.tsx'
import { changeEmails, downloadUrl, hasRemoteImages, viewUrl, type EmailSummary, type Mailbox, type MailSession } from './jmap.ts'
import { useEmail, useEmails, useMailboxes, useMailPush, useMailSession } from './queries.ts'
import { addressName, fileSize, folderTree, holds, listDate, mailboxName, mailboxTitle, mailboxTree, people, subjectText, unreadBelow, type FolderNode } from './text.ts'
import { Avatar } from './Avatar.tsx'
import { calendarPart } from './calendarPart.ts'
import { Invitation } from './Invitation.tsx'
import './mail.css'

type MailRoute = Extract<AccountRoute, { view: 'mail' } | { view: 'compose' }>
type ComposeRoute = Extract<AccountRoute, { view: 'compose' }>

const PAGE = 50

function failure(error: unknown) {
  return accountErrorMessage(error)
}

// Follows a link inside the mail program without loading the page again; with a modifier key or the middle
// button the browser opens it in a new tab, as any link.
function go(href: string) {
  return (event: MouseEvent) => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(href)
  }
}

// A button that shows only an icon: its name is for screen readers and shows as a hint on hover and focus.
type IconButtonProps = { label: string; children: ReactNode; href?: string; tone?: 'danger' } & Omit<ComponentPropsWithoutRef<'button'>, 'children'>

const IconButton = forwardRef<HTMLButtonElement, IconButtonProps>(function IconButton({ label, children, href, tone, ...rest }, ref) {
  if (href) {
    return (
      <a href={href} onClick={go(href)} className="mail-icon-button" aria-label={label} data-tip={label}>
        {children}
      </a>
    )
  }
  return (
    <button ref={ref} type="button" className="mail-icon-button" aria-label={label} data-tip={label} data-tone={tone} {...rest}>
      {children}
    </button>
  )
})

// The mail program in the browser: folders, the list of a folder, and a message or the message being written.
export function MailApp({ route, me }: { route: MailRoute; me: Me }) {
  useMailPush()
  const session = useMailSession()
  if (session.isPending) return <LoadingState />
  if (session.isError) return <ErrorState message={failure(session.error)} onRetry={() => session.refetch()} />
  return <MailView route={route} session={session.data} me={me} />
}

// The accounts in the order people expect: their own first.
function accountsOf(session: MailSession) {
  return Object.entries(session.accounts)
    .map(([id, a]) => ({ id, ...a }))
    .sort((a, b) => Number(b.isPersonal) - Number(a.isPersonal) || a.name.localeCompare(b.name))
}

function MailView({ route, session, me }: { route: MailRoute; session: MailSession; me: Me }) {
  const accounts = accountsOf(session)
  const own = session.primaryAccounts['urn:ietf:params:jmap:mail']
  const account = route.account && session.accounts[route.account] ? route.account : own
  const mailboxes = useMailboxes(account)
  const inbox = mailboxes.data?.find((m) => m.role === 'inbox')
  const mailboxId = route.mailbox && mailboxes.data?.some((m) => m.id === route.mailbox) ? route.mailbox : inbox?.id
  const mailbox = mailboxes.data?.find((m) => m.id === mailboxId)
  const composing = route.view === 'compose'
  const email = route.view === 'mail' ? route.email : undefined
  const search = route.view === 'mail' ? route.search : ''
  const readOnly = session.accounts[account]?.isReadOnly ?? true

  // An address without a folder (or with one that is gone) shows the inbox.
  useEffect(() => {
    if (route.view !== 'mail' || email || !mailboxes.data || !mailboxId) return
    if (route.account !== account || route.mailbox !== mailboxId) navigate(mailHref(account, mailboxId, undefined, search), true)
  }, [route, mailboxes.data, mailboxId, account, email, search])

  const write = composeHref(account, { mailbox: mailboxId })
  return (
    <div className={`mail${email || composing ? ' mail-reading' : ''}`}>
      <nav className="mail-folders" aria-label={t({ defaultMessage: 'Folders' })}>
        <Button className="mail-compose" data-variant="solid" render={<a href={write} onClick={go(write)} />}>
          <PencilIcon />
          {t({ defaultMessage: 'Write' })}
        </Button>
        {accounts.map((a) => (
          <FolderList key={a.id} accountId={a.id} name={a.isPersonal ? t({ defaultMessage: 'Your mail' }) : a.name}
            current={a.id === account ? mailboxId : undefined} foldable={!a.isPersonal} />
        ))}
      </nav>
      <section className="mail-list" aria-label={mailbox ? mailboxName(mailbox) : t({ defaultMessage: 'Messages' })}>
        {mailboxes.isError ? (
          <ErrorState message={failure(mailboxes.error)} onRetry={() => mailboxes.refetch()} />
        ) : mailbox ? (
          <MessageList key={`${account}/${mailbox.id}/${search}`} accountId={account} mailbox={mailbox} search={search} current={email} />
        ) : (
          <LoadingState />
        )}
      </section>
      <section className="mail-reader" aria-label={composing ? t({ defaultMessage: 'New message' }) : t({ defaultMessage: 'Message' })}>
        {composing ? (
          <ComposePage key={`${route.reply ?? ''}/${route.forward ?? ''}/${route.draft ?? ''}/${route.all}`}
            route={route as ComposeRoute} session={session} me={me} folder={mailboxId} />
        ) : email && mailbox ? (
          <Reader key={email} accountId={account} emailId={email} mailbox={mailbox}
            mailboxes={mailboxes.data ?? []} search={search} readOnly={readOnly} personal={session.accounts[account]?.isPersonal ?? false} />
        ) : (
          <EmptyState title={t({ defaultMessage: 'No message open' })} description={t({ defaultMessage: 'Choose a message from the list.' })} />
        )}
      </section>
    </div>
  )
}

// The folders of one mailbox. Those of shared mailboxes fold away (open while one of their folders is shown),
// so a few shared mailboxes don't push the own folders out of sight; folded, the unread messages still show.
function FolderList({ accountId, name, current, foldable }: { accountId: string; name: string; current?: string; foldable: boolean }) {
  const mailboxes = useMailboxes(accountId)
  const [open, setOpen] = useState(!foldable || current !== undefined)
  const listId = useId()
  const unread = mailboxes.data?.filter((m) => m.role !== 'junk' && m.role !== 'trash').reduce((n, m) => n + m.unreadEmails, 0) ?? 0
  return (
    <div className="mail-account" data-open={open || undefined}>
      {foldable ? (
        <h2 className="mail-account-name">
          <button type="button" className="mail-account-toggle" aria-expanded={open} aria-controls={listId} onClick={() => setOpen(!open)}>
            <ChevronIcon />
            <span className="mail-folder-name">{name}</span>
            {!open && unread > 0 ? (
              <span className="mail-count">
                {unread}
                <span className="visually-hidden"> {t({ defaultMessage: 'unread', description: 'After the number of unread messages of a folder' })}</span>
              </span>
            ) : null}
          </button>
        </h2>
      ) : (
        <h2 className="mail-account-name">{name}</h2>
      )}
      {!open ? null : mailboxes.isPending ? null : mailboxes.isError ? (
        <p className="muted">{t({ defaultMessage: "The folders couldn't be loaded." })}</p>
      ) : (
        <ul className="mail-folder-list" id={listId}>
          {folderTree(mailboxes.data).map((node) => (
            <FolderBranch key={node.key} accountId={accountId} node={node} depth={0} current={current} />
          ))}
        </ul>
      )}
    </div>
  )
}

// FolderBranch is one folder of the list with what is below it. A folder with folders below folds; a group
// (levels without a folder of their own) starts folded unless the open folder is inside it, and only folds.
function FolderBranch({ accountId, node, depth, current }: { accountId: string; node: FolderNode; depth: number; current?: string }) {
  const [open, setOpen] = useState(node.mailbox !== null || holds(node, current))
  const childrenId = useId()
  const mailbox = node.mailbox
  // Open, a folder counts its own unread messages and a group none; folded, both count what is below.
  const unread = open ? (mailbox?.unreadEmails ?? 0) : unreadBelow(node)
  const count =
    unread > 0 ? (
      <span className="mail-count">
        {unread}
        <span className="visually-hidden"> {t({ defaultMessage: 'unread', description: 'After the number of unread messages of a folder' })}</span>
      </span>
    ) : null
  const toggle =
    node.children.length > 0 ? (
      <button type="button" className="mail-folder-toggle" aria-expanded={open} aria-controls={childrenId} onClick={() => setOpen(!open)}
        aria-label={open ? t({ defaultMessage: 'Fold {folder}' }, { folder: node.label }) : t({ defaultMessage: 'Unfold {folder}' }, { folder: node.label })}>
        <ChevronIcon />
      </button>
    ) : null
  const href = mailbox ? mailHref(accountId, mailbox.id) : ''
  return (
    <li className="mail-folder-item" data-depth={Math.min(depth, 4)}>
      {mailbox ? (
        <a href={href} onClick={go(href)} className="mail-folder" aria-current={mailbox.id === current ? 'page' : undefined}
          data-folds={node.children.length > 0 || undefined}>
          <RoleIcon role={mailbox.role} />
          <span className="mail-folder-name">{node.label}</span>
          {count}
        </a>
      ) : (
        <button type="button" className="mail-folder mail-folder-group" aria-expanded={open} aria-controls={childrenId} onClick={() => setOpen(!open)}>
          <ChevronIcon />
          <FolderIcon />
          <span className="mail-folder-name">{node.label}</span>
          {count}
        </button>
      )}
      {mailbox ? toggle : null}
      {open && node.children.length > 0 ? (
        <ul className="mail-folder-list" id={childrenId}>
          {node.children.map((child) => (
            <FolderBranch key={child.key} accountId={accountId} node={child} depth={depth + 1} current={current} />
          ))}
        </ul>
      ) : null}
    </li>
  )
}

function MessageList({ accountId, mailbox, search, current }: { accountId: string; mailbox: Mailbox; search: string; current?: string }) {
  const [limit, setLimit] = useState(PAGE)
  const [text, setText] = useState(search)
  const emails = useEmails(accountId, mailbox.id, search, limit)
  const submit = (event: FormEvent) => {
    event.preventDefault()
    navigate(mailHref(accountId, mailbox.id, undefined, text))
  }
  return (
    <>
      <header className="mail-list-head">
        <h1 className="mail-title">{mailboxTitle(mailbox)}</h1>
        <form role="search" className="mail-search" onSubmit={submit}>
          <SearchIcon />
          <Input type="search" value={text} onValueChange={setText}
            aria-label={t({ defaultMessage: 'Search in {folder}' }, { folder: mailboxName(mailbox) })}
            placeholder={t({ defaultMessage: 'Search' })} />
        </form>
      </header>
      {emails.isPending ? (
        <LoadingState />
      ) : emails.isError ? (
        <ErrorState message={failure(emails.error)} onRetry={() => emails.refetch()} />
      ) : emails.data.emails.length === 0 ? (
        <EmptyState title={search ? t({ defaultMessage: 'Nothing found' }) : t({ defaultMessage: 'No messages' })}
          description={search ? t({ defaultMessage: 'No message in this folder has these words.' }) : undefined} />
      ) : (
        <>
          <ul className="mail-messages">
            {emails.data.emails.map((e) => (
              <MessageRow key={e.id} accountId={accountId} mailbox={mailbox} email={e} search={search} current={e.id === current} />
            ))}
          </ul>
          {emails.data.total > emails.data.emails.length ? (
            <div className="mail-more">
              <Button onClick={() => setLimit(limit + PAGE)} disabled={emails.isFetching}>
                {t({ defaultMessage: 'Show more' })}
              </Button>
              <span className="muted">
                {t({ defaultMessage: '{shown, number} of {total, number}' }, { shown: emails.data.emails.length, total: emails.data.total })}
              </span>
            </div>
          ) : null}
        </>
      )}
    </>
  )
}

function MessageRow({ accountId, mailbox, email, search, current }: {
  accountId: string; mailbox: Mailbox; email: EmailSummary; search: string; current: boolean
}) {
  const unread = !email.keywords.$seen
  const draft = !!email.keywords.$draft
  const outgoing = mailbox.role === 'sent' || mailbox.role === 'drafts'
  const href = draft && mailbox.role === 'drafts'
    ? composeHref(accountId, { mailbox: mailbox.id, draft: email.id })
    : mailHref(accountId, mailbox.id, email.id, search)
  return (
    <li>
      <a href={href} onClick={go(href)} className="mail-row" aria-current={current ? 'true' : undefined} data-unread={unread || undefined}>
        <span className="mail-row-dot" aria-hidden="true" />
        <span className="mail-row-who">
          {unread ? <span className="visually-hidden">{t({ defaultMessage: 'Unread:' })} </span> : null}
          {outgoing ? t({ defaultMessage: 'To {people}' }, { people: people(email.to) }) : people(email.from)}
        </span>
        <span className="mail-row-date">{listDate(email.receivedAt)}</span>
        <span className="mail-row-subject">{subjectText(email.subject)}</span>
        <span className="mail-row-marks">
          {email.hasAttachment ? (
            <span className="mail-mark">
              <PaperclipIcon />
              <span className="visually-hidden">{t({ defaultMessage: '(with attachments)' })}</span>
            </span>
          ) : null}
          {email.keywords.$flagged ? (
            <span className="mail-mark mail-mark-flag">
              <StarIcon filled />
              <span className="visually-hidden">{t({ defaultMessage: '(flagged)' })}</span>
            </span>
          ) : null}
        </span>
        <span className="mail-row-preview">{email.preview}</span>
      </a>
    </li>
  )
}

function Reader({ accountId, emailId, mailbox, mailboxes, search, readOnly, personal }: {
  accountId: string; emailId: string; mailbox: Mailbox; mailboxes: Mailbox[]; search: string; readOnly: boolean; personal: boolean
}) {
  const email = useEmail(accountId, emailId)
  const [images, setImages] = useState(false)
  const [remote, setRemote] = useState(false)
  const change = useMutation({
    mutationFn: (v: { update?: Record<string, Record<string, unknown>>; destroy?: string[] }) =>
      changeEmails(accountId, v.update ?? null, v.destroy ?? null),
    meta: { errorToast: failure },
  })
  const e = email.data
  const seen = e?.keywords.$seen
  const maySeen = mailbox.myRights.maySetSeen

  // Opening a message marks it read.
  useEffect(() => {
    if (e && !seen && maySeen) void change.mutateAsync({ update: { [e.id]: { 'keywords/$seen': true } } }).catch(() => undefined)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [e?.id, seen, maySeen])

  useEffect(() => {
    let live = true
    void hasRemoteImages(accountId, emailId).then((yes) => live && setRemote(yes))
    return () => {
      live = false
    }
  }, [accountId, emailId])

  const back = mailHref(accountId, mailbox.id, undefined, search)
  const trash = mailboxes.find((m) => m.role === 'trash')
  const archive = mailboxes.find((m) => m.role === 'archive')
  const junk = mailboxes.find((m) => m.role === 'junk')
  const inbox = mailboxes.find((m) => m.role === 'inbox')
  const moveTargets = useMemo(() => mailboxTree(mailboxes).filter(({ mailbox: m }) => m.id !== mailbox.id), [mailboxes, mailbox.id])

  if (email.isPending) return <LoadingState />
  if (email.isError) return <ErrorState message={failure(email.error)} onRetry={() => email.refetch()} />
  if (!e) {
    return <EmptyState title={t({ defaultMessage: "This message isn't there any more" })}
      action={<Button render={<a href={back} onClick={go(back)} />}>{t({ defaultMessage: 'Back to the list' })}</Button>} />
  }

  const move = async (to: Mailbox, done: string) => {
    if (await wentThrough(change.mutateAsync({ update: { [e.id]: { [`mailboxIds/${mailbox.id}`]: null, [`mailboxIds/${to.id}`]: true } } }))) {
      toast.success(done)
      navigate(back)
    }
  }
  const remove = async () => {
    if (trash && mailbox.id !== trash.id) {
      await move(trash, t({ defaultMessage: 'Moved to the trash.' }))
      return
    }
    const yes = await confirm({
      title: t({ defaultMessage: 'Delete this message for good?' }),
      description: t({ defaultMessage: "It can't be brought back." }),
      confirmLabel: t({ defaultMessage: 'Delete message' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (yes && (await wentThrough(change.mutateAsync({ destroy: [e.id] })))) navigate(back)
  }
  const toggle = (keyword: string, on: boolean) =>
    wentThrough(change.mutateAsync({ update: { [e.id]: { [`keywords/${keyword}`]: on ? true : null } } }))

  const reply = composeHref(accountId, { mailbox: mailbox.id, reply: e.id })
  const replyAll = composeHref(accountId, { mailbox: mailbox.id, reply: e.id, all: true })
  const forward = composeHref(accountId, { mailbox: mailbox.id, forward: e.id })
  const invitation = calendarPart(e.attachments)
  // The calendar part shown as an invitation is not listed again as a file without a name.
  const attachments = e.attachments.filter((a) => (a.disposition === 'attachment' || !a.cid) && !(a === invitation && !a.name))
  const sender = e.from?.[0]
  const flagged = !!e.keywords.$flagged
  return (
    <article className="mail-message">
      <div className="mail-toolbar" role="toolbar" aria-label={t({ defaultMessage: 'Actions for this message' })}>
        <span className="mail-back">
          <IconButton label={t({ defaultMessage: 'Back to the list' })} href={back}>
            <BackIcon />
          </IconButton>
        </span>
        <div className="mail-toolbar-group">
          <IconButton label={t({ defaultMessage: 'Reply', description: 'Button: answer a message' })} href={reply}>
            <ReplyIcon />
          </IconButton>
          <IconButton label={t({ defaultMessage: 'Reply all' })} href={replyAll}>
            <ReplyAllIcon />
          </IconButton>
          <IconButton label={t({ defaultMessage: 'Forward' })} href={forward}>
            <ForwardIcon />
          </IconButton>
        </div>
        {!readOnly ? (
          <div className="mail-toolbar-group">
            {archive && archive.id !== mailbox.id ? (
              <IconButton label={t({ defaultMessage: 'Archive', description: 'Button: move a message to the archive' })} onClick={() => void move(archive, t({ defaultMessage: 'Archived.' }))}>
                <ArchiveIcon />
              </IconButton>
            ) : null}
            {junk && inbox && mailbox.id === junk.id ? (
              <IconButton label={t({ defaultMessage: 'Not junk', description: 'Button: move a message out of the junk folder' })}
                onClick={() => void move(inbox, t({ defaultMessage: 'Moved to the inbox. Mail like this is kept out of Junk more and more.' }))}>
                <InboxIcon />
              </IconButton>
            ) : junk && mailbox.role !== 'trash' ? (
              <IconButton label={t({ defaultMessage: 'Junk', description: 'Button: move a message to the junk folder' })}
                onClick={() => void move(junk, t({ defaultMessage: 'Moved to Junk. Mail like this goes there more and more on its own.' }))}>
                <JunkIcon />
              </IconButton>
            ) : null}
            <Menu>
              <MenuTrigger
                render={<button type="button" className="mail-icon-button" aria-label={t({ defaultMessage: 'Move to' })} data-tip={t({ defaultMessage: 'Move to' })} />}>
                <MoveIcon />
              </MenuTrigger>
              <MenuContent>
                {moveTargets.map(({ mailbox: m }) => (
                  <MenuItem key={m.id} onSelect={() => void move(m, t({ defaultMessage: 'Moved to {folder}.' }, { folder: mailboxName(m) }))}>
                    {mailboxName(m)}
                  </MenuItem>
                ))}
              </MenuContent>
            </Menu>
            <IconButton label={trash && mailbox.id !== trash.id ? t({ defaultMessage: 'Move to the trash' }) : t({ defaultMessage: 'Delete for good' })}
              tone="danger" onClick={() => void remove()}>
              <TrashIcon />
            </IconButton>
          </div>
        ) : null}
        <div className="mail-toolbar-group">
          {maySeen ? (
            <IconButton label={t({ defaultMessage: 'Mark unread' })} onClick={() => void toggle('$seen', false).then((ok) => ok && navigate(back))}>
              <UnreadIcon />
            </IconButton>
          ) : null}
          {!readOnly ? (
            <IconButton label={flagged ? t({ defaultMessage: 'Remove flag' }) : t({ defaultMessage: 'Flag' })} aria-pressed={flagged}
              onClick={() => void toggle('$flagged', !flagged)}>
              <StarIcon filled={flagged} />
            </IconButton>
          ) : null}
        </div>
      </div>
      <header className="mail-message-head">
        <h2 className="mail-message-subject">{subjectText(e.subject)}</h2>
        <div className="mail-sender">
          <Avatar name={sender ? addressName(sender) : '?'} seed={sender?.email} />
          <div className="mail-sender-text">
            <div className="mail-sender-line">
              <span className="mail-sender-name">{sender ? addressName(sender) : t({ defaultMessage: '(nobody)' })}</span>
              {sender?.name ? <span className="mail-sender-address">{sender.email}</span> : null}
            </div>
            <div className="mail-recipients">
              {t({ defaultMessage: 'To {people}' }, { people: people(e.to) })}
              {e.cc?.length ? <>{' · '}{t({ defaultMessage: 'Copy to {people}' }, { people: people(e.cc) })}</> : null}
            </div>
          </div>
          <time className="mail-message-date" dateTime={e.sentAt ?? e.receivedAt}>{formatDateTime(e.sentAt ?? e.receivedAt)}</time>
        </div>
      </header>
      {invitation ? <Invitation accountId={accountId} part={invitation} from={sender?.email ?? ''} mine={personal} /> : null}
      {remote && !images ? (
        <p className="notice mail-images" role="status">
          <span>{t({ defaultMessage: 'Pictures from the internet are not shown, so the sender doesn’t learn that you read the message.' })}</span>
          <Button onClick={() => setImages(true)}>{t({ defaultMessage: 'Show pictures' })}</Button>
        </p>
      ) : null}
      <iframe
        className="mail-body"
        title={t({ defaultMessage: 'The message' })}
        src={viewUrl(accountId, e.id, images)}
        sandbox="allow-popups allow-popups-to-escape-sandbox"
        referrerPolicy="no-referrer"
      />
      {attachments.length > 0 ? (
        <section className="mail-attachments" aria-label={t({ defaultMessage: 'Attachments' })}>
          <ul>
            {attachments.map((a) => (
              <li key={a.partId ?? a.blobId}>
                <a className="mail-attachment" href={downloadUrl(accountId, a.blobId ?? '', a.name || t({ defaultMessage: 'attachment' }), a.type)} download>
                  <PaperclipIcon />
                  <span className="mail-attachment-name">{a.name || t({ defaultMessage: 'Unnamed attachment' })}</span>
                  <span className="muted">{fileSize(a.size)}</span>
                </a>
              </li>
            ))}
          </ul>
        </section>
      ) : null}
    </article>
  )
}

import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Input } from '@ui-sdk/react/input'
import { Menu, MenuContent, MenuItem, MenuTrigger } from '@ui-sdk/react/menu'
import { toast } from '@ui-sdk/react/toast'
import { useEffect, useMemo, useState, type FormEvent, type MouseEvent } from 'react'
import { formatDateTime } from '../../shared/format/index.ts'
import { t } from '../../shared/i18n/index.ts'
import { useMutation, wentThrough } from '../../shared/query/index.ts'
import { EmptyState, ErrorState, LoadingState } from '../../shared/ui/index.ts'
import { accountErrorMessage, type Me } from '../api.ts'
import { composeHref, mailHref, navigate, type AccountRoute } from '../router.ts'
import { ComposePage } from './ComposePage.tsx'
import { changeEmails, downloadUrl, hasRemoteImages, viewUrl, type EmailSummary, type Mailbox, type MailSession } from './jmap.ts'
import { useEmail, useEmails, useMailboxes, useMailPush, useMailSession } from './queries.ts'
import { addressName, fileSize, listDate, mailboxName, mailboxTree, people, subjectText } from './text.ts'
import './mail.css'

type MailRoute = Extract<AccountRoute, { view: 'mail' } | { view: 'compose' }>

const PAGE = 50

function failure(error: unknown) {
  return accountErrorMessage(error)
}

// Follows a link inside the mail program without loading the page again.
function go(href: string) {
  return (event: MouseEvent) => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(href)
  }
}

// The mail program in the browser: folders, the list of a folder, a message, writing.
export function MailApp({ route, me }: { route: MailRoute; me: Me }) {
  useMailPush()
  const session = useMailSession()
  if (session.isPending) return <LoadingState />
  if (session.isError) return <ErrorState message={failure(session.error)} onRetry={() => session.refetch()} />
  if (route.view === 'compose') return <ComposePage route={route} session={session.data} me={me} />
  return <MailView route={route} session={session.data} />
}

// The accounts in the order people expect: their own first.
function accountsOf(session: MailSession) {
  return Object.entries(session.accounts)
    .map(([id, a]) => ({ id, ...a }))
    .sort((a, b) => Number(b.isPersonal) - Number(a.isPersonal) || a.name.localeCompare(b.name))
}

function MailView({ route, session }: { route: Extract<MailRoute, { view: 'mail' }>; session: MailSession }) {
  const accounts = accountsOf(session)
  const own = session.primaryAccounts['urn:ietf:params:jmap:mail']
  const account = route.account && session.accounts[route.account] ? route.account : own
  const mailboxes = useMailboxes(account)
  const inbox = mailboxes.data?.find((m) => m.role === 'inbox')
  const mailboxId = route.mailbox && mailboxes.data?.some((m) => m.id === route.mailbox) ? route.mailbox : inbox?.id
  const mailbox = mailboxes.data?.find((m) => m.id === mailboxId)

  // An address without a folder (or with one that is gone) shows the inbox.
  useEffect(() => {
    if (mailboxes.data && mailboxId && (route.account !== account || route.mailbox !== mailboxId) && !route.email) {
      navigate(mailHref(account, mailboxId, undefined, route.search), true)
    }
  }, [mailboxes.data, mailboxId, account, route.account, route.mailbox, route.email, route.search])

  return (
    <div className={`mail${route.email ? ' mail-reading' : ''}`}>
      <nav className="mail-folders" aria-label={t({ defaultMessage: 'Folders' })}>
        <Button className="mail-compose" data-variant="solid" render={<a href={composeHref(account)} onClick={go(composeHref(account))} />}>
          {t({ defaultMessage: 'Write' })}
        </Button>
        {accounts.map((a) => (
          <FolderList key={a.id} accountId={a.id} name={a.isPersonal ? t({ defaultMessage: 'Your mail' }) : a.name}
            current={a.id === account ? mailboxId : undefined} />
        ))}
      </nav>
      <section className="mail-list" aria-label={mailbox ? mailboxName(mailbox) : t({ defaultMessage: 'Messages' })}>
        {mailboxes.isError ? (
          <ErrorState message={failure(mailboxes.error)} onRetry={() => mailboxes.refetch()} />
        ) : mailbox ? (
          <MessageList key={`${account}/${mailbox.id}/${route.search}`} accountId={account} mailbox={mailbox} search={route.search} current={route.email}
            readOnly={session.accounts[account]?.isReadOnly ?? true} />
        ) : (
          <LoadingState />
        )}
      </section>
      <section className="mail-reader" aria-label={t({ defaultMessage: 'Message' })}>
        {route.email && mailbox ? (
          <Reader key={route.email} accountId={account} emailId={route.email} mailbox={mailbox}
            mailboxes={mailboxes.data ?? []} search={route.search} readOnly={session.accounts[account]?.isReadOnly ?? true} />
        ) : (
          <EmptyState title={t({ defaultMessage: 'No message open' })} description={t({ defaultMessage: 'Choose a message from the list.' })} />
        )}
      </section>
    </div>
  )
}

function FolderList({ accountId, name, current }: { accountId: string; name: string; current?: string }) {
  const mailboxes = useMailboxes(accountId)
  return (
    <div className="mail-account">
      <h2 className="mail-account-name">{name}</h2>
      {mailboxes.isPending ? null : mailboxes.isError ? (
        <p className="muted">{t({ defaultMessage: "The folders couldn't be loaded." })}</p>
      ) : (
        <ul className="mail-folder-list">
          {mailboxTree(mailboxes.data).map(({ mailbox, depth }) => {
            const href = mailHref(accountId, mailbox.id)
            return (
              <li key={mailbox.id}>
                <a href={href} onClick={go(href)} className="mail-folder" aria-current={mailbox.id === current ? 'page' : undefined}
                  data-depth={Math.min(depth, 4)}>
                  <span className="mail-folder-name">{mailboxName(mailbox)}</span>
                  {mailbox.unreadEmails > 0 ? (
                    <span className="mail-count">
                      {mailbox.unreadEmails}
                      <span className="visually-hidden"> {t({ defaultMessage: 'unread', description: 'After the number of unread messages of a folder' })}</span>
                    </span>
                  ) : null}
                </a>
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}

function MessageList({ accountId, mailbox, search, current, readOnly }: {
  accountId: string; mailbox: Mailbox; search: string; current?: string; readOnly: boolean
}) {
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
        <h1 className="mail-title">{mailboxName(mailbox)}</h1>
        <form role="search" className="mail-search" onSubmit={submit}>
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
              <MessageRow key={e.id} accountId={accountId} mailbox={mailbox} email={e} search={search} current={e.id === current} readOnly={readOnly} />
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
  accountId: string; mailbox: Mailbox; email: EmailSummary; search: string; current: boolean; readOnly: boolean
}) {
  const unread = !email.keywords.$seen
  const draft = !!email.keywords.$draft
  const outgoing = mailbox.role === 'sent' || mailbox.role === 'drafts'
  const href = draft && mailbox.role === 'drafts' ? composeHref(accountId, { draft: email.id }) : mailHref(accountId, mailbox.id, email.id, search)
  return (
    <li>
      <a href={href} onClick={go(href)} className="mail-row" aria-current={current ? 'true' : undefined} data-unread={unread || undefined}>
        <span className="mail-row-who">
          {outgoing ? t({ defaultMessage: 'To {people}' }, { people: people(email.to) }) : people(email.from)}
        </span>
        <span className="mail-row-date">{listDate(email.receivedAt)}</span>
        <span className="mail-row-subject">
          {unread ? <span className="visually-hidden">{t({ defaultMessage: 'Unread:' })} </span> : null}
          {email.keywords.$flagged ? (
            <span className="mail-flag">
              <span aria-hidden="true">★</span>
              <span className="visually-hidden">{t({ defaultMessage: 'Flagged:' })} </span>
            </span>
          ) : null}
          {subjectText(email.subject)}
          {email.hasAttachment ? (
            <span className="mail-clip">
              <span aria-hidden="true">📎</span>
              <span className="visually-hidden"> {t({ defaultMessage: '(with attachments)' })}</span>
            </span>
          ) : null}
        </span>
        <span className="mail-row-preview">{email.preview}</span>
      </a>
    </li>
  )
}

function Reader({ accountId, emailId, mailbox, mailboxes, search, readOnly }: {
  accountId: string; emailId: string; mailbox: Mailbox; mailboxes: Mailbox[]; search: string; readOnly: boolean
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
  const moveTargets = useMemo(() => mailboxTree(mailboxes).filter(({ mailbox: m }) => m.id !== mailbox.id), [mailboxes, mailbox.id])

  if (email.isPending) return <LoadingState />
  if (email.isError) return <ErrorState message={failure(email.error)} onRetry={() => email.refetch()} />
  if (!e) {
    return <EmptyState title={t({ defaultMessage: "This message isn't there any more" })}
      action={<Button render={<a href={back} onClick={go(back)} />}>{t({ defaultMessage: 'Back to the list' })}</Button>} />
  }

  const move = async (to: Mailbox) => {
    if (await wentThrough(change.mutateAsync({ update: { [e.id]: { [`mailboxIds/${mailbox.id}`]: null, [`mailboxIds/${to.id}`]: true } } }))) {
      toast.success(t({ defaultMessage: 'Moved to {folder}.' }, { folder: mailboxName(to) }))
      navigate(back)
    }
  }
  const remove = async () => {
    if (trash && mailbox.id !== trash.id) {
      if (await wentThrough(change.mutateAsync({ update: { [e.id]: { [`mailboxIds/${mailbox.id}`]: null, [`mailboxIds/${trash.id}`]: true } } }))) {
        toast.success(t({ defaultMessage: 'Moved to the trash.' }))
        navigate(back)
      }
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
    void wentThrough(change.mutateAsync({ update: { [e.id]: { [`keywords/${keyword}`]: on ? true : null } } }))

  const attachments = e.attachments.filter((a) => a.disposition === 'attachment' || !a.cid)
  return (
    <article className="mail-message">
      <div className="mail-toolbar" role="toolbar" aria-label={t({ defaultMessage: 'Actions for this message' })}>
        <Button className="mail-back" render={<a href={back} onClick={go(back)} />}>{t({ defaultMessage: 'Back' })}</Button>
        <Button render={<a href={composeHref(accountId, { reply: e.id })} onClick={go(composeHref(accountId, { reply: e.id }))} />}>
          {t({ defaultMessage: 'Reply', description: 'Button: answer a message' })}
        </Button>
        <Button render={<a href={composeHref(accountId, { reply: e.id, all: true })} onClick={go(composeHref(accountId, { reply: e.id, all: true }))} />}>
          {t({ defaultMessage: 'Reply all' })}
        </Button>
        <Button render={<a href={composeHref(accountId, { forward: e.id })} onClick={go(composeHref(accountId, { forward: e.id }))} />}>
          {t({ defaultMessage: 'Forward' })}
        </Button>
        {maySeen ? (
          <Button onClick={() => { toggle('$seen', false); navigate(back) }}>{t({ defaultMessage: 'Mark unread' })}</Button>
        ) : null}
        {!readOnly ? (
          <>
            <Button onClick={() => toggle('$flagged', !e.keywords.$flagged)} aria-pressed={!!e.keywords.$flagged}>
              {e.keywords.$flagged ? t({ defaultMessage: 'Remove flag' }) : t({ defaultMessage: 'Flag' })}
            </Button>
            <Menu>
              <MenuTrigger render={<Button />}>{t({ defaultMessage: 'Move to' })}</MenuTrigger>
              <MenuContent>
                {moveTargets.map(({ mailbox: m }) => (
                  <MenuItem key={m.id} onSelect={() => void move(m)}>{mailboxName(m)}</MenuItem>
                ))}
              </MenuContent>
            </Menu>
            <Button onClick={() => void remove()}>{t({ defaultMessage: 'Delete' })}</Button>
          </>
        ) : null}
      </div>
      <header className="mail-message-head">
        <h2 className="mail-message-subject">{subjectText(e.subject)}</h2>
        <dl className="mail-message-meta">
          <div>
            <dt>{t({ defaultMessage: 'From', description: 'Who a message is from' })}</dt>
            <dd>{(e.from ?? []).map((a) => `${addressName(a)}${a.name ? ` <${a.email}>` : ''}`).join(', ')}</dd>
          </div>
          <div>
            <dt>{t({ defaultMessage: 'To', description: 'Who a message was sent to' })}</dt>
            <dd>{people(e.to)}</dd>
          </div>
          {e.cc?.length ? (
            <div>
              <dt>{t({ defaultMessage: 'Copy', description: 'Who got a copy of a message (Cc)' })}</dt>
              <dd>{people(e.cc)}</dd>
            </div>
          ) : null}
          <div>
            <dt>{t({ defaultMessage: 'Date' })}</dt>
            <dd>{formatDateTime(e.sentAt ?? e.receivedAt)}</dd>
          </div>
        </dl>
      </header>
      {remote && !images ? (
        <p className="notice mail-images" role="status">
          {t({ defaultMessage: 'Pictures from the internet are not shown, so the sender doesn’t learn that you read the message.' })}{' '}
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
          <h3>{t({ defaultMessage: 'Attachments' })}</h3>
          <ul>
            {attachments.map((a) => (
              <li key={a.partId ?? a.blobId}>
                <a href={downloadUrl(accountId, a.blobId ?? '', a.name || t({ defaultMessage: 'attachment' }), a.type)} download>
                  {a.name || t({ defaultMessage: 'Unnamed attachment' })}
                </a>{' '}
                <span className="muted">{fileSize(a.size)}</span>
              </li>
            ))}
          </ul>
        </section>
      ) : null}
    </article>
  )
}


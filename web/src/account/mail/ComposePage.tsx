import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { Field, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@ui-sdk/react/select'
import { toast } from '@ui-sdk/react/toast'
import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { t } from '../../shared/i18n/index.ts'
import { useMutation } from '../../shared/query/index.ts'
import { AddressPicker, ErrorState, LoadingState } from '../../shared/ui/index.ts'
import { accountErrorMessage, type Me } from '../api.ts'
import { mailHref, navigate, type AccountRoute } from '../router.ts'
import { useRecipientSuggestions } from '../contacts/suggestions.ts'
import { loadDraftHTML, loadEmail, saveDraft, sendMessage, uploadFile, type Draft, type Email, type Identity, type MailSession } from './jmap.ts'
import { CloseIcon, PaperclipIcon, SentIcon } from './icons.tsx'
import { useIdentities, useMailboxes } from './queries.ts'
import { RichEditor } from './RichEditor.tsx'
import { blocksToText, htmlToBlocks, isFormatted, messageHTML, textToBlocks, type Block } from './richtext.ts'
import { answerIdentity, bodyText, fileSize, forwarded, forwardSubject, quoted, replyRecipients, replySubject, withSignature } from './text.ts'

const MAX_RECIPIENTS = 100

type Attachment = Draft['attachments'][number]

type Start = {
  to: string[]
  cc: string[]
  bcc: string[]
  subject: string
  text: string
  // A saved draft's formatted version, if it has one.
  html: string | null
  inReplyTo: string[] | null
  references: string[] | null
  attachments: Attachment[]
  // The message answered (marked answered once sent) and the draft being edited.
  answered: string | null
  draft: string | null
  from: Email | null
}

function emailsOf(list: Email['to']): string[] {
  return (list ?? []).map((a) => a.email)
}

// What the form starts with: empty, an answer, a forwarded message, or a saved draft.
async function startOf(accountId: string, route: Extract<AccountRoute, { view: 'compose' }>, own: string[]): Promise<Start> {
  const empty: Start = { to: [], cc: [], bcc: [], subject: '', text: '', html: null, inReplyTo: null, references: null, attachments: [], answered: null, draft: null, from: null }
  const id = route.reply ?? route.forward ?? route.draft
  if (!id) return route.to ? { ...empty, to: [route.to] } : empty
  const e = await loadEmail(accountId, id)
  if (!e) return empty
  if (route.draft) {
    const html = await loadDraftHTML(accountId, id).catch(() => null)
    return {
      ...empty,
      to: emailsOf(e.to),
      cc: emailsOf(e.cc),
      bcc: emailsOf(e.bcc),
      subject: e.subject ?? '',
      text: bodyText(e),
      html,
      inReplyTo: e.inReplyTo,
      references: e.references,
      attachments: e.attachments.filter((a) => a.blobId).map((a) => ({ blobId: a.blobId!, name: a.name ?? '', type: a.type, size: a.size })),
      draft: e.id,
      from: e,
    }
  }
  if (route.forward) {
    return {
      ...empty,
      subject: forwardSubject(e.subject),
      text: forwarded(e),
      attachments: e.attachments.filter((a) => a.blobId).map((a) => ({ blobId: a.blobId!, name: a.name ?? '', type: a.type, size: a.size })),
      from: e,
    }
  }
  const { to, cc } = replyRecipients(e, route.all, own)
  const ids = e.messageId ?? []
  return {
    ...empty,
    to,
    cc,
    subject: replySubject(e.subject),
    text: quoted(e),
    inReplyTo: ids.length ? ids : null,
    references: ids.length ? [...(e.references ?? []), ...ids].slice(-50) : e.references,
    answered: e.id,
    from: e,
  }
}

// Writing a message, in the place of the message being read (beside the folder it was started from).
export function ComposePage({ route, session, me, folder }: {
  route: Extract<AccountRoute, { view: 'compose' }>; session: MailSession; me: Me; folder?: string
}) {
  const own = session.primaryAccounts['urn:ietf:params:jmap:mail']
  const accountId = route.account && session.accounts[route.account] ? route.account : own
  const identities = useIdentities(accountId)
  const mailboxes = useMailboxes(accountId)
  const [start, setStart] = useState<Start | null>(null)
  const [startError, setStartError] = useState<string | null>(null)

  useEffect(() => {
    let live = true
    const ownAddresses = [me.address, ...(identities.data ?? []).map((i) => i.email)]
    startOf(accountId, route, ownAddresses).then(
      // A draft has its signature already.
      (s) => live && setStart(route.draft ? s : { ...s, text: withSignature(s.text, me.signature) }),
      (error: unknown) => live && setStartError(accountErrorMessage(error)),
    )
    return () => {
      live = false
    }
    // Loaded once per page; the identities only refine who an answer goes to.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [accountId, route.reply, route.forward, route.draft, route.all, identities.isSuccess])

  if (startError) return <ErrorState message={startError} />
  if (!start || identities.isPending || mailboxes.isPending) return <LoadingState />
  if (identities.isError) return <ErrorState message={accountErrorMessage(identities.error)} onRetry={() => identities.refetch()} />
  if (mailboxes.isError) return <ErrorState message={accountErrorMessage(mailboxes.error)} onRetry={() => mailboxes.refetch()} />
  const drafts = mailboxes.data.find((m) => m.role === 'drafts')
  const sent = mailboxes.data.find((m) => m.role === 'sent')
  if (identities.data.length === 0 || !drafts) {
    return <ErrorState title={t({ defaultMessage: "You can't send from this mailbox" })}
      message={t({ defaultMessage: 'You may read it, but not send mail from it or keep drafts in it.' })} />
  }
  return (
    <ComposeForm accountId={accountId} start={start} identities={identities.data} draftsId={drafts.id} sentId={sent?.id ?? null}
      back={mailHref(accountId, route.mailbox ?? folder)} />
  )
}

function ComposeForm({ accountId, start, identities, draftsId, sentId, back }: {
  accountId: string; start: Start; identities: Identity[]; draftsId: string; sentId: string | null; back: string
}) {
  const suggestions = useRecipientSuggestions()
  const [identity, setIdentity] = useState<Identity>(() => {
    const sender = start.draft ? start.from?.from?.[0]?.email.toLowerCase() : undefined
    return (sender ? identities.find((i) => i.email.toLowerCase() === sender) : undefined) ?? answerIdentity(start.from, identities) ?? identities[0]
  })
  const [to, setTo] = useState(start.to)
  const [cc, setCc] = useState(start.cc)
  const [bcc, setBcc] = useState(start.bcc)
  const [showCopies, setShowCopies] = useState(start.cc.length + start.bcc.length > 0)
  const [subject, setSubject] = useState(start.subject)
  // The text as the editor holds it; it starts as the draft's formatted version, or the plain text (an answer's
  // quoted original becomes a quote).
  const [initial] = useState<Block[]>(() => (start.html ? htmlToBlocks(start.html) : textToBlocks(start.text)))
  const [blocks, setBlocks] = useState<Block[]>(initial)
  const textLabel = useId()
  const [attachments, setAttachments] = useState(start.attachments)
  const [pendingText, setPendingText] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [uploading, setUploading] = useState(0)
  const draftId = useRef(start.draft)
  const fileInput = useRef<HTMLInputElement>(null)
  const changed = useRef(false)

  // Sent as plain text unless something is formatted; then as HTML with the plain text beside it.
  const draft = (): Draft => ({ identity, to, cc, bcc, subject, text: blocksToText(blocks), html: isFormatted(blocks) ? messageHTML(blocks) : null, inReplyTo: start.inReplyTo, references: start.references, attachments })
  const save = useMutation({ mutationFn: () => saveDraft(accountId, draft(), draftsId, draftId.current) })
  const sendIt = useMutation({ mutationFn: () => sendMessage(accountId, draft(), draftsId, sentId, draftId.current, start.answered) })
  const upload = useMutation({ mutationFn: (file: File) => uploadFile(accountId, file) })
  const busy = save.isPending || sendIt.isPending

  const touch = () => {
    changed.current = true
    setError(null)
  }

  const onSend = async (event: FormEvent) => {
    event.preventDefault()
    if (pendingText.trim()) {
      setError(t({ defaultMessage: 'Finish the address you started typing, or remove it.' }))
      return
    }
    if (to.length + cc.length + bcc.length === 0) {
      setError(t({ defaultMessage: 'Add at least one recipient.' }))
      return
    }
    if (uploading > 0) {
      setError(t({ defaultMessage: 'Wait until the attachments are added.' }))
      return
    }
    if (!subject.trim()) {
      const yes = await confirm({
        title: t({ defaultMessage: 'Send without a subject?' }),
        confirmLabel: t({ defaultMessage: 'Send' }),
        cancelLabel: t({ defaultMessage: 'Cancel' }),
      })
      if (!yes) return
    }
    try {
      await sendIt.mutateAsync()
      changed.current = false
      toast.success(t({ defaultMessage: 'Your message was sent.' }))
      navigate(back)
    } catch (err) {
      setError(accountErrorMessage(err))
    }
  }

  const onSave = async () => {
    try {
      draftId.current = await save.mutateAsync()
      changed.current = false
      toast.success(t({ defaultMessage: 'Saved as a draft.' }))
    } catch (err) {
      setError(accountErrorMessage(err))
    }
  }

  const onCancel = async () => {
    if (changed.current) {
      const yes = await confirm({
        title: t({ defaultMessage: 'Throw away this message?' }),
        description: t({ defaultMessage: 'What you wrote since it was last saved is lost.' }),
        confirmLabel: t({ defaultMessage: 'Throw away' }),
        cancelLabel: t({ defaultMessage: 'Keep writing' }),
      })
      if (!yes) return
    }
    navigate(back)
  }

  const onFiles = async (files: FileList | null) => {
    if (!files) return
    touch()
    for (const file of Array.from(files)) {
      setUploading((n) => n + 1)
      try {
        const up = await upload.mutateAsync(file)
        setAttachments((list) => [...list, { blobId: up.blobId, name: file.name, type: up.type, size: up.size }])
      } catch (err) {
        toast.error(t({ defaultMessage: '{name} could not be added: {reason}' }, { name: file.name, reason: accountErrorMessage(err) }))
      } finally {
        setUploading((n) => n - 1)
      }
    }
    if (fileInput.current) fileInput.current.value = ''
  }

  // Leaving the page with changes asks first.
  useEffect(() => {
    const warn = (event: BeforeUnloadEvent) => {
      if (changed.current) event.preventDefault()
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [])

  return (
    <form className="mail-compose-page" onSubmit={onSend} noValidate>
      <header className="mail-compose-head">
        <h2>{start.answered ? t({ defaultMessage: 'Reply', description: 'Title of the page where an answer is written' }) : start.draft ? t({ defaultMessage: 'Draft' }) : t({ defaultMessage: 'New message' })}</h2>
        <button type="button" className="mail-icon-button" aria-label={t({ defaultMessage: 'Close' })} data-tip={t({ defaultMessage: 'Close' })}
          onClick={() => void onCancel()} disabled={busy}>
          <CloseIcon />
        </button>
      </header>
      <div className="form">
        {identities.length > 1 ? (
          <Field name="from">
            <FieldLabel>{t({ defaultMessage: 'From', description: 'The address a message is sent from' })}</FieldLabel>
            <Select value={identity.id} onValueChange={(id) => {
              const found = identities.find((i) => i.id === id)
              if (found) setIdentity(found)
            }}>
              <SelectTrigger>
                <SelectValue>{identity.email}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                {identities.map((i) => (
                  <SelectItem key={i.id} value={i.id}>{i.email}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        ) : null}
        <AddressPicker label={t({ defaultMessage: 'To', description: 'Recipients of a message' })} name="to" value={to}
          onChange={(v) => { setTo(v); touch() }} onTextChange={setPendingText} suggestions={suggestions} max={MAX_RECIPIENTS} />
        {showCopies ? (
          <>
            <AddressPicker label={t({ defaultMessage: 'Copy', description: 'Recipients of a copy of a message (Cc)' })} name="cc" value={cc}
              onChange={(v) => { setCc(v); touch() }} suggestions={suggestions} max={MAX_RECIPIENTS} />
            <AddressPicker label={t({ defaultMessage: 'Hidden copy', description: 'Recipients of a hidden copy of a message (Bcc)' })} name="bcc" value={bcc}
              onChange={(v) => { setBcc(v); touch() }} suggestions={suggestions} max={MAX_RECIPIENTS}
              description={t({ defaultMessage: 'The other recipients don’t see these addresses.' })} />
          </>
        ) : (
          <div>
            <Button onClick={() => setShowCopies(true)}>{t({ defaultMessage: 'Add copy or hidden copy' })}</Button>
          </div>
        )}
        <Field name="subject">
          <FieldLabel>{t({ defaultMessage: 'Subject' })}</FieldLabel>
          <Input value={subject} maxLength={998} onValueChange={(v) => { setSubject(v); touch() }} />
        </Field>
        <div className="mail-compose-text">
          <span id={textLabel} className="mail-compose-label">{t({ defaultMessage: 'Message' })}</span>
          {/* An answer or a forwarded message is written above the original: the cursor starts there. */}
          <RichEditor initial={initial} labelledBy={textLabel} autoFocusStart={!!start.answered || start.text.startsWith('\n')}
            onChange={(b) => { setBlocks(b); touch() }} />
        </div>
        <div className="mail-compose-attachments">
          <input ref={fileInput} type="file" multiple hidden onChange={(e) => void onFiles(e.target.files)} />
          <Button onClick={() => fileInput.current?.click()} disabled={busy}>
            <PaperclipIcon />
            {t({ defaultMessage: 'Attach files' })}
          </Button>
          {uploading > 0 ? <span className="muted" role="status">{t({ defaultMessage: 'Adding attachments…' })}</span> : null}
          {attachments.length > 0 ? (
            <ul className="mail-attachment-list">
              {attachments.map((a, i) => (
                <li key={`${a.blobId}-${i}`}>
                  <span>{a.name || t({ defaultMessage: 'Unnamed attachment' })}</span> <span className="muted">{fileSize(a.size)}</span>{' '}
                  <button type="button" className="mail-icon-button"
                    aria-label={t({ defaultMessage: 'Remove {name}', description: 'Takes an attachment off a message being written' }, { name: a.name })}
                    onClick={() => { setAttachments(attachments.filter((_, j) => j !== i)); touch() }}>
                    <CloseIcon />
                  </button>
                </li>
              ))}
            </ul>
          ) : null}
        </div>
        {error ? <p className="notice" data-tone="danger" role="alert">{error}</p> : null}
        <div className="form-actions mail-compose-actions">
          <Button type="submit" data-variant="solid" disabled={busy}>
            <SentIcon />
            {sendIt.isPending ? t({ defaultMessage: 'Sending…' }) : t({ defaultMessage: 'Send' })}
          </Button>
          <Button onClick={() => void onSave()} disabled={busy}>
            {save.isPending ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save draft' })}
          </Button>
          <Button onClick={() => void onCancel()} disabled={busy}>{t({ defaultMessage: 'Cancel' })}</Button>
        </div>
      </div>
    </form>
  )
}

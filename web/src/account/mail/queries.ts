import { useEffect } from 'react'
import { useQuery, useQueryClient } from '../../shared/query/index.ts'
import { loadEmail, loadEmails, loadIdentities, loadMailboxes, loadMailSession } from './jmap.ts'

// Keys of the mail program's data. Everything starts with 'mailbox-mail' so that new mail (push) refreshes
// all of it at once.
export const MAIL = 'mailbox-mail'
export const sessionKey = [MAIL, 'session'] as const
export const mailboxesKey = (account: string) => [MAIL, 'mailboxes', account] as const
export const emailsKey = (account: string, mailbox: string, search: string, limit: number) =>
  [MAIL, 'emails', account, mailbox, search, limit] as const
export const emailKey = (account: string, id: string) => [MAIL, 'email', account, id] as const
export const identitiesKey = (account: string) => [MAIL, 'identities', account] as const

export const useMailSession = () => useQuery({ queryKey: sessionKey, queryFn: loadMailSession })

export const useMailboxes = (account: string | undefined) =>
  useQuery({ queryKey: mailboxesKey(account ?? ''), queryFn: () => loadMailboxes(account!), enabled: !!account })

export const useEmails = (account: string | undefined, mailbox: string | undefined, search: string, limit: number) =>
  useQuery({
    queryKey: emailsKey(account ?? '', mailbox ?? '', search, limit),
    queryFn: () => loadEmails(account!, mailbox!, search, limit),
    enabled: !!account && !!mailbox,
    placeholderData: (previous) => previous,
  })

export const useEmail = (account: string | undefined, id: string | undefined) =>
  useQuery({ queryKey: emailKey(account ?? '', id ?? ''), queryFn: () => loadEmail(account!, id!), enabled: !!account && !!id })

export const useIdentities = (account: string | undefined) =>
  useQuery({ queryKey: identitiesKey(account ?? ''), queryFn: () => loadIdentities(account!), enabled: !!account })

// New mail and changes made elsewhere (other devices, mail programs) show at once: the server says when
// something changed, and the mail program loads again what it shows.
export function useMailPush() {
  const client = useQueryClient()
  useEffect(() => {
    if (typeof EventSource === 'undefined') return
    let source: EventSource | null = null
    let retry: ReturnType<typeof setTimeout> | null = null
    let stopped = false
    const open = () => {
      source = new EventSource('/jmap/eventsource?types=*&closeafter=no&ping=60', { withCredentials: true })
      source.addEventListener('state', () => {
        void client.invalidateQueries({
          predicate: (q) => q.queryKey[0] === MAIL && q.queryKey[1] !== 'session' && q.queryKey[1] !== 'identities',
        })
      })
      source.onerror = () => {
        source?.close()
        if (!stopped) retry = setTimeout(open, 15000)
      }
    }
    open()
    return () => {
      stopped = true
      source?.close()
      if (retry) clearTimeout(retry)
    }
  }, [client])
}

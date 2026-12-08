import { confirm } from '@ui-sdk/react/alert-dialog'
import { toast } from '@ui-sdk/react/toast'
import { useEffect, useState, type ReactNode } from 'react'
import { errorMessage, holdReload, isSavedButNotApplied } from '../../shared/api/index.ts'
import { useMutation, useQuery, useQueryClient, wentThrough } from '../../shared/query/index.ts'
import { useSession } from '../../shared/session/index.ts'
import {
  createAppPassword,
  deleteMailbox,
  exportHref,
  getMailboxKinds,
  setMailboxKind,
  setMailboxLimits,
  setMailboxPassword,
  turnOffMailboxTwoFactor,
  unblockMailbox,
} from './api.ts'
import {
  CreateAppPasswordDialog,
  MailboxLimitsDialog,
  MailboxPasswordDialog,
  MakePersonalDialog,
  NewAppPasswordDialog,
} from './MailboxDialogs.tsx'
import { mailKeys } from './queries.ts'
import type { LimitsChange, Mailbox, MailboxKind } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

// A change that is saved but not yet passed on to the mail server is not a failure for the person.
export async function saved(run: () => Promise<unknown>, success: string) {
  try {
    await run()
    toast.success(success)
  } catch (error) {
    if (!isSavedButNotApplied(error)) throw error
    toast.warning(errorMessage(error))
  }
}

// startDownload saves a file the server sends, like a click on a link.
function startDownload(href: string) {
  const link = document.createElement('a')
  link.href = href
  link.download = ''
  document.body.append(link)
  link.click()
  link.remove()
}

export type MailboxActions = {
  // The mail server offers rooms and equipment.
  offerResource: boolean
  // The admin manages the whole server: only they let a blocked mailbox send again, raise limits and
  // restore from backups.
  wholeServer: boolean
  setPassword: (mailbox: Mailbox) => void
  limits: (mailbox: Mailbox) => void
  addAppPassword: (mailbox: Mailbox) => void
  // An import's list changed without a change of the data here (a restore ended).
  refreshImports: (mailbox: Mailbox) => void
  download: (mailbox: Mailbox) => Promise<void>
  unblock: (mailbox: Mailbox) => Promise<void>
  turnOffTwoFactor: (mailbox: Mailbox) => Promise<void>
  remove: (mailbox: Mailbox) => Promise<boolean>
  makeShared: (mailbox: Mailbox) => Promise<void>
  makePersonal: (mailbox: Mailbox) => void
  makeResource: (mailbox: Mailbox) => Promise<void>
  // The dialogs the actions open; render them once on the page.
  dialogs: ReactNode
}

// What can be done to a mailbox with a confirmation or a short dialog, shared by the list of a domain and
// the mailbox's own page. Importing mail and connecting a device have pages of their own (links.ts).
export function useMailboxActions({ onDeleted }: { onDeleted?: () => void } = {}): MailboxActions {
  const queryClient = useQueryClient()
  const wholeServer = useSession().admin.all_domains
  const [passwordFor, setPasswordFor] = useState<Mailbox | null>(null)
  const [limitsFor, setLimitsFor] = useState<Mailbox | null>(null)
  const [personalFor, setPersonalFor] = useState<Mailbox | null>(null)
  const [appFor, setAppFor] = useState<Mailbox | null>(null)
  // The new app password, shown once; dropped when its dialog closes.
  const [newApp, setNewApp] = useState<{ address: string; name: string; password: string; sendOnly: boolean } | null>(null)
  // While the new app password is shown, a newer OwnMail doesn't reload the page: it is shown only once.
  const showingApp = newApp !== null
  useEffect(() => (showingApp ? holdReload() : undefined), [showingApp])
  // Rooms and equipment are offered once the mail server knows them.
  const kinds = useQuery({ queryKey: mailKeys.kinds, queryFn: getMailboxKinds })
  const offerResource = kinds.status === 'success' && kinds.data.includes('resource')

  // Making a mailbox personal and setting a password send the password: not kept after the answer.
  const changeKind = useMutation({
    mutationFn: ({ id, kind, password }: { id: string; kind: MailboxKind; password?: string }) =>
      setMailboxKind(id, kind, password),
    gcTime: 0,
  })
  // Making a mailbox shared comes from a confirmation, not a form, so its failure is a toast.
  const makeSharedMailbox = useMutation({
    mutationFn: (id: string) => setMailboxKind(id, 'shared'),
    meta: { errorToast: true },
  })
  const makeResourceMailbox = useMutation({
    mutationFn: (id: string) => setMailboxKind(id, 'resource'),
    meta: { errorToast: true },
  })
  // The answer holds the new password: not kept once the dialog has it.
  const saveAppPassword = useMutation({
    mutationFn: ({ id, name, sendOnly }: { id: string; name: string; sendOnly: boolean }) => createAppPassword(id, name, sendOnly),
    gcTime: 0,
  })
  const changePassword = useMutation({
    mutationFn: ({ id, password }: { id: string; password: string }) => setMailboxPassword(id, password),
    gcTime: 0,
  })
  const changeLimits = useMutation({
    mutationFn: ({ id, change }: { id: string; change: LimitsChange }) => setMailboxLimits(id, change),
  })
  const allowSending = useMutation({ mutationFn: unblockMailbox, meta: { errorToast: true } })
  const twoFactorOff = useMutation({ mutationFn: turnOffMailboxTwoFactor, meta: { errorToast: true } })
  // Leaves a page about the mailbox before the refresh after the change would load it again and find nothing.
  const removeMailbox = useMutation({ mutationFn: deleteMailbox, meta: { errorToast: true }, onSuccess: () => onDeleted?.() })

  function refreshImports(mailbox: Mailbox) {
    void queryClient.invalidateQueries({ queryKey: mailKeys.imports(mailbox) })
  }

  async function download(mailbox: Mailbox) {
    const yes = await confirm({
      title: t({ defaultMessage: 'Download all mail of {address}?' }, { address: mailbox.address }),
      description:
        t({ defaultMessage: 'You get one .zip file with every folder of the mailbox. It can be imported here again or opened with mail programs that read .mbox files. The download is noted in the activity log.' }),
      confirmLabel: t({ defaultMessage: 'Download all mail' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (yes) startDownload(exportHref(mailbox.domain, mailbox.local_part))
  }

  async function makeShared(mailbox: Mailbox) {
    const yes = await confirm({
      title: t({ defaultMessage: 'Make {address} a shared mailbox?' }, { address: mailbox.address }),
      description:
        mailbox.kind === 'resource'
          ? t({ defaultMessage: 'Its calendar no longer answers invitations by itself, and its booking rules are removed. The people with access keep it, and the bookings stay in its calendar.' })
          : t({ defaultMessage: 'Nobody can sign in to it directly any more: its password and app passwords are removed, and every mail program and phone signed in to it is signed out at once. The mail stays. Afterwards, choose the people of the organisation who may use it with their own sign-in.' }),
      confirmLabel: t({ defaultMessage: 'Make shared' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    if (await wentThrough(makeSharedMailbox.mutateAsync(mailbox.id))) toast.success(t({ defaultMessage: '{address} is now a shared mailbox.' }, { address: mailbox.address }))
  }

  async function makeResource(mailbox: Mailbox) {
    const yes = await confirm({
      title: t({ defaultMessage: 'Make {address} a room or equipment?' }, { address: mailbox.address }),
      description:
        mailbox.kind === 'personal'
          ? t({ defaultMessage: 'Nobody can sign in to it directly any more: its password and app passwords are removed, and every mail program and phone signed in to it is signed out at once. Its calendar then answers invitations from the organisation by itself. Afterwards, set its booking rules and who looks after its bookings.' })
          : t({ defaultMessage: 'Its calendar then answers invitations from the organisation by itself. The people with access keep it; those with write access look after the bookings.' }),
      confirmLabel: t({ defaultMessage: 'Make a room or equipment' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    if (await wentThrough(makeResourceMailbox.mutateAsync(mailbox.id)))
      toast.success(t({ defaultMessage: '{address} is now a room or equipment. Set its booking rules to choose who may book it.' }, { address: mailbox.address }))
  }

  async function makePersonal(password: string) {
    if (!personalFor) return
    const mailbox = personalFor
    await saved(
      () => changeKind.mutateAsync({ id: mailbox.id, kind: 'personal', password }),
      t({ defaultMessage: '{address} is now a personal mailbox.' }, { address: mailbox.address }),
    )
    setPersonalFor(null)
  }

  async function createApp(name: string, sendOnly: boolean) {
    if (!appFor) return
    const mailbox = appFor
    // Errors stay in the form. The server always answers a saved app password with its password.
    const created = await saveAppPassword.mutateAsync({ id: mailbox.id, name, sendOnly })
    setAppFor(null)
    setNewApp({ address: mailbox.address, name: created.name, password: created.password, sendOnly: created.send_only })
  }

  async function savePassword(password: string) {
    if (!passwordFor) return
    await saved(
      () => changePassword.mutateAsync({ id: passwordFor.id, password }),
      t({ defaultMessage: 'The password of {address} was changed.' }, { address: passwordFor.address }),
    )
    setPasswordFor(null)
  }

  async function saveLimits(change: LimitsChange) {
    if (!limitsFor) return
    if (Object.keys(change).length > 0) {
      await saved(
        () => changeLimits.mutateAsync({ id: limitsFor.id, change }),
        t({ defaultMessage: 'The limits of {address} were changed.' }, { address: limitsFor.address }),
      )
    }
    setLimitsFor(null)
  }

  async function unblock(mailbox: Mailbox) {
    if (await wentThrough(allowSending.mutateAsync(mailbox.id))) toast.success(t({ defaultMessage: '{address} can send again.' }, { address: mailbox.address }))
  }

  async function turnOffTwoFactor(mailbox: Mailbox) {
    const yes = await confirm({
      title: t({ defaultMessage: 'Turn off two-factor sign-in for {address}?' }, { address: mailbox.address }),
      description:
        t({ defaultMessage: "Its mailbox page then asks only for the password again, also on a stolen phone or laptop that knows it. Do this for someone who lost their phone and their backup codes, after making sure it's really them. They can turn it on again themselves. Mail programs are not affected." }),
      confirmLabel: t({ defaultMessage: 'Turn off two-factor sign-in' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    if (await wentThrough(twoFactorOff.mutateAsync(mailbox.id))) {
      toast.success(t({ defaultMessage: '{address} signs in to its mailbox page with the password alone now.' }, { address: mailbox.address }))
    }
  }

  async function remove(mailbox: Mailbox): Promise<boolean> {
    const yes = await confirm({
      title: t({ defaultMessage: 'Delete {address}?' }, { address: mailbox.address }),
      description: t({ defaultMessage: "All mail stored in this mailbox is deleted, and mail to the address is turned away. This can't be undone." }),
      confirmLabel: t({ defaultMessage: 'Delete mailbox' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return false
    if (await wentThrough(removeMailbox.mutateAsync(mailbox.id))) {
      toast.success(t({ defaultMessage: '{address} was deleted.' }, { address: mailbox.address }))
      return true
    }
    return false
  }

  const dialogs = (
    <>
      <MakePersonalDialog mailbox={personalFor} onClose={() => setPersonalFor(null)} onSubmit={makePersonal} />
      <MailboxPasswordDialog mailbox={passwordFor} onClose={() => setPasswordFor(null)} onSubmit={savePassword} />
      <MailboxLimitsDialog mailbox={limitsFor} isAdmin={wholeServer} onClose={() => setLimitsFor(null)} onSubmit={saveLimits} />
      <CreateAppPasswordDialog mailbox={appFor} onClose={() => setAppFor(null)} onSubmit={createApp} />
      <NewAppPasswordDialog created={newApp} onClose={() => setNewApp(null)} />
    </>
  )

  return {
    offerResource,
    setPassword: (mailbox) => setPasswordFor(mailbox),
    limits: setLimitsFor,
    addAppPassword: (mailbox) => setAppFor(mailbox),
    refreshImports,
    download,
    unblock,
    turnOffTwoFactor,
    wholeServer,
    remove,
    makeShared,
    makePersonal: setPersonalFor,
    makeResource,
    dialogs,
  }
}

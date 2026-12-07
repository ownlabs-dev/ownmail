import { confirm } from '@ui-sdk/react/alert-dialog'
import { Button } from '@ui-sdk/react/button'
import { toast } from '@ui-sdk/react/toast'
import { errorMessage } from '../../shared/api/index.ts'
import { useMutation, useQuery } from '../../shared/query/index.ts'
import { Section } from '../../shared/ui/index.ts'
import { forgetMailboxLearned, mailboxLearned } from './api.ts'
import type { Mailbox } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

// LearnedSection shows how much the mailbox's spam filter learned from mail moved into and out of Junk, and
// lets it start over, for example after someone sorted a lot of wanted mail into Junk by mistake.
export function LearnedSection({ mailbox }: { mailbox: Pick<Mailbox, 'id' | 'address'> }) {
  const key = ['mail', 'learned', mailbox.id]
  const learned = useQuery({ queryKey: key, queryFn: () => mailboxLearned(mailbox.id) })
  const forget = useMutation({ mutationFn: () => forgetMailboxLearned(mailbox.id) })

  async function startOver() {
    const yes = await confirm({
      title: t({ defaultMessage: 'Let the spam filter of {address} start over?' }, { address: mailbox.address }),
      description: t({ defaultMessage: 'It forgets what it learned from mail moved into and out of Junk. Until it has learned again, the filter of the whole server judges the mail.' }),
      confirmLabel: t({ defaultMessage: 'Start over' }),
      cancelLabel: t({ defaultMessage: 'Cancel' }),
    })
    if (!yes) return
    try {
      await forget.mutateAsync()
      toast.success(t({ defaultMessage: 'The spam filter of {address} starts over.' }, { address: mailbox.address }))
    } catch (failure) {
      toast.error(errorMessage(failure))
    }
  }

  const counts = learned.data
  return (
    <Section
      title={t({ defaultMessage: 'Spam filter' })}
      description={t({ defaultMessage: 'Learns from mail the person moves into and out of Junk.' })}
      actions={
        counts && counts.spam + counts.ham > 0 ? (
          <Button onClick={() => void startOver()} disabled={forget.isPending}>
            {t({ defaultMessage: 'Start over' })}
          </Button>
        ) : undefined
      }
    >
      <p className="muted">
        {learned.isError
          ? errorMessage(learned.error)
          : !counts
            ? t({ defaultMessage: 'Loading…' })
            : counts.spam + counts.ham === 0
              ? t({ defaultMessage: 'Nothing learned yet.' })
              : t(
                  { defaultMessage: 'Learned from {spam, plural, one {# spam message} other {# spam messages}} and {ham, plural, one {# wanted message} other {# wanted messages}}.' },
                  { spam: counts.spam, ham: counts.ham },
                )}
      </p>
    </Section>
  )
}

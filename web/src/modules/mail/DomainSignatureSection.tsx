import { Field, FieldDescription, FieldLabel } from '@ui-sdk/react/field'
import { Switch, SwitchThumb } from '@ui-sdk/react/switch'
import { toast } from '@ui-sdk/react/toast'
import { useMutation } from '../../shared/query/index.ts'
import { Section } from '../../shared/ui/index.ts'
import { setMailDomainSignature } from './api.ts'
import type { MailDomain } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

// DomainSignatureSection lets the domain owner have the server add each mailbox's own signature to mail that
// leaves the organisation, also when it is sent from a mail program that knows nothing of it.
export function DomainSignatureSection({ mail }: { mail: MailDomain }) {
  const save = useMutation({
    mutationFn: (add: boolean) => setMailDomainSignature(mail.domain, add),
    meta: { errorToast: true },
    onSuccess: (domain) =>
      toast.success(domain.add_signature ? t({ defaultMessage: 'Signatures are now added to mail to outside addresses.' }) : t({ defaultMessage: 'Mail now leaves as the mail program wrote it.' })),
  })
  const on = save.isPending ? save.variables : (mail.add_signature ?? false)

  return (
    <Section title={t({ defaultMessage: 'Signatures' })}>
      <Field className="mail-apps-switch">
        <Switch checked={on} disabled={save.isPending} onCheckedChange={(next) => save.mutate(next === true)}>
          <SwitchThumb />
        </Switch>
        <div className="choice-text">
          <FieldLabel>{t({ defaultMessage: 'Add the signature to mail to outside addresses' })}</FieldLabel>
          <FieldDescription>
            {t({ defaultMessage: 'Each person sets their signature in their own account settings. It is added at the end of every message they send to someone outside your domains, also from Outlook, Apple Mail or a phone. Messages that already contain it, and signed or encrypted messages, stay as they are.' })}
          </FieldDescription>
        </div>
      </Field>
    </Section>
  )
}

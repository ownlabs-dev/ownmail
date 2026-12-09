import { Field, FieldDescription, FieldLabel } from '@ui-sdk/react/field'
import { Switch, SwitchThumb } from '@ui-sdk/react/switch'
import { toast } from '@ui-sdk/react/toast'
import { useMutation } from '../../shared/query/index.ts'
import { Section } from '../../shared/ui/index.ts'
import { setMailDomainPlusAddressing } from './api.ts'
import { takesTaggedAddresses } from './plusAddressing.ts'
import type { MailDomain } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

// DomainPlusAddressingSection lets the domain owner refuse mail to name+tag@ addresses, which otherwise reaches
// name@ (on by default).
export function DomainPlusAddressingSection({ mail }: { mail: MailDomain }) {
  const save = useMutation({
    mutationFn: (on: boolean) => setMailDomainPlusAddressing(mail.domain, on),
    meta: { errorToast: true },
    onSuccess: (domain) =>
      toast.success(
        takesTaggedAddresses(domain)
          ? t({ defaultMessage: 'Mail to addresses with a tag now arrives.' })
          : t({ defaultMessage: 'Mail to addresses with a tag is now refused.' }),
      ),
  })
  const on = save.isPending ? save.variables : takesTaggedAddresses(mail)

  return (
    <Section title={t({ defaultMessage: 'Addresses with a tag' })}>
      <Field className="mail-apps-switch">
        <Switch checked={on} disabled={save.isPending} onCheckedChange={(next) => save.mutate(next === true)}>
          <SwitchThumb />
        </Switch>
        <div className="choice-text">
          <FieldLabel>{t({ defaultMessage: 'Take addresses with a tag' })}</FieldLabel>
          <FieldDescription>
            {t(
              {
                defaultMessage:
                  'Mail to {tagged} reaches {plain}, so people can sort their mail or see who passed their address on. This works for forwarding addresses and groups too. When off, such mail is refused, unless the whole address is set up or the domain takes mail to all other addresses.',
                description: 'tagged is an example address like name+anything@example.com, plain the same without the tag',
              },
              { tagged: `name+anything@${mail.domain}`, plain: `name@${mail.domain}` },
            )}
          </FieldDescription>
        </div>
      </Field>
    </Section>
  )
}

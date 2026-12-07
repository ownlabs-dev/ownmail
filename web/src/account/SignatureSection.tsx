import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Textarea } from '@ui-sdk/react/textarea'
import { toast } from '@ui-sdk/react/toast'
import { useState } from 'react'
import { useMutation } from '../shared/query/index.ts'
import { Section } from '../shared/ui/index.ts'
import { accountErrorMessage, setSignature, type Me } from './api.ts'
import { t } from '../shared/i18n/index.ts'

export const SIGNATURE_MAX = 4000

// SignatureSection keeps the text the person signs their mail with. Writing in the browser puts it in; mail
// programs that take it from the server (JMAP) get it too.
export function SignatureSection({ me, onChange }: { me: Me; onChange: (me: Me) => void }) {
  const [text, setText] = useState(me.signature ?? '')
  const [error, setError] = useState<string | null>(null)
  const save = useMutation({ mutationFn: setSignature })
  const changed = text.trimEnd() !== (me.signature ?? '')

  async function submit() {
    if ([...text].length > SIGNATURE_MAX) {
      setError(t({ defaultMessage: 'A signature has at most {max} characters.' }, { max: SIGNATURE_MAX }))
      return
    }
    setError(null)
    try {
      const next = await save.mutateAsync(text)
      onChange(next)
      setText(next.signature ?? '')
      toast.success(next.signature ? t({ defaultMessage: 'Your signature is saved.' }) : t({ defaultMessage: 'Your mail is now written without a signature.' }))
    } catch (failure) {
      setError(accountErrorMessage(failure))
    }
  }

  return (
    <Section
      title={t({ defaultMessage: 'Signature' })}
      description={t({ defaultMessage: 'Put below every message you write here, new ones, answers and forwards. Mail programs on computers and phones keep their own signature.' })}
    >
      <div className="account-signature">
        <Field name="signature" invalid={error ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'Your signature' })}</FieldLabel>
          <Textarea value={text} rows={5} onChange={(event) => setText(event.target.value)}
            placeholder={t({ defaultMessage: 'For example your name, company and phone number' })} />
          <FieldDescription>{t({ defaultMessage: 'Leave it empty for none.' })}</FieldDescription>
          {error ? <FieldError match>{error}</FieldError> : null}
        </Field>
        <div className="form-actions">
          <Button data-variant="solid" disabled={!changed || save.isPending} onClick={() => void submit()}>
            {save.isPending ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save' })}
          </Button>
        </div>
      </div>
    </Section>
  )
}

import { Button } from '@ui-sdk/react/button'
import { Field, FieldDescription, FieldLabel } from '@ui-sdk/react/field'
import { Input } from '@ui-sdk/react/input'
import { Radio, RadioGroup, RadioIndicator } from '@ui-sdk/react/radio'
import { t } from '../i18n/index.ts'
import { guideHref } from '../routing/index.ts'
import { copyText } from './copy.ts'

// Sending keys are app passwords that only send: a person's own program (a web shop, a form, a
// script) sends mail with one, through the sending endpoint or as the password for sending, and
// can never read the mailbox. The administration and the mailbox area share these pieces.

/** Where programs send to: the sending endpoint of the mail host this page is served from. */
const sendingAddress = () => `${window.location.origin}/send`

const GUIDE = () => guideHref('Usage', 'sending-from-your-own-programs')

/**
 * AppPasswordKind chooses what a new app password is for: a mail program or device, or only
 * sending from the person's own program. Choosing the latter shows why to be careful with it.
 */
export function AppPasswordKind({
  sendOnly,
  disabled,
  onChange,
}: {
  sendOnly: boolean
  disabled?: boolean
  onChange: (sendOnly: boolean) => void
}) {
  return (
    <Field>
      <FieldLabel>{t({ defaultMessage: 'Used for' })}</FieldLabel>
      <RadioGroup value={sendOnly ? 'send' : 'mail'} disabled={disabled} onValueChange={(value) => onChange(value === 'send')}>
        <Field>
          <Radio value="mail">
            <RadioIndicator />
          </Radio>
          <div className="choice-text">
            <FieldLabel>{t({ defaultMessage: 'A mail program or device' })}</FieldLabel>
            <FieldDescription>{t({ defaultMessage: 'Reads and sends mail, like the mailbox password.' })}</FieldDescription>
          </div>
        </Field>
        <Field>
          <Radio value="send">
            <RadioIndicator />
          </Radio>
          <div className="choice-text">
            <FieldLabel>{t({ defaultMessage: 'Only sending, from your own program' })}</FieldLabel>
            <FieldDescription>
              {t({ defaultMessage: 'For a web shop, a contact form or a script that sends mail. It can’t read any mail.' })}
            </FieldDescription>
          </div>
        </Field>
      </RadioGroup>
      {sendOnly ? <SendingWarning /> : null}
    </Field>
  )
}

/** SendingWarning: mail of a program leaves from the server everyone's mail leaves from. */
export function SendingWarning() {
  return (
    <div className="notice sending-warning" role="note">
      <p>
        <strong>{t({ defaultMessage: 'Your program’s mail leaves from the same server as everyone else’s mail here.' })}</strong>{' '}
        {t({
          defaultMessage:
            'If it sends too much, writes to old or bought lists, or people mark its mail as spam, mail providers may refuse all mail from this server or file it as spam. Repairing that takes weeks.',
        })}
      </p>
      <p>
        {t({
          defaultMessage:
            'Use the key for mail people expect, like confirmations, new passwords and invoices. For newsletters and advertising, use a service made for them.',
        })}
      </p>
    </div>
  )
}

/** SendingKeyUse shows, next to a new sending key, where the program sends to and how to learn more. */
export function SendingKeyUse({ address }: { address: string }) {
  const target = sendingAddress()
  return (
    <>
      <Field name="sending_address">
        <FieldLabel>{t({ defaultMessage: 'Address to send to' })}</FieldLabel>
        <Input readOnly value={target} spellCheck={false} autoComplete="off" onFocus={(event) => event.currentTarget.select()} />
        <FieldDescription>
          {t(
            {
              defaultMessage:
                'Your program sends each message there with this key. The key also works as the password for sending from a mail program as {address}.',
            },
            { address },
          )}{' '}
          <a href={GUIDE()} target="_blank" rel="noreferrer">
            {t({ defaultMessage: 'How programs send with it' })}
          </a>
        </FieldDescription>
      </Field>
      <div className="form-actions">
        <Button onClick={() => copyText(target)}>{t({ defaultMessage: 'Copy address' })}</Button>
      </div>
    </>
  )
}

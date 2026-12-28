import { FormattedMessage, t } from '../i18n/index.ts'
import { guideHref } from '../routing/index.ts'

// On the sign-in and setup screens opened over http://, where the browser doesn't keep the sign-in.
// testSetup: this server can be started so that it works anyway (only the administration can).
export function HttpsNotice({ testSetup = false }: { testSetup?: boolean }) {
  return (
    <div className="notice https-notice" role="alert">
      <p>
        <strong>{t({ defaultMessage: "Signing in doesn't work at this address" })}</strong>
      </p>
      <p>
        <FormattedMessage
          defaultMessage="This page was opened with <code>http://</code>, and your browser only keeps you signed in with <code>https://</code>. Open OwnMail at its <code>https://</code> address."
          values={{ code: (chunks) => <code>{chunks}</code> }}
        />{' '}
        <a href={guideHref('Docker', 'behind-your-own-reverse-proxy')} target="_blank" rel="noreferrer">
          {t({ defaultMessage: 'How to set it up' })}
        </a>
      </p>
      {testSetup ? (
        <p>
          <FormattedMessage
            defaultMessage="Just trying it out on your own network? Start OwnMail with <code>OWNMAIL_INSECURE_HTTP=true</code>."
            values={{ code: (chunks) => <code>{chunks}</code> }}
          />
        </p>
      ) : null}
    </div>
  )
}

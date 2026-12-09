import { useMutation } from '../../shared/query/index.ts'
import { announceSaved, RelayEditor, saveSettings, testRelay, type ServerSettings } from '../../shared/settings/index.ts'
import { cancelOnEscape } from './inline.ts'
import { t } from '../../shared/i18n/index.ts'

type Props = { settings: ServerSettings; onSaved: (settings: ServerSettings) => void; onDone: () => void }

// RelayForm sets the server mail to other servers goes through (unless a domain has its own), tests the connection
// to it, or removes it.
export function RelayForm({ settings, onSaved, onDone }: Props) {
  const save = useMutation({ mutationFn: saveSettings })
  const test = useMutation({ mutationFn: testRelay })

  return (
    <RelayEditor
      className="form setting-form"
      saved={settings.mail_relay}
      busy={save.isPending || test.isPending}
      testing={test.isPending}
      saving={save.isPending}
      onCancel={onDone}
      onKeyDown={cancelOnEscape(onDone)}
      test={(relay) => test.mutateAsync(relay)}
      save={async (relay) => {
        const result = await save.mutateAsync({ mail_relay: relay })
        onSaved(result.settings)
        announceSaved(result, t({ defaultMessage: 'Mail to other servers now goes through {host}.' }, { host: relay.host }))
        onDone()
      }}
      remove={
        settings.mail_relay
          ? {
              label: t({ defaultMessage: 'Send directly' }),
              run: async () => {
                const result = await save.mutateAsync({ mail_relay: { host: '', port: 0, username: '' } })
                onSaved(result.settings)
                announceSaved(result, t({ defaultMessage: 'Mail to other servers is sent directly again.' }))
                onDone()
              },
            }
          : undefined
      }
    />
  )
}

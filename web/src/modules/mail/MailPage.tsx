import { useSearchParams } from '../../shared/routing/index.ts'
import type { ModuleProps } from '../types.ts'
import { ArchivePage } from './ArchivePage.tsx'
import { ConnectPage } from './ConnectPage.tsx'
import { ForwardingPage } from './ForwardingPage.tsx'
import { ImportPage } from './ImportPage.tsx'
import { FilteredPage } from './FilteredPage.tsx'
import { MailboxPage } from './MailboxPage.tsx'
import { MailDomainPage, type DomainTab } from './MailDomainPage.tsx'
import { MailDomainsList } from './MailDomainsList.tsx'
import { RelayPage } from './RelayPage.tsx'

const TABS: DomainTab[] = ['dns', 'settings']

// #/domains
// #/domains/<domain>[/dns|/settings]
// #/domains/<domain>/mailboxes/<local part>[/import[?upload=<id>]|/connect[?created=1]]
// #/domains/<domain>/forwarding/new, #/domains/<domain>/forwarding/<address>
// #/domains/<domain>/archive, #/domains/<domain>/filtered, #/domains/<domain>/relay
export function MailPage({ segments }: ModuleProps) {
  const query = useSearchParams()
  const [raw, sub, name, page] = segments
  if (!raw) return <MailDomainsList />
  const domain = raw.toLowerCase()
  if (sub === 'mailboxes' && name) {
    const localPart = name.toLowerCase()
    const key = `${domain}/${localPart}`
    if (page === 'import') return <ImportPage key={`${key}/import/${query.get('upload') ?? ''}`} domain={domain} localPart={localPart} upload={query.get('upload')} />
    if (page === 'connect') return <ConnectPage key={`${key}/connect`} domain={domain} localPart={localPart} created={query.get('created') === '1'} />
    return <MailboxPage key={key} domain={domain} localPart={localPart} />
  }
  if (sub === 'archive') return <ArchivePage key={`${domain}/archive`} domain={domain} />
  if (sub === 'relay') return <RelayPage key={`${domain}/relay`} domain={domain} />
  if (sub === 'filtered') return <FilteredPage key={`${domain}/filtered`} domain={domain} />
  if (sub === 'forwarding' && name) {
    const address = name === 'new' ? null : name.toLowerCase()
    return <ForwardingPage key={`${domain}/forwarding/${address ?? 'new'}`} domain={domain} address={address} />
  }
  const tab = TABS.find((candidate) => candidate === sub) ?? 'addresses'
  return <MailDomainPage key={domain} domain={domain} tab={tab} />
}

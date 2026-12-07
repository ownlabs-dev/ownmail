import type { ArchiveEntry, MailDomainArchive } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

// The years a domain can keep its archive. Common record-keeping periods (6 and 10 years in Germany) are
// among them.
export const ARCHIVE_YEARS = [1, 2, 3, 5, 6, 7, 8, 10, 15, 20, 25, 30]

// What the archive does now, as said after saving.
export function archiveText(archive: MailDomainArchive): string {
  if (archive.years === 0) {
    return archive.hold
      ? t({ defaultMessage: 'No new copies are made; everything kept so far stays.' })
      : t({ defaultMessage: 'No new copies are made; those kept so far stay until their time is up.' })
  }
  return archive.hold
    ? t({ defaultMessage: 'Every message is kept for {years, plural, one {# year} other {# years}}; nothing is removed for now.' }, { years: archive.years })
    : t({ defaultMessage: 'Every message is kept for {years, plural, one {# year} other {# years}}.' }, { years: archive.years })
}

// Which way a message went, from the mailbox's side.
export function directionText(entry: Pick<ArchiveEntry, 'direction'>): string {
  return entry.direction === 'out' ? t({ defaultMessage: 'Sent' }) : t({ defaultMessage: 'Received' })
}

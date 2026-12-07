import { Button } from '@ui-sdk/react/button'
import { Checkbox, CheckboxIndicator } from '@ui-sdk/react/checkbox'
import { Field, FieldDescription, FieldLabel } from '@ui-sdk/react/field'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@ui-sdk/react/select'
import { toast } from '@ui-sdk/react/toast'
import { useState } from 'react'
import { useMutation } from '../../shared/query/index.ts'
import { hrefFor } from '../../shared/routing/index.ts'
import { Section } from '../../shared/ui/index.ts'
import { setMailDomainArchive } from './api.ts'
import { archiveText, ARCHIVE_YEARS } from './archive.ts'
import type { MailDomain } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

// ArchiveSection sets how long the domain keeps a copy of all its mail, apart from the mailboxes, and whether
// nothing may be removed from it (hold).
export function ArchiveSection({ mail }: { mail: MailDomain }) {
  const current = mail.archive ?? { years: 0, hold: false }
  const [years, setYears] = useState(String(current.years))
  const [hold, setHold] = useState(current.hold)
  const save = useMutation({
    mutationFn: () => setMailDomainArchive(mail.domain, { years: Number(years), hold }),
    meta: { errorToast: true },
    onSuccess: (domain) => toast.success(archiveText(domain.archive ?? { years: 0, hold: false })),
  })
  const changed = Number(years) !== current.years || hold !== current.hold
  const options = [{ value: '0', label: t({ defaultMessage: 'No copies' }) }, ...ARCHIVE_YEARS.map((n) => ({ value: String(n), label: t({ defaultMessage: '{n, plural, one {# year} other {# years}}' }, { n }) }))]

  return (
    <Section
      title={t({ defaultMessage: 'Archive' })}
      description={t({ defaultMessage: 'A copy of every message that reaches or leaves a mailbox of {domain}, kept apart from the mailboxes: deleting a message, a folder or a mailbox does not touch it.' }, { domain: mail.domain })}
      actions={current.years > 0 || current.hold ? <Button render={<a href={hrefFor('domains', mail.domain, 'archive')} />}>{t({ defaultMessage: 'Open the archive' })}</Button> : undefined}
    >
      <div className="mail-archive-form">
        <Field name="archive-years">
          <FieldLabel>{t({ defaultMessage: 'Keep copies for' })}</FieldLabel>
          <Select value={years} onValueChange={(value) => value && setYears(value)}>
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {options.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <FieldDescription>
            {t({ defaultMessage: 'Copies older than this are removed. Changing it applies to the copies kept so far too. With no copies, those kept so far stay until their time is up.' })}
          </FieldDescription>
        </Field>
        <Field className="mail-choice">
          <Checkbox checked={hold} onCheckedChange={(next) => setHold(next === true)}>
            <CheckboxIndicator />
          </Checkbox>
          <div className="choice-text">
            <FieldLabel>{t({ defaultMessage: 'Keep everything for now' })}</FieldLabel>
            <FieldDescription>{t({ defaultMessage: 'Nothing is removed from the archive while this is on, also past its time, for example while a dispute is under way.' })}</FieldDescription>
          </div>
        </Field>
        <div className="form-actions">
          <Button data-variant="solid" disabled={!changed || save.isPending} onClick={() => save.mutate()}>
            {save.isPending ? t({ defaultMessage: 'Saving…' }) : t({ defaultMessage: 'Save' })}
          </Button>
        </div>
      </div>
    </Section>
  )
}

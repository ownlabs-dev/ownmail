import { Button } from '@ui-sdk/react/button'
import { Checkbox, CheckboxIndicator } from '@ui-sdk/react/checkbox'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { Input, InputGroup } from '@ui-sdk/react/input'
import { Radio, RadioGroup, RadioIndicator } from '@ui-sdk/react/radio'
import { useState, type FormEvent } from 'react'
import { errorMessage } from '../../shared/api/index.ts'
import { usePageTitle } from '../../shared/hooks/index.ts'
import { useMutation, useQuery } from '../../shared/query/index.ts'
import { hrefFor } from '../../shared/routing/index.ts'
import { AddressPicker, ArrowLeftIcon, EmptyState, ErrorState, LoadingState, PageHeader } from '../../shared/ui/index.ts'
import { createAlias, listAliases, updateAlias } from './api.ts'
import { goBack } from './links.ts'
import { saved } from './mailboxActions.tsx'
import { mailKeys } from './queries.ts'
import { checkSenders, checkTargets, MODERATORS_MAX, pendingAddress, SENDER_POLICIES, SENDERS_MAX, TARGETS_MAX, validateLocalPart } from './rules.ts'
import type { AliasOptions, MailAlias, SenderPolicy } from './types.ts'
import { useAddressSuggestions } from './useAddressSuggestions.ts'
import { t } from '../../shared/i18n/index.ts'

type Errors = { local?: string; targets?: string; senders?: string; moderators?: string; form?: string }
type Scope = 'one' | 'all'

export function AliasForm({
  domain,
  existing,
  catchAllTaken,
  onSubmit,
  onCancel,
}: {
  domain: string
  existing: MailAlias | null
  catchAllTaken: boolean
  onSubmit: (localPart: string, targets: string[], options: AliasOptions) => Promise<void>
  onCancel: () => void
}) {
  const [scope, setScope] = useState<Scope>(existing?.catch_all ? 'all' : 'one')
  const [local, setLocal] = useState(existing && !existing.catch_all ? existing.local_part : '')
  const [targets, setTargets] = useState<string[]>(existing ? existing.targets : [])
  const [pendingText, setPendingText] = useState('')
  const suggestions = useAddressSuggestions()
  const [policy, setPolicy] = useState<SenderPolicy>(existing?.sender_policy ?? 'anyone')
  const [senders, setSenders] = useState<string[]>(existing?.senders ?? [])
  const [pendingSender, setPendingSender] = useState('')
  const [hidden, setHidden] = useState(existing?.hide_from_directory ?? false)
  const [moderators, setModerators] = useState<string[]>(existing?.moderators ?? [])
  const [pendingModerator, setPendingModerator] = useState('')
  const [errors, setErrors] = useState<Errors>({})
  const [busy, setBusy] = useState(false)
  const allDisabled = catchAllTaken && !existing?.catch_all

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const found: Errors = {}
    if (scope === 'one') {
      const problem = validateLocalPart(local)
      if (problem) found.local = problem
    }
    const problem = pendingText.trim() ? pendingAddress() : checkTargets(targets)
    if (problem) found.targets = problem
    if (scope === 'one' && policy === 'chosen') {
      const sendersProblem = pendingSender.trim() ? pendingAddress() : checkSenders(senders)
      if (sendersProblem) found.senders = sendersProblem
    }
    if (scope === 'one' && policy !== 'anyone' && pendingModerator.trim()) found.moderators = pendingAddress()
    if (found.local || found.targets || found.senders || found.moderators) {
      setErrors(found)
      return
    }
    setErrors({})
    setBusy(true)
    try {
      // Mail to every other address can't be limited to some senders.
      const options: AliasOptions =
        scope === 'all'
          ? { sender_policy: 'anyone', senders: [], hide_from_directory: false, moderators: [] }
          : { sender_policy: policy, senders: policy === 'chosen' ? senders : [], hide_from_directory: hidden, moderators: policy === 'anyone' ? [] : moderators }
      await onSubmit(scope === 'all' ? '*' : local.trim().toLowerCase(), targets, options)
    } catch (failure) {
      setErrors({ form: errorMessage(failure) })
      setBusy(false)
    }
  }

  return (
    <form className="form" onSubmit={submit} noValidate>
      <Field>
        <FieldLabel>{t({ defaultMessage: 'Mail sent to' })}</FieldLabel>
        <RadioGroup value={scope} onValueChange={(value) => value && setScope(value as Scope)}>
          <Field>
            <Radio value="one">
              <RadioIndicator />
            </Radio>
            <div className="choice-text">
              <FieldLabel>{t({ defaultMessage: 'One address' })}</FieldLabel>
              <FieldDescription>{t({ defaultMessage: 'For example sales@{domain}.' }, { domain })}</FieldDescription>
            </div>
          </Field>
          <Field disabled={allDisabled}>
            <Radio value="all" disabled={allDisabled}>
              <RadioIndicator />
            </Radio>
            <div className="choice-text">
              <FieldLabel>{t({ defaultMessage: 'All other addresses' })}</FieldLabel>
              <FieldDescription>
                {allDisabled
                  ? t({ defaultMessage: 'There is one for this domain already; edit that one instead.' })
                  : t({ defaultMessage: 'Every address on {domain} that has no mailbox or forwarding of its own.' }, { domain })}
              </FieldDescription>
            </div>
          </Field>
        </RadioGroup>
      </Field>
      {scope === 'one' ? (
        <Field name="local_part" invalid={errors.local ? true : undefined}>
          <FieldLabel>{t({ defaultMessage: 'Address' })}</FieldLabel>
          <InputGroup className="address-input">
            <Input
              value={local}
              placeholder={t({ defaultMessage: 'sales' })}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              onValueChange={(value) => {
                setLocal(value)
                setErrors((current) => ({ ...current, local: undefined, form: undefined }))
              }}
            />
            <span className="address-suffix" aria-hidden="true">
              @{domain}
            </span>
          </InputGroup>
          {errors.local ? <FieldError match>{errors.local}</FieldError> : null}
        </Field>
      ) : null}
      <AddressPicker
        label={t({ defaultMessage: 'Deliver to' })}
        name="targets"
        value={targets}
        onChange={(next) => {
          setTargets(next)
          setErrors((current) => ({ ...current, targets: undefined, form: undefined }))
        }}
        onTextChange={setPendingText}
        suggestions={suggestions}
        exclude={existing && !existing.catch_all ? [existing.address] : local.trim() ? [`${local.trim().toLowerCase()}@${domain}`] : []}
        max={TARGETS_MAX}
        placeholder={t({ defaultMessage: 'Search or type an address, like info@{domain}' }, { domain })}
        description={t({ defaultMessage: 'Mailboxes here or addresses anywhere else. Up to {TARGETS_MAX}.' }, { TARGETS_MAX })}
        error={errors.targets}
      />
      {scope === 'one' ? (
        <>
          <Field>
            <FieldLabel>{t({ defaultMessage: 'Who may write to this address' })}</FieldLabel>
            <RadioGroup
              value={policy}
              onValueChange={(value) => {
                const found = SENDER_POLICIES().find((option) => option.value === value)
                if (found) setPolicy(found.value)
              }}
            >
              {SENDER_POLICIES().map((option) => (
                <Field key={option.value}>
                  <Radio value={option.value}>
                    <RadioIndicator />
                  </Radio>
                  <div className="choice-text">
                    <FieldLabel>{option.label}</FieldLabel>
                    <FieldDescription>{option.hint}</FieldDescription>
                  </div>
                </Field>
              ))}
            </RadioGroup>
          </Field>
          {policy === 'chosen' ? (
            <AddressPicker
              label={t({ defaultMessage: 'Who may write' })}
              name="senders"
              value={senders}
              onChange={(next) => {
                setSenders(next)
                setErrors((current) => ({ ...current, senders: undefined, form: undefined }))
              }}
              onTextChange={setPendingSender}
              suggestions={suggestions}
              max={SENDERS_MAX}
              domains
              placeholder={t({ defaultMessage: 'An address, like anna@partner.com, or a domain, like partner.com' })}
              description={t({ defaultMessage: 'A domain lets every address of it write. Mail from outside must prove it comes from there.' })}
              error={errors.senders}
            />
          ) : null}
          {policy !== 'anyone' ? (
            <AddressPicker
              label={t({ defaultMessage: 'Moderators' })}
              name="moderators"
              value={moderators}
              onChange={(next) => {
                setModerators(next)
                setErrors((current) => ({ ...current, moderators: undefined, form: undefined }))
              }}
              onTextChange={setPendingModerator}
              suggestions={suggestions}
              max={MODERATORS_MAX}
              placeholder={t({ defaultMessage: 'Search or type a person’s address, like anna@{domain}' }, { domain })}
              description={t({ defaultMessage: 'Optional. Mail from anyone else then waits for one of these people to let it through or discard it, instead of being refused. They find it on their account page. The sender is not told. Mail nobody decides on is removed after 7 days.' })}
              error={errors.moderators}
            />
          ) : null}
          <Field className="mail-choice">
            <Checkbox checked={hidden} onCheckedChange={(next) => setHidden(next === true)}>
              <CheckboxIndicator />
            </Checkbox>
            <div className="choice-text">
              <FieldLabel>{t({ defaultMessage: 'Hide from the address book' })}</FieldLabel>
              <FieldDescription>
                {t({ defaultMessage: 'People of the organisation don’t see this address when they look up addresses. Mail still arrives.' })}
              </FieldDescription>
            </div>
          </Field>
        </>
      ) : null}
      {errors.form ? (
        <p className="form-error" role="alert">
          {errors.form}
        </p>
      ) : null}
      <div className="form-actions">
        <Button disabled={busy} onClick={onCancel}>
          {t({ defaultMessage: 'Cancel' })}
        </Button>
        <Button type="submit" data-variant="solid" disabled={busy}>
          {busy ? t({ defaultMessage: 'Saving…' }) : existing ? t({ defaultMessage: 'Save' }) : t({ defaultMessage: 'Add forwarding' })}
        </Button>
      </div>
    </form>
  )
}

type AliasChange = { existing: MailAlias | null; localPart: string; targets: string[]; options: AliasOptions }

// #/domains/<domain>/forwarding/new and #/domains/<domain>/forwarding/<address>: adding or editing one
// forwarding. address is null for a new one.
export function ForwardingPage({ domain, address }: { domain: string; address: string | null }) {
  const aliases = useQuery({ queryKey: mailKeys.aliases(domain), queryFn: () => listAliases(domain) })
  const saveAlias = useMutation({
    mutationFn: ({ existing, localPart, targets, options }: AliasChange) =>
      existing ? updateAlias(existing.id, localPart, targets, options) : createAlias(domain, localPart, targets, options),
  })
  const domainHref = hrefFor('domains', domain)
  const leave = () => goBack(domainHref)
  const list = aliases.status === 'success' ? aliases.data : []
  const existing = address ? (list.find((alias) => alias.address === address) ?? null) : null
  const title = address ? t({ defaultMessage: 'Edit forwarding' }) : t({ defaultMessage: 'Add forwarding' })
  usePageTitle(`${title} · ${domain}`)

  async function save(localPart: string, targets: string[], options: AliasOptions) {
    const to = targets.join(', ')
    const done =
      localPart === '*'
        ? t({ defaultMessage: 'Mail to all other addresses on {domain} now goes to {targets}.' }, { domain, targets: to })
        : t({ defaultMessage: 'Mail to {address} now goes to {targets}.' }, { address: `${localPart}@${domain}`, targets: to })
    await saved(() => saveAlias.mutateAsync({ existing, localPart, targets, options }), done)
    leave()
  }

  const header = (
    <PageHeader
      back={
        <a className="inline-link" href={domainHref}>
          <ArrowLeftIcon />
          {domain}
        </a>
      }
      title={title}
      description={t({ defaultMessage: 'Mail to an address without a mailbox of its own goes on to the addresses you list.' })}
    />
  )

  if (aliases.status === 'pending') return <LoadingState label={t({ defaultMessage: 'Loading forwarding…' })} />
  if (aliases.status === 'error') {
    return <ErrorState title={t({ defaultMessage: "Couldn't load the forwarding" })} message={errorMessage(aliases.error)} onRetry={() => aliases.refetch()} />
  }
  if (address && !existing) {
    return (
      <EmptyState
        title={t({ defaultMessage: 'No such forwarding' })}
        description={t(
          { defaultMessage: "{address} isn't passed on anywhere." },
          { address: address.startsWith('*@') ? t({ defaultMessage: 'All other addresses @{domain}' }, { domain }) : address },
        )}
        action={<a href={domainHref}>Show the addresses of {domain}</a>}
      />
    )
  }
  return (
    <>
      {header}
      <div className="section mail-page-form">
        <AliasForm
          key={existing?.id ?? 'new'}
          domain={domain}
          existing={existing}
          catchAllTaken={list.some((alias) => alias.catch_all)}
          onSubmit={save}
          onCancel={leave}
        />
      </div>
    </>
  )
}

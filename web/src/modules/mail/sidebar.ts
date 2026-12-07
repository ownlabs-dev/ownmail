import { useQuery } from '../../shared/query/index.ts'
import { hrefFor, type Route } from '../../shared/routing/index.ts'
import { MailIcon, RecordsIcon, RedirectIcon, ListIcon, SettingsIcon, ShieldIcon } from '../../shared/ui/index.ts'
import type { NavRow } from '../types.ts'
import { listAliases, listMailboxes, listMailDomains, listOrganisations } from './api.ts'
import { forwardingHref, mailboxHref } from './links.ts'
import { mailKeys } from './queries.ts'
import { fullness, fullnessText, sortAliases } from './rules.ts'
import type { MailAlias, MailDomain, Mailbox } from './types.ts'
import { t } from '../../shared/i18n/index.ts'

// The domains are the families of the sidebar's rail: one tile each, with its mailboxes and forwarding
// as the rows of its column.

export type FamilyStatus = 'ok' | 'attention'

export type Family = Pick<MailDomain, 'domain' | 'active' | 'mailboxes' | 'aliases'>

// A domain works once its mail records point here; until then someone has to enter them.
export function familyStatus(family: Pick<Family, 'active'>): FamilyStatus {
  return family.active ? 'ok' : 'attention'
}

// Getters, so each read is in the current language.
export const STATUS_TEXT: Record<FamilyStatus, string> = {
  get ok() {
    return t({ defaultMessage: 'receives mail', description: 'A domain, after its name' })
  },
  get attention() {
    return t({ defaultMessage: 'waits for its mail records', description: 'A domain, after its name' })
  },
}

const mailboxesText = (count: number) => t({ defaultMessage: '{count, plural, one {# mailbox} other {# mailboxes}}' }, { count })
const aliasesText = (count: number) =>
  t({ defaultMessage: '{count, plural, one {# forwarding address} other {# forwarding addresses}}' }, { count })

export function familySummary(family: Pick<Family, 'mailboxes' | 'aliases'>): string {
  return [mailboxesText(family.mailboxes), aliasesText(family.aliases)].join(' · ')
}

export function overviewSummary(families: Pick<Family, 'mailboxes' | 'aliases'>[]): string {
  const mailboxes = families.reduce((sum, family) => sum + family.mailboxes, 0)
  const aliases = families.reduce((sum, family) => sum + family.aliases, 0)
  return [
    t({ defaultMessage: '{count, plural, one {# domain} other {# domains}}' }, { count: families.length }),
    mailboxesText(mailboxes),
    aliasesText(aliases),
  ].join(' · ')
}

const on = (route: Route, ...segments: string[]) =>
  route.segments.length === segments.length && within(route, ...segments)

// The page or one of the pages below it (a mailbox's import and connect pages).
const within = (route: Route, ...segments: string[]) =>
  route.segments.length >= segments.length && segments.every((segment, index) => route.segments[index] === segment)

// The pages of a domain, then its mailboxes and its forwarding. Lists still loading (null) leave their
// section out.
export function familyRows(
  family: Pick<Family, 'domain' | 'active' | 'mailboxes' | 'aliases'>,
  mailboxes: Pick<Mailbox, 'id' | 'domain' | 'local_part' | 'display_name' | 'kind' | 'quota_bytes' | 'usage'>[] | null,
  aliases: Pick<MailAlias, 'id' | 'address' | 'domain' | 'local_part' | 'catch_all' | 'targets'>[] | null,
): NavRow[] {
  const { domain } = family
  const records = family.active
    ? { status: 'live' as const, statusText: t({ defaultMessage: 'Mail arrives here' }) }
    : { status: 'attention' as const, statusText: t({ defaultMessage: 'Waiting for its mail records' }) }
  const pages: NavRow[] = [
    {
      key: 'addresses',
      label: t({ defaultMessage: 'Addresses' }),
      href: hrefFor('domains', domain),
      icon: ListIcon,
      detail: String(family.mailboxes + family.aliases),
      isCurrent: (route) => on(route, 'domains', domain),
    },
    {
      key: 'dns',
      label: t({ defaultMessage: 'DNS records' }),
      href: hrefFor('domains', domain, 'dns'),
      icon: RecordsIcon,
      ...records,
      isCurrent: (route) => on(route, 'domains', domain, 'dns'),
    },
    {
      key: 'filtered',
      label: t({ defaultMessage: 'Filtered mail' }),
      href: hrefFor('domains', domain, 'filtered'),
      icon: ShieldIcon,
      isCurrent: (route) => on(route, 'domains', domain, 'filtered'),
    },
    {
      key: 'settings',
      label: t({ defaultMessage: 'Settings' }),
      href: hrefFor('domains', domain, 'settings'),
      icon: SettingsIcon,
      isCurrent: (route) => on(route, 'domains', domain, 'settings'),
    },
  ]
  const boxes: NavRow[] = [...(mailboxes ?? [])]
    .sort((a, b) => a.local_part.localeCompare(b.local_part))
    .map((mailbox) => {
      const blocked = mailbox.usage?.blocked === true
      const full = fullness(mailbox)
      const kind =
        mailbox.kind === 'shared'
          ? t({ defaultMessage: 'Shared' })
          : mailbox.kind === 'resource'
            ? t({ defaultMessage: 'Room or equipment' })
            : ''
      return {
        key: `mailbox:${mailbox.id}`,
        label: `${mailbox.local_part}@`,
        href: mailboxHref(mailbox),
        icon: MailIcon,
        hint: mailbox.display_name || kind || undefined,
        section: t({ defaultMessage: 'Mailboxes' }),
        ...(blocked
          ? { status: 'attention' as const, statusText: t({ defaultMessage: "Can't send" }) }
          : full
            ? { status: 'attention' as const, statusText: fullnessText(full) }
            : {}),
        isCurrent: (route) => within(route, 'domains', domain, 'mailboxes', mailbox.local_part),
      }
    })
  const forwarding: NavRow[] = sortAliases(aliases ?? []).map((alias) => ({
    key: `forwarding:${alias.id}`,
    label: alias.catch_all ? t({ defaultMessage: 'All other addresses' }) : `${alias.local_part}@`,
    href: forwardingHref(alias),
    icon: RedirectIcon,
    hint: t({ defaultMessage: 'To {targets}' }, { targets: alias.targets.join(', ') }),
    section: t({ defaultMessage: 'Forwarding' }),
    isCurrent: (route) => on(route, 'domains', domain, 'forwarding', alias.address),
  }))
  return [...pages, ...boxes, ...forwarding]
}

// ---- data, shared with the pages through the same keys ----

export function useMailDomains() {
  return useQuery({ queryKey: mailKeys.domains, queryFn: listMailDomains, refetchOnWindowFocus: true })
}

// The mailboxes and forwarding of the domain whose column is open; nothing while none is.
export function useFamilyEntries(domain: string | null) {
  const mailboxes = useQuery({
    queryKey: mailKeys.mailboxes(domain ?? ''),
    queryFn: () => listMailboxes(domain ?? ''),
    enabled: domain !== null,
  })
  const aliases = useQuery({
    queryKey: mailKeys.aliases(domain ?? ''),
    queryFn: () => listAliases(domain ?? ''),
    enabled: domain !== null,
  })
  return {
    mailboxes: domain !== null && mailboxes.status === 'success' ? mailboxes.data : null,
    aliases: domain !== null && aliases.status === 'success' ? aliases.data : null,
  }
}

export function useDomainCount(): number | null {
  const domains = useQuery({ queryKey: mailKeys.domains, queryFn: listMailDomains })
  return domains.status === 'success' ? domains.data.length : null
}

export function useOrganisationCount(): number | null {
  const organisations = useQuery({ queryKey: mailKeys.organisations, queryFn: listOrganisations })
  return organisations.status === 'success' ? organisations.data.length : null
}

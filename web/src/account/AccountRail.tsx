import {
  Menu,
  MenuContent,
  MenuGroup,
  MenuGroupLabel,
  MenuItem,
  MenuItemIcon,
  MenuItemIndicator,
  MenuRadioGroup,
  MenuRadioItem,
  MenuSeparator,
  MenuTrigger,
} from '@ui-sdk/react/menu'
import type { MouseEvent, ReactNode } from 'react'
import { BrandMark } from '../app/Brand.tsx'
import { isLocale, LOCALE_LABELS, LOCALES, t, useLanguage } from '../shared/i18n/index.ts'
import { SettingsIcon, SignOutIcon } from '../shared/ui/index.ts'
import type { Me } from './api.ts'
import { CalendarIcon, ContactsIcon, InboxIcon, NotesIcon, TasksIcon } from './mail/icons.tsx'
import { navigate } from './router.ts'

// The areas of the mailbox: a dark rail at the left, as in the administration, and a bar at the bottom on
// phones. The account, the language and signing out are in the menu of the round face at its end.

export type Area = 'mail' | 'calendar' | 'contacts' | 'tasks' | 'notes' | 'account'

function areaLink(href: string) {
  return (event: MouseEvent) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(href)
  }
}

function initialsOf(me: Me): string {
  const name = me.display_name.trim() || me.address.split('@')[0]
  const words = name.replace(/[^\p{L}\p{N}]+/gu, ' ').trim().split(/\s+/)
  return (words.length > 1 ? words[0][0] + words[1][0] : name.slice(0, 2)).toUpperCase() || '?'
}

function AreaLink({ href, current, label, children }: { href: string; current: boolean; label: string; children: ReactNode }) {
  return (
    <li>
      <a href={href} className="area-link" onClick={areaLink(href)} aria-current={current ? 'page' : undefined}>
        <span className="area-face">{children}</span>
        <span className="area-label">{label}</span>
      </a>
    </li>
  )
}

export function AccountRail({ me, host, area, signingOut, onSignOut }: {
  me: Me
  host: string
  area: Area
  signingOut: boolean
  onSignOut: () => void
}) {
  const { locale, setLocale } = useLanguage()
  return (
    <nav className="account-rail" aria-label={t({ defaultMessage: 'Mailbox' })}>
      <a href="/mail" className="area-brand" onClick={areaLink('/mail')} title={host}>
        <BrandMark />
        <span className="visually-hidden">{host}</span>
      </a>
      <ul className="area-list">
        <AreaLink href="/mail" current={area === 'mail'} label={t({ defaultMessage: 'Mail' })}>
          <InboxIcon />
        </AreaLink>
        <AreaLink href="/calendar" current={area === 'calendar'} label={t({ defaultMessage: 'Calendar' })}>
          <CalendarIcon />
        </AreaLink>
        <AreaLink href="/contacts" current={area === 'contacts'} label={t({ defaultMessage: 'Contacts' })}>
          <ContactsIcon />
        </AreaLink>
        <AreaLink href="/tasks" current={area === 'tasks'} label={t({ defaultMessage: 'Tasks' })}>
          <TasksIcon />
        </AreaLink>
        <AreaLink href="/notes" current={area === 'notes'} label={t({ defaultMessage: 'Notes' })}>
          <NotesIcon />
        </AreaLink>
      </ul>
      <Menu>
        <MenuTrigger className="area-me" aria-current={area === 'account' ? 'page' : undefined}
          aria-label={t({ defaultMessage: 'Account of {address}' }, { address: me.address })}>
          <span className="area-me-face" aria-hidden="true">{initialsOf(me)}</span>
          <span className="area-label">{t({ defaultMessage: 'Account' })}</span>
        </MenuTrigger>
        <MenuContent side="right" align="end" className="area-menu">
          <MenuGroup>
            <MenuGroupLabel>{me.display_name ? `${me.display_name} <${me.address}>` : me.address}</MenuGroupLabel>
            <MenuItem render={<a href="/" onClick={areaLink('/')} />}>
              <MenuItemIcon>
                <SettingsIcon />
              </MenuItemIcon>
              {t({ defaultMessage: 'Account and settings' })}
            </MenuItem>
          </MenuGroup>
          <MenuSeparator />
          <MenuRadioGroup name="language" value={locale} onValueChange={(value) => isLocale(value) && setLocale(value)}>
            <MenuGroupLabel>{t({ defaultMessage: 'Language' })}</MenuGroupLabel>
            {LOCALES.map((l) => (
              <MenuRadioItem key={l} value={l} lang={l}>
                <MenuItemIndicator />
                {LOCALE_LABELS[l]}
              </MenuRadioItem>
            ))}
          </MenuRadioGroup>
          <MenuSeparator />
          <MenuItem onSelect={onSignOut} disabled={signingOut}>
            <MenuItemIcon>
              <SignOutIcon />
            </MenuItemIcon>
            {signingOut ? t({ defaultMessage: 'Signing out…' }) : t({ defaultMessage: 'Sign out' })}
          </MenuItem>
        </MenuContent>
      </Menu>
    </nav>
  )
}

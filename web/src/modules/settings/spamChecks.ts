import type { ServerSettings, SettingsChange } from '../../shared/settings/index.ts'
import { t } from '../../shared/i18n/index.ts'

export type ListMode = 'default' | 'own' | 'off'

export type SpamDraft = {
  mode: ListMode
  lists: string
  junkScore: number | null
  greylisting: boolean
  malwareLists: MalwareList[]
}

// The lists of known malware the server can look attachments up in.
export type MalwareList = 'cymru' | 'spamhaus'
export const MALWARE_LISTS: readonly MalwareList[] = ['cymru', 'spamhaus']

export type SpamErrors = { lists?: string; junkScore?: string }

export const MAX_LISTS = 10
export const JUNK_MIN = 1
export const JUNK_MAX = 50

// A list with a key comes back from the server as "••••.zen.dq.spamhaus.net"; sending it back keeps the key.
const HIDDEN_KEY = '••••'

export function spamDraft(settings: ServerSettings): SpamDraft {
  const mode: ListMode = settings.mail_blocklists_default
    ? 'default'
    : settings.mail_blocklists.length === 0
      ? 'off'
      : 'own'
  return {
    mode,
    lists: settings.mail_blocklists.join('\n'),
    junkScore: settings.mail_junk_score,
    greylisting: settings.mail_greylisting,
    malwareLists: MALWARE_LISTS.filter((list) => settings.mail_malware_lists.includes(list)),
  }
}

// Spamhaus' list of malware needs the Spamhaus key that the spam lists hold: saved already, or entered now.
// A hidden key ("••••.zen.dq.spamhaus.net") is one the server holds.
export function hasSpamhausKey(draft: SpamDraft): boolean {
  if (draft.mode !== 'own') return false
  return parseLists(draft.lists).some((name) => name.endsWith('.dq.spamhaus.net') && name.split('.').length > 4)
}

export function parseLists(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((name) => name.trim().toLowerCase().replace(/\.$/, ''))
    .filter(Boolean)
}

const LABEL = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/

function validName(name: string): boolean {
  const plain = name.startsWith(`${HIDDEN_KEY}.`) ? name.slice(HIDDEN_KEY.length + 1) : name
  const labels = plain.split('.')
  return plain.length <= 253 && labels.length >= 2 && labels.every((label) => LABEL.test(label))
}

export function validateSpamDraft(draft: SpamDraft): SpamErrors {
  const errors: SpamErrors = {}
  if (draft.mode === 'own') {
    const names = parseLists(draft.lists)
    const bad = names.find((name) => !validName(name))
    const twice = names.find((name, index) => names.indexOf(name) !== index && !name.startsWith(HIDDEN_KEY))
    if (names.length === 0) errors.lists = t({ defaultMessage: 'Enter at least one list, or choose not to check.' })
    else if (bad) errors.lists = t({ defaultMessage: "“{name}” isn't a list name. Enter names like zen.spamhaus.org, one per line." }, { name: bad })
    else if (twice) errors.lists = t({ defaultMessage: '{name} is in the list twice.' }, { name: twice })
    else if (names.length > MAX_LISTS) errors.lists = t({ defaultMessage: 'Use at most {count} lists.' }, { count: MAX_LISTS })
  }
  const score = draft.junkScore
  if (score === null || !Number.isFinite(score)) errors.junkScore = t({ defaultMessage: 'Enter a number.' })
  else if (score < JUNK_MIN || score > JUNK_MAX) errors.junkScore = t({ defaultMessage: 'Enter a number from {min} to {max}.' }, { min: JUNK_MIN, max: JUNK_MAX })
  return errors
}

// Only what differs from the saved settings is sent.
export function spamChange(draft: SpamDraft, settings: ServerSettings): SettingsChange {
  const saved = spamDraft(settings)
  const change: SettingsChange = {}
  if (draft.mode === 'default') {
    if (saved.mode !== 'default') change.mail_blocklists_default = true
  } else {
    const lists = draft.mode === 'off' ? [] : parseLists(draft.lists)
    const same = saved.mode === draft.mode && lists.join('\n') === parseLists(saved.lists).join('\n')
    if (!same) change.mail_blocklists = lists
  }
  if (draft.junkScore !== null && draft.junkScore !== settings.mail_junk_score) change.mail_junk_score = draft.junkScore
  if (draft.greylisting !== settings.mail_greylisting) change.mail_greylisting = draft.greylisting
  if (draft.malwareLists.join(',') !== saved.malwareLists.join(',')) change.mail_malware_lists = [...draft.malwareLists]
  return change
}

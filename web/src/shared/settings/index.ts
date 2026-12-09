import './settings.css'

export {
  getSettings,
  testRelay,
  updateSettings,
  type DetectedAddress,
  type IncomingRelay,
  type MailRelay,
  type RelayCheck,
  type RelayInput,
  type ServerSettings,
  type SettingsChange,
} from './api.ts'
export {
  isIPv6,
  lockedNote,
  normalizeAddress,
  normalizeDomain,
  validateAddress,
  validateDomain,
  validateEmail,
} from './rules.ts'
export { settingsKey, settingsQuery } from './queries.ts'
export { announceSaved, saveSettings, type SaveResult } from './save.ts'
export {
  getMailHealth,
  getMailReadiness,
  getMailService,
  healthLine,
  mailHealthKey,
  mailReadinessKey,
  mailServiceKey,
  validateMailHost,
  type HealthCheck,
  type HealthLine,
  type HealthState,
  type MailHealth,
} from './mailHealth.ts'
export { MailHealthList } from './MailHealthList.tsx'
export { keepsPassword, relayDraftErrors, relayInput, relayText, type RelayDraft, type RelayErrors } from './relay.ts'
export { RelayEditor } from './RelayEditor.tsx'

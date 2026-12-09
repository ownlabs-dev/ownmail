import { t } from '../i18n/index.ts'

// The names of OwnMail's areas. The sidebar, page titles and links in text all use these, so an area is
// called the same everywhere (rules in web/AGENTS.md). Getters, so each read is in the current language.
export const AREA = {
  get domains() {
    return t({ defaultMessage: 'Domains' })
  },
  get organisations() {
    return t({ defaultMessage: 'Organisations' })
  },
  get queue() {
    return t({ defaultMessage: 'Outgoing mail' })
  },
  get status() {
    return t({ defaultMessage: 'Server status' })
  },
  get activity() {
    return t({ defaultMessage: 'Activity' })
  },
  get settings() {
    return t({ defaultMessage: 'Settings' })
  },
  get backups() {
    return t({ defaultMessage: 'Backups' })
  },
  get admins() {
    return t({ defaultMessage: 'Administrators' })
  },
  get tokens() {
    return t({ defaultMessage: 'Access tokens' })
  },
}

// What the header buttons of the lists say. "Add …" creates something.
export const ADD = {
  get domain() {
    return t({ defaultMessage: 'Add domain' })
  },
  get mailbox() {
    return t({ defaultMessage: 'Add mailbox' })
  },
  get forwarding() {
    return t({ defaultMessage: 'Add forwarding' })
  },
  get organisation() {
    return t({ defaultMessage: 'Add organisation' })
  },
  get admin() {
    return t({ defaultMessage: 'Add administrator' })
  },
  get token() {
    return t({ defaultMessage: 'Add access token' })
  },
}

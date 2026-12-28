// A signed-in administrator. They manage the whole server (all_domains) or only the domains listed; mailbox
// owners never sign in here.
export type Admin = {
  id: string
  email: string
  created_at: string
  all_domains: boolean
  domains: string[]
  // Signs in with a code from an authenticator app after the password.
  two_factor: boolean
  // Gets a mail when something on the server needs an administrator.
  notices: boolean
  // The language of the mails the server writes to them ("" before one was saved; missing from older servers).
  language?: string
}

export type SessionInfo = {
  setup_required: boolean
  // The setup screen asks whether to send anonymous error reports (missing from older servers).
  error_reports_offered?: boolean
  // The browser keeps a sign-in only on an https:// page (missing from older servers).
  secure_cookie?: boolean
  admin: Admin | null
}

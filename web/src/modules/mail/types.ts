// Shapes of /api/mail (see internal/control/mail.go, mailboxes.go, mailsync.go and mailrecords.go).

import type { MailRelay } from '../../shared/settings/index.ts'

export type MailDomain = {
  domain: string
  active: boolean
  activated_at: string | null
  checked_at: string | null
  problem: string
  mailboxes: number
  aliases: number
  dkim_selector: string
  dkim_record: string
  // The domain's MTA-STS policy: "testing" (senders report) or "enforce" (they refuse unencrypted delivery);
  // missing from an older server.
  mta_sts?: 'testing' | 'enforce'
  // A new signature key that waits for its DNS record; null (or missing from an older server): none.
  dkim_change?: MailDomainKeyChange | null
  created_at: string
  // The group of domains whose mailboxes may share with each other; null: the domain stands alone.
  organisation: MailDomainOrganisation | null
  // The domain's mailboxes may be used from AI programs; false turns it off for all of them.
  // Older servers don't send it (allowed).
  may_use_ai?: boolean
  // The domain's own name for mail programs; null (or, from an older server, missing): they use the mail
  // server's name.
  client_host?: MailDomainClientHost | null
  // How the domain keeps a copy of all its mail; years 0: it keeps none.
  archive?: MailDomainArchive
  // The server adds each mailbox's signature to mail to outside addresses. Older servers don't send it (off).
  add_signature?: boolean
  // Mail to name+tag@ reaches name@ when that whole address isn't set up. Older servers don't send it (on).
  plus_addressing?: boolean
  // The domain's own relay for mail to other servers; null or missing: it goes out as the server's settings say.
  relay?: MailRelay | null
}

export type MailDomainArchive = { years: number; hold: boolean }

// An archived message as listed: never its content.
export type ArchiveEntry = {
  id: string
  mailbox: string
  direction: 'in' | 'out'
  sender: string
  recipients: string[]
  subject: string
  date: string
  message_id: string
  size: number
  archived: string
}

export type ArchiveResult = { entries: ArchiveEntry[]; next?: string }

export type ArchiveQuery = { text: string; after: string; before: string }

export type MailDomainKeyChange = { selector: string; record: string; started_at: string }

// How the domain's own name points to the server: "cname" to the mail server's name, "address" with the
// server's addresses.
export type ClientHostRecord = 'cname' | 'address'

export type MailDomainClientHost = {
  name: string
  record: ClientHostRecord
  // It has a valid certificate and mail programs are told to use it.
  in_use: boolean
}

export type MailDomainOrganisation = {
  id: string
  name: string
  // false: an administrator put the domain into someone else's organisation.
  own: boolean
  // The organisation's other domains this person may see.
  domains: string[]
}

export type MailOrganisation = {
  id: string
  name: string
  // The domains this person may see (for an administrator of some domains, only theirs).
  domains: string[]
  created_at: string
  // This person may rename or delete it and put domains into it: false when it also has domains they don't
  // manage. Older servers don't send it (true).
  own?: boolean
}

export type MailboxUsage = {
  used_bytes: number
  messages: number
  blocked: boolean
  blocked_reason: string
  blocked_at: string | null
  // An out-of-office reply answers mail now (never its text).
  out_of_office?: boolean
  // The person signs in to their mailbox's page with a code from an app as well. Older servers don't send it.
  two_factor?: boolean
  // It stores at least 90 % of its quota (never without one) and gets one mail about it. Older servers don't send it.
  nearly_full?: boolean
}

export type Mailbox = {
  id: string
  address: string
  domain: string
  local_part: string
  quota_bytes: number
  send_per_hour: number
  send_per_day: number
  created_at: string
  usage: MailboxUsage | null
  // The sender's name shown with the address; "" when none is set.
  display_name: string
  // Mail programs can sign in only with app passwords, not with the mailbox's own password.
  app_passwords_only: boolean
  // shared: nobody signs in to it; personal mailboxes of the organisation get access to it.
  // resource: a room or equipment, also without sign-in; its calendar answers invitations by itself.
  kind: MailboxKind
  // Rooms and equipment only: who may book it and how its calendar answers. Older servers don't send it.
  booking?: ResourceBooking | null
  // Shared only: mail sent for it is also kept in its Sent folder.
  keep_sent_copy: boolean
  // Mailboxes that have access to this one.
  shared_with: MailboxAccessor[]
  // Older servers don't send it.
  shared_with_groups?: MailboxGroupAccessor[]
  // Mailboxes this one has access to.
  access_to: MailboxAccess[]
  // The mailbox may be used from AI programs (only while its domain allows it too). Older servers
  // don't send it (allowed).
  may_use_ai?: boolean
  // Its mail, calendars and contacts are left out of every backup. Older servers don't send it.
  backup_excluded?: boolean
  // The switch that leaves it out of backups applies: at least one place backs up the mail.
  backup_exclusion_offered?: boolean
}

export type MailboxKind = 'personal' | 'shared' | 'resource'

// The booking rules of a room or equipment (internal/control/resources.go), with the defaults filled in.
export type ResourceBooking = {
  type: 'room' | 'equipment'
  // accept: a free time is booked at once; manual: it waits for someone with write access.
  auto: 'accept' | 'manual'
  // Empty: everyone of the organisation may book it.
  bookers: { mailbox_id: string; address: string; display_name: string }[]
  window_days: number
  max_minutes: number
  max_booked_minutes: number
  // People a room holds, for information; 0 when not given.
  capacity: number
}

// The booking rules to save; bookers are addresses.
export type BookingChange = {
  type: 'room' | 'equipment'
  auto: 'accept' | 'manual'
  bookers: string[]
  window_days: number
  max_minutes: number
  max_booked_minutes: number
  capacity: number
}

// Rights are "read", "write", "manage", "send-as", "send-on-behalf" (src/shared/sharing).
// active false: the two mailboxes are no longer in the same organisation, so the access doesn't count.
export type MailboxAccessor = {
  mailbox_id: string
  address: string
  display_name: string
  rights: string[]
  active: boolean
}

// A distribution group whose members have access to a shared mailbox, also through groups inside it.
export type MailboxGroupAccessor = {
  group_id: string
  address: string
  rights: string[]
  active: boolean
}

export type MailboxAccess = {
  mailbox_id: string
  address: string
  kind: MailboxKind
  rights: string[]
  active: boolean
}

export type NewMailbox = {
  local_part: string
  kind: MailboxKind
  // Personal only.
  password?: string
  display_name?: string
  // Shared only.
  keep_sent_copy?: boolean
}

// Out-of-office and forwarding of a mailbox, as administrators see it (internal/control/mailrules.go). Subject,
// text and address only come when they were set here (set_by); what the person set stays private.
export type MailboxOutOfOffice = {
  enabled: boolean
  // Enabled and within its dates today.
  on: boolean
  start: string
  end: string
  set_by: string
  set_at: string | null
  subject: string
  text: string
  days: number
}

export type MailboxForwarding = {
  enabled: boolean
  to: string
  keep_copy: boolean
  set_by: string
  set_at: string | null
}

export type MailboxRules = {
  out_of_office: MailboxOutOfOffice
  forwarding: MailboxForwarding
  // The person's filters were written in a mail program; saving here replaces them (replace).
  hand_written: boolean
  may_forward: boolean
}

export type AppPassword = {
  id: string
  name: string
  created_at: string
  last_used_at: string | null
  // The network of the last sign-in, like 203.0.113.0/24.
  last_used_network: string
  // A sending key: it only sends, from the person's own program, and never reads mail.
  send_only: boolean
}

// Only the answer to creating one carries the password, and only once.
export type NewAppPassword = AppPassword & { password: string }

export type MailAlias = {
  id: string
  address: string
  domain: string
  local_part: string
  catch_all: boolean
  targets: string[]
  created_at: string
  // Who may send mail to the address; the catch-all only allows "anyone".
  sender_policy: SenderPolicy
  // Under "chosen": the addresses and domains that may write to it.
  senders: string[]
  // Older servers don't send it.
  moderators?: string[]
  // Left out of the organisation's address book.
  hide_from_directory: boolean
}

export type SenderPolicy = 'anyone' | 'organisation' | 'members' | 'chosen'

// moderators: mailboxes that let through, or discard, mail the policy refuses (it waits for them instead).
export type AliasOptions = { sender_policy: SenderPolicy; senders: string[]; hide_from_directory: boolean; moderators: string[] }

export type MailClientSettings = {
  server: string
  imap_port: number
  smtp_port: number
  smtp_starttls_port: number
  user_name_is_address: boolean
  // Where calendar and contacts programs connect; missing when the server offers no calendars and contacts.
  dav_url?: string
}

export type MailListener = { name: string; address: string; listening: boolean; error: string }

export type MailStatus = {
  mail_host: string
  service_set_up: boolean
  reachable: boolean
  in_sync: boolean
  problem: string
  listeners: MailListener[]
  certificate_expires: string | null
  queue_length: number
  client: MailClientSettings
}

export type MailRecordKind =
  | 'mx'
  | 'spf'
  | 'dkim'
  | 'mta-sts'
  | 'mta-sts-txt'
  | 'tls-rpt'
  | 'dkim-next'
  | 'dkim-old'
  | 'dmarc'
  | 'srv-submissions'
  | 'srv-imaps'
  | 'autoconfig'
  | 'autodiscover'
  | 'srv-caldav'
  | 'txt-caldav'
  | 'srv-carddav'
  | 'txt-carddav'
  | 'mail-host-spf'
  | 'mail-host-a'
  | 'mail-host-aaaa'
export type MailRecordStatus = 'ok' | 'missing' | 'different' | 'conflict' | 'unknown'

export type MailRecord = {
  kind: MailRecordKind | string
  type: string
  name: string
  fqdn: string
  want: string
  // How long other servers may keep the value, in seconds (a suggestion).
  ttl: number
  found: string[]
  status: MailRecordStatus | string
  note: string
  // note as codes with values, worded in the chosen language (wordsText); the English note is the fallback.
  note_words?: unknown
  // Recommended only: mail works without it (lets mail programs set themselves up).
  optional?: boolean
}

// A check of the server's reverse name (only the hosting provider can set it).
export type PtrCheck = { id: string; state: string; found: string[]; expected: string[]; detail: string; detail_words?: unknown }

export type MailRecords = {
  domain: string
  mail_host: string
  records: MailRecord[]
  ptr: PtrCheck
  // Always false: the records are entered by hand at the DNS provider. apply_note says so.
  can_apply: boolean
  apply_note?: string
  // The records that are missing or different, ready to copy; empty when nothing needs to be entered.
  zone_file: string
  agent_instructions: string
}

export type LimitsChange = { quota_bytes?: number; send_per_hour?: number; send_per_day?: number }

export type MailboxChange = LimitsChange & { display_name?: string; app_passwords_only?: boolean }

// Import and export of a mailbox (internal/mail/config/api.go, internal/control/mailtransfer.go).

export type ImportState =
  | 'uploading'
  | 'checking'
  | 'ready'
  | 'waiting'
  | 'running'
  | 'paused'
  | 'done'
  | 'failed'
  | 'cancelled'
  | 'interrupted'

export type ImportNote = 'junk' | 'trash' | 'starred' | 'important' | 'all-mail' | 'too-many'

export type ImportFolder = {
  remote: string
  local: string
  special_use?: string
  messages: number
  bytes: number
  selected: boolean
  note?: ImportNote | string
}

export type ImportCheck = {
  folders: ImportFolder[]
  messages: number
  bytes: number
  quota_bytes: number
  used_bytes: number
  // -1: no limit.
  quota_left: number
  skipped_entries?: number
  // The file is a "Download all mail" file made here.
  own_export?: boolean
}

export type ImportChoices = { folders?: string[]; include_junk?: boolean; include_trash?: boolean }

export type ImportFolderProgress = {
  remote: string
  local: string
  copied: number
  skipped: number
  failed: number
  done?: boolean
}

export type ImportFailure = { folder: string; date?: string; subject?: string; reason: string }

export type MailImport = {
  id: string
  address: string
  kind: 'imap' | 'file'
  state: ImportState | string
  error?: string
  host?: string
  port?: number
  username?: string
  file_name?: string
  file_size?: number
  received?: number
  check?: ImportCheck
  choices: ImportChoices
  folders: ImportFolderProgress[] | null
  messages: number
  copied: number
  skipped: number
  failed: number
  bytes: number
  created: string
  started?: string
  finished?: string
  failures?: ImportFailure[]
}

export type ImportSource = { host: string; port: number; username: string; password: string }

// ---- restore from a backup (internal/control) ----

export interface MailboxBackup {
  target: string
  target_name: string
  snapshot: string
  time: string
  // The backup was made by another server (a place with backups from another server): its mailbox of the same address is restored.
  other_server?: boolean
}

export interface MailboxBackups {
  backups: MailboxBackup[]
  unavailable: { target: string; target_name: string; error: string }[]
}

export type RestoreState = 'fetching' | 'handover' | 'importing' | 'done' | 'failed' | 'cancelled'

export interface MailRestore {
  id: string
  address: string
  state: RestoreState
  target: string
  target_name: string
  snapshot: string
  snapshot_time: string
  folder: string
  fetched: number
  fetched_bytes: number
  size: number
  sent: number
  messages: number
  copied: number
  skipped: number
  failed: number
  left_out: number
  renamed: number
  no_index: boolean
  error: string
  started_by: string
  started_at: string
  finished_at: string | null
}

// What other mail servers reported about delivering encrypted to a domain, summed up over `days`.
export type MailTLSFailure = {
  result: string
  mx: string
  count: number
  orgs: string[]
}

// The domain's last deliverability check: a test message to a checking service and its answer.
export type MailDeliverabilityState = 'none' | 'waiting' | 'answered' | 'no_answer'

export type MailCheckResult = { name: string; result: string; state: 'ok' | 'warning' | 'error' | 'unknown' | string }

export type MailDeliverability = {
  domain: string
  service: string
  state: MailDeliverabilityState | string
  sender?: string
  sent_to?: string
  started?: string
  answered?: string
  results: MailCheckResult[]
  text?: string
}

export type MailTLSReports = {
  days: number
  reports: number
  orgs: string[]
  success: number
  failure: number
  failures: MailTLSFailure[]
  last?: string
}

// Mail the server refused or put in Junk (never its content). movable: in Junk and can be moved to the inbox.
export type FilteredEntry = {
  id: string
  at: string
  domain: string
  recipient: string
  sender: string
  from: string
  subject: string
  // held: a dangerous message from a relay, kept by the server in no mailbox until it is released or deleted.
  outcome: 'refused' | 'junk' | 'held'
  reasons: string
  // When it was moved to the inbox (junk) or released into Junk (held).
  moved?: string
  movable: boolean
  releasable: boolean
}

export type FilteredResult = { entries: FilteredEntry[] | null; next?: string }

// How many spam and wanted messages a mailbox's filter learned from.
export type LearnedCounts = { spam: number; ham: number }

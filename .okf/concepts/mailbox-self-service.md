---
type: Core Concept
title: Mailbox self-service, app passwords and AI access
description: Mailbox owners never use the admin API; the mail service authenticates them itself for their account, DAV and MCP, and reports their changes back as events.
tags: [mail, self-service, app-passwords, mcp, oauth]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-08T02:00:00Z }
sources:
  - id: actor-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/actor.go
    title: internal/control/actor.go
  - id: account-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/account/account.go
    title: internal/mail/account/account.go
  - id: docs-groupware
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Groupware.md
    title: docs/Groupware.md (mailbox accounts, AI programs)
  - id: docs-usage
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Usage.md
    title: docs/Usage.md (app passwords, AI programs)
  - id: web-account
    resource: https://github.com/ownlabs-dev/ownmail/tree/main/web/src/account
    title: web/src/account (the mailbox area)
  - id: sendapi
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/sendapi/sendapi.go
    title: internal/mail/sendapi/sendapi.go (the sending endpoint)
  - id: signin-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/signin/signin.go
    title: internal/mail/signin/signin.go (which credentials count where)
  - id: issue-170
    resource: https://github.com/ownlabs-dev/ownmail/issues/170
    title: "Issue #170: send mail from your own programs over HTTPS (sending keys)"
  - id: connect-screen
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/src/account/ConnectScreen.tsx
    title: web/src/account/ConnectScreen.tsx
  - id: mailai
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mailai.go
    title: internal/control/mailai.go
  - id: account-twofactor
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/account/twofactor.go
    title: internal/mail/account/twofactor.go (two-factor sign-in of mailboxes)
  - id: control-mailtwofactor
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mailtwofactor.go
    title: internal/control/mailtwofactor.go (an admin turns it off)
  - id: issue-16
    resource: https://github.com/ownlabs-dev/ownmail/issues/16
    title: "Issue #16: two-factor sign-in"
---

# Two kinds of people

Admins use the administration (`/admin/` in the browser, `/api/`). Mailbox owners
never act through it; they sign in to their own mailbox through the mail
service.[^actor-go]

# The mailbox's own account

`/account/api/` is the mail service's self-service API: the mailbox signs
in with its address and **main** password (never an app password) and
manages its password, display name, app passwords, the
app-passwords-only switch, delegation and connected AI programs. Sessions
are kept by sesam in `mail.db` (the mailbox is the sesam user named by its
storage id; 30 minutes idle, 12 hours at most, 20 per mailbox) and end as
soon as the mailbox is gone or its address or password changed
(`account_signins`). The mail service checks the password itself, against
the pushed configuration. Sessions from before sesam ended once. See
[Sign-in with sesam](/decisions/sesam-sign-in.md).[^account-go]

Changes are applied by the mail service at once and reported to the control
plane as **events** carrying hashes and MACs, never a password. The control
plane stores them, so the next push keeps them; an admin's later change to
the same field wins (`Admin…At` per field).[^account-go] [^docs-groupware]

In the browser this is the mailbox area at `https://<mail host>/`
(`web/src/account/`), which talks to `/account/api/` and, for the webmail
at `/mail`, to `/jmap/` with the same session. Contacts (`/contacts`) are
changed through `/account/api/contacts…`, which rewrites only the fields
the page shows and keeps the rest of each vCard. The calendar (`/calendar`) reads
`/account/api/calendar…` and writes through `/dav/` with the same session
(`dav.Options.Authenticate`), so invitations and bookings run as for
calendar programs; it lists the calendars as the calendar tree does
(own, shared with the mailbox, and those of shared mailboxes with a grant,
with that grant's rights). Calendars and address books can be shared with
people and with forwarding addresses of the organisation; a forwarding
address reaches everyone it delivers to and follows them (#155). Invitations in messages are read through
`/account/api/calendar/invitation` and answered the same way, through
`/dav/`. Tasks (`/tasks`) read `/account/api/tasks` and write through
`/dav/` the same way; notes (`/notes`) are messages in the folder `Notes`
written through JMAP. See [Web paths](/decisions/web-paths-admin-and-mailbox.md).[^web-account] [^docs-usage]

# Two-factor sign-in

The mailbox can turn on two-factor sign-in for this area (issue #16), with
sesam's `twofactor` plugin as for admins: after the password, a code from
an authenticator app or one of ten backup codes. `POST /account/api/session`
then answers `202` with `code: two_factor_required` and keeps the waiting
sign-in in the cookie `__Host-ownmail_mailbox_pending` (5 minutes);
`POST /account/api/session/two-factor` with `{code}` finishes it. Setting
up, turning on and off and new backup codes are under
`/account/api/two-factor`; the page is `/two-factor` in the mailbox
area.[^account-twofactor] [^issue-16]

* **Only the browser sign-in.** IMAP, SMTP, DAV and the mailbox MCP keep
  signing in with the password or app passwords, without a code. The
  consent page of AI programs connected by address needs a session of this
  area, so it asks for the code as well.
* **Its own key.** The app keys are sealed with the mail service's own key,
  `<data>/mail/secret.key` (made on the first start, in the backup part
  `mail`), under the plugin's name `twofactor:<sesam user id>`. The mail
  service never gets `<data>/secret.key`; a key pushed through the
  configuration would arrive only after the start, while sesam needs its
  plugins when the handler is made. The tables are sesam's
  `auth_twofactor_*` in `mail.db`; `account_prefs.two_factor_on_at` says
  when it was turned on.
* **An admin turns it off** (lost phone and backup codes) with
  `TurnOffMailboxTwoFactor` (`POST /api/mail/mailboxes/{id}/two-factor/off`,
  a password session only, admins of the mailbox's domain too). The time is
  stored (`mailboxes.admin_two_factor_off_at`) and pushed as
  `config.Mailbox.TwoFactorOffAt`; two-factor sign-in turned on at or
  before it is reset before the mailbox's next sign-in, like the other
  `…SetAt` fields. The mail service reports whether it is on in its status
  (`MailboxStatus.TwoFactor`, shown as `usage.two_factor`), and the events
  `mailbox.two-factor-on`, `mailbox.two-factor-off` and
  `mailbox.backup-codes` go to the activity log.[^control-mailtwofactor]

# App passwords

Created by an admin (`POST /api/mail/mailboxes/{id}/app-passwords`) or the
mailbox itself, shown once, stored only as a MAC keyed with the sealed app
password key. With app-passwords-only, mail programs must use them.[^docs-usage] [^docs-groupware]

## Sending keys

A sending key is an app password with `SendOnly` (`config.AppPassword`,
store column `send_only`), made with the same two calls plus
`send_only: true`. It exists so a person's own program (a web shop, a
form, a script) can send without holding a credential that reads the
mailbox.[^issue-170]

- **Where it counts** (`signin`): `CheckSend` (SMTP submission) takes
  the main password, app passwords and sending keys; `Check` (IMAP, JMAP,
  DAV, ManageSieve) and `CheckToken` (the mailbox's MCP) fail a sending
  key like a wrong password; `CheckSendingKey` (the sending endpoint)
  takes sending keys only.[^signin-go]
- **Fail closed:** its MAC has its own label, `"ownmail sending key\x00"`
  instead of `"ownpanel app password\x00"`, so a copy that lost the flag
  on its way through events, the store and the pushed configuration never
  checks, rather than becoming a key that reads mail. The label is stored
  data and frozen.
- **Sending endpoint** (`internal/mail/sendapi`, mounted at `/send/` on the
  mail host): `POST /send/emails` in the shape of Resend's API, so its
  libraries work with `https://<mail host>/send` as base address. Messages
  go through `client.Send` and the submission pipeline (send-as, limits,
  the stolen-password block, DKIM) with `NoSentCopy`; unknown fields,
  header fields and attachments by URL are refused; requests are limited
  per key and per mailbox.[^sendapi]
- **Why careful:** the program's mail leaves from the server's one address
  and domains, so bulk or unwanted mail hurts everyone's delivery. The
  form that makes a key and `docs/Usage.md` say so; it is meant for mail
  people expect, not newsletters.[^docs-usage]
- Activity: `mail.mailbox.sending-key-create` (by an admin) and
  `mail.mailbox.sending-key-created` (by the mailbox itself).

# AI access

MCP per mailbox at `https://<mail host>/mcp` (`internal/mail/mcpd`) with its
own OAuth 2.1 server (`internal/mail/oauth`); rights read, organise, send
inside the organisation, send to anyone. Turning an out-of-office reply on
through `set_out_of_office` needs send to anyone as well as organise, since
the reply answers every sender with text the program chose; turning it off
needs only organise. An app password works as a bearer
token. Grants are bound to the password hash and end on a password change,
a conversion to shared or deletion. Admins switch AI access per mailbox or
per domain (`may-use-ai`).[^mailai] [^docs-groupware]

Connecting by address (OAuth) sends the browser to `/?connect=<request>`;
the mailbox area shows its connect page there, where the person signs in
and chooses the rights (`web/src/account/ConnectScreen.tsx`).[^connect-screen] [^docs-groupware]

[^actor-go]: internal/control/actor.go
[^account-go]: internal/mail/account/account.go
[^docs-groupware]: docs/Groupware.md (mailbox accounts, AI programs)
[^docs-usage]: docs/Usage.md (app passwords, AI programs)
[^mailai]: internal/control/mailai.go
[^web-account]: web/src/account (the mailbox area)
[^connect-screen]: web/src/account/ConnectScreen.tsx
[^account-twofactor]: internal/mail/account/twofactor.go (two-factor sign-in of mailboxes)
[^control-mailtwofactor]: internal/control/mailtwofactor.go (an admin turns it off)
[^issue-16]: "Issue #16: two-factor sign-in"
[^sendapi]: internal/mail/sendapi/sendapi.go (the sending endpoint)
[^signin-go]: internal/mail/signin/signin.go (which credentials count where)
[^issue-170]: Issue #170 (sending keys)

---
type: Subsystem
title: JMAP
description: internal/mail/jmap serves JMAP (core, mail, submission, vacation response, contacts, calendars, push over EventSource) on the mail service's storage, with change counters in mail.db so changes from every protocol are seen; the basis of the webmail.
resource: https://github.com/ownlabs-dev/ownmail/tree/main/internal/mail/jmap
tags: [mail, jmap, protocol, webmail]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: jmap-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/jmap/jmap.go
    title: internal/mail/jmap/jmap.go
  - id: mailstate-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/storage/mailstate.go
    title: internal/mail/storage/mailstate.go
  - id: docs-groupware
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Groupware.md
    title: docs/Groupware.md
  - id: issue-35
    resource: https://github.com/ownlabs-dev/ownmail/issues/35
    title: "Issue #35: JMAP"
  - id: calendars-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/jmap/calendars.go
    title: internal/mail/jmap/calendars.go
  - id: jscalendar-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/jmap/jscalendar.go
    title: internal/mail/jmap/jscalendar.go
  - id: dav-calendars-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/dav/calendars.go
    title: internal/mail/dav/calendars.go
  - id: issue-147
    resource: https://github.com/ownlabs-dev/ownmail/issues/147
    title: "Issue #147: Calendars over JMAP"
---

# What it is

The mail service's JMAP endpoint at `/jmap/` (session at
`/.well-known/jmap`), mounted in the mail service's web handler next to
DAV and MCP. It serves RFC 8620 (core, push over EventSource) and
RFC 8621 (mail, submission, vacation response), RFC 9610 (contacts:
AddressBook and ContactCard on the CardDAV address books, vCards mapped
to JSContact in `jscontact.go`, keeping the vCard lines it doesn't map)
and JMAP for Calendars (Calendar, CalendarEvent and ParticipantIdentity on
the CalDAV calendars, iCalendar mapped to JSCalendar in `jscalendar.go`).
It is the basis of the webmail (#13) and of apps.[^jmap-go] [^issue-35]

# How it fits

* **No layer of its own over mail.** It works on `internal/mail/storage`
  directly (folders are Mailboxes, messages Emails, conversations
  Threads) and uses `internal/mail/client` only where that package
  already decides something: building messages (`client.Compose`, so the
  server writes every header field, as for the MCP endpoint), the
  identities a mailbox may send as, the out-of-office reply.
* **Accounts** are the mailboxes reachable as in IMAP (own, and grants
  with read); ids are storage ids. Rights are read from the directory on
  every request; a read-only shared mailbox allows the reader's own
  `$seen` only.
* **Ids** are row ids of `mail.db` with a prefix (`e` messages, `f`
  folders, `m` message blobs, `u` uploads), so moving a message keeps its
  id. One Email is in one Mailbox.
* **Sending** runs `submission.Pipeline.Send` with the stored message,
  `Bcc` removed, after checking that `From` is the identity's address.

* **The webmail** (`/mail`, #13) signs in with the mailbox area's
  session: `Options.Authenticate` is `account.Handler.Grant` (same rules as
  the area's own requests), and `Options.SessionCookie` keeps browsers
  from a password prompt. `/jmap/view/<account>/<email>` shows a message
  as a page of its own under `Content-Security-Policy: sandbox …` (no
  scripts, own origin, pictures only `data:` unless `?images=1`).

# Change counters (mail.db)

JMAP's states need "what changed since". `storage` keeps, per mailbox, a
counter `modseq` on the `mailboxes` row; every write that changes messages
or folders raises it once and stamps `modseq` (and `created_seq` for new
rows) on what it changed. Deletions leave a row in `mail_gone` with the
counter, pruned after 60 days (`gone_floor` remembers the oldest counter
still answerable). The stamps are collected in `changes` during a write
and applied in the same transaction (`applyStamps`), so SMTP, IMAP,
filters, imports and the MCP endpoint are counted without knowing about
JMAP. After a restore the mailboxes get a new `epoch`, which is part of
every state string, so programs start over.[^mailstate-go]

Messages also keep header columns (`hdr_id`, `thread`, `subject`,
`from_hdr`, `to_hdr`, `sent_at`, `parsed`), read when they are stored;
messages from before are filled in by `FillHeaders` in the background at
start. `thread` is found through `References`/`In-Reply-To` within the
mailbox.

# Contacts

Address books are the account mailbox's own DAV collections of kind
address book; writing follows the mail grant (write). The cards' state is
the DAV epoch and each address book's change counter
(`c<epoch>.<collection>:<seq>…`); `ContactCard/changes` reads
`storage.DAVObjectChanges`, which needs `created_seq` on DAV objects (to
tell created from updated) and `object_id` on DAV deletions (to name what
was destroyed). Both fields came with #140; deletions from before have no
id, so a state from before them gets `cannotCalculateChanges`. DAV writes
now emit `storage.DAVChanged`, which push turns into AddressBook and
ContactCard states of their own.[^jmap-go]

# Calendars

Calendars over JMAP (#147) were started when `draft-ietf-jmap-calendars`
was approved and waiting for its RFC number: the capability names were
fixed then.[^issue-147] They have no layer of their own over CalDAV:
`Options.Calendars` is the DAV handler (`dav/calendars.go`), which gives
the calendars a CalDAV program of the signed-in mailbox would see
(`CalendarViews`: in the own account its calendars and the shares it
received, in a shared mailbox's account that mailbox's with the holder's
rights; other accounts have none) and stores and deletes events through
the same code as PUT and DELETE (`storeObject`, `removeObject`), so
`sendSchedulingMessages` runs the implicit scheduling of G5a/G5b
unchanged, rate limits, room bookings and copies inside the organisation
included.[^dav-calendars-go]

`jscalendar.go` reads an object into one Event (overrides as patches of
the master, EXDATE and RDATE as overrides) and writes back only the
iCalendar lines of the JSCalendar properties that changed, comparing the
Event before and after: unchanged parts keep their lines byte for byte
(Outlook's zone names, the server's `SCHEDULE-STATUS`), lines it doesn't
map are never touched, and parameters of an attendee stay on the line of
the same address. Ids of participants, locations, links and alerts are
kept as `X-JMAP-ID` parameters (`UID` in a VALARM), else derived from the
content. A zone given as an IANA name gets a `VTIMEZONE` built from Go's
zone data (`davobj.Timezone`); a zone only approximated reads as UTC.
Occurrences have ids of their own (`v<object>_<start>`), never in
`/changes`; changing or destroying one writes the series' override.
Event ids are DAV object ids, so moving an event to another calendar gives
it a new id, as for contacts.[^jscalendar-go] [^calendars-go]

JMAP's per-user properties (alerts, keywords, colour, busy status) are
stored in the shared object, and sharing, principals, availability and
notifications are not offered.

# Limits worth knowing

Requests 10 MB, 32 calls, 500 objects per get/set; uploads up to the mail
size limit (at most 50 MB), an hour, 100 or 200 MB per mailbox; text
search uses the full-text index (`search.db`, #38) and reads only
messages not indexed yet, at most 512 MB or 20 s per query; EventSource connections last 30 minutes, 8 per mailbox. Downloads
are always `attachment` with `Content-Security-Policy: sandbox`, because
the webmail will run on the same origin.[^docs-groupware]

[^jmap-go]: internal/mail/jmap/jmap.go
[^mailstate-go]: internal/mail/storage/mailstate.go
[^docs-groupware]: docs/Groupware.md
[^issue-35]: "Issue #35: JMAP"
[^calendars-go]: internal/mail/jmap/calendars.go
[^jscalendar-go]: internal/mail/jmap/jscalendar.go
[^dav-calendars-go]: internal/mail/dav/calendars.go
[^issue-147]: "Issue #147: Calendars over JMAP"

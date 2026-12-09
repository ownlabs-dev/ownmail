---
type: Subsystem
title: Mail service and groupware
description: OwnMail's own mail server for receiving, sending, filtering and sharing mail plus calendars, contacts, scheduling and MCP per mailbox, configured by the control plane over the admin socket.
resource: https://github.com/ownlabs-dev/ownmail/tree/main/internal/mail
tags: [mail, groupware, caldav, sieve, mcp, scheduling]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: queue-relay
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/queue/relay.go
    title: internal/mail/queue/relay.go (relayFor, a relay per domain)
  - id: config-api
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/config/api.go
    title: internal/mail/config/api.go
  - id: serve-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/cmd/ownmail/serve.go
    title: cmd/ownmail/serve.go
  - id: docs-arch
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Architecture.md
    title: docs/Architecture.md
  - id: traffic-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/storage/traffic.go
    title: internal/mail/storage/traffic.go
  - id: docs-groupware
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Groupware.md
    title: docs/Groupware.md
  - id: listener-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/smtpd/listener.go
    title: internal/mail/smtpd/listener.go
  - id: imapd-server
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/imapd/server.go
    title: internal/mail/imapd/server.go
  - id: commit-move
    resource: https://github.com/ownlabs-dev/ownmail/commit/6bba17a
    title: "Commit 6bba17a: the mail service moves into this repository"
  - id: signin-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/signin/signin.go
    title: internal/mail/signin/signin.go
  - id: greylist-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/storage/greylist.go
    title: internal/mail/storage/greylist.go
  - id: queue-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/queue/queue.go
    title: internal/mail/queue/queue.go
  - id: forward-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/deliver/forward.go
    title: internal/mail/deliver/forward.go
  - id: mcpauth-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/storage/mcpauth.go
    title: internal/mail/storage/mcpauth.go
  - id: smtpd-session
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/smtpd/session.go
    title: internal/mail/smtpd/session.go
  - id: dkim-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/auth/dkim.go
    title: internal/mail/auth/dkim.go
  - id: quotawarn-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/server/quotawarn.go
    title: internal/mail/server/quotawarn.go
  - id: attach-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/filter/attach.go
    title: internal/mail/filter/attach.go
  - id: malware-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/filter/malware.go
    title: internal/mail/filter/malware.go
  - id: filter-client
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/filter/client.go
    title: internal/mail/filter/client.go
---

# Boundary

The mail service (`internal/mail/server`) keeps its own `mail.db` and
message files in `<data>/mail` and gets **all** its configuration from the
control plane over the admin socket `<data>/run/admin.sock` (directory
0700), whose contract is `internal/mail/config`: `/load`, `/status`,
`/events`, `/mailboxes/{id}/unblock`, `DELETE /mailboxes/{id}`,
`/checks/outbound`, `/send`, `/traffic`.[^config-api] `/status` also
reports the free disk space and the minimum below which mail is refused;
`/send` takes a sender in a mail domain or at the mail host's name (the
[mails to administrators](/concepts/notifications.md) come from
`no-reply@<mail host>`).

Before the move it ran as its own process and user; in OwnMail it runs inside
`ownmail serve`, and its web handler (account API, DAV, MCP, OAuth) is
mounted in process instead of on a separate socket. The admin socket stays
the only way the control plane changes it.[^serve-go] [^commit-move]

# What it does

| Area | Summary |
|------|---------|
| Receiving | SMTP 25; SPF/DKIM/DMARC with `Authentication-Results`, DNS blocklists for IPv4 and IPv6 clients (`filter.Blocklists`, nibble-reversed names for IPv6, RFC 5782), content score → Junk (also points for no reverse DNS, a reverse DNS name that does not resolve back, a HELO name that is not a full domain name, and an outside client greeting with our host name or a mail domain: `filter.ReverseDNS`, `filter.HeloScore`; never refusals), a spam filter that learns from moves into and out of Junk (per mailbox, else the server), a 30-day record of refused and Junk mail without content (`storage.RecordFiltered`, table `filtered`, #157), dangerous mail from a trusted relay held in a quarantine (`<data>/mail/quarantine/`, outcome `held`, released into Junk or deleted by admins, #180; not the moderation of groups, `ReleaseHeld`), dangerous attachments refused (`filter.ScanAttachments`, #40: by name and by content, also in zip, gzip, bzip2 and tar archives up to 3 deep; programs, old Office files with macros, disk images, shortcuts, help files, HTML smuggling, SVG with scripts, PDF `/Launch`, Office links through `mhtml:`/`ms-…:`; suspicious ones such as zip files with a password only add points), optional lists of known malware looked up by checksum over DNS (`filter.KnownMalware`: Team Cymru, Spamhaus HBL; `config.Filter.MalwareLists`, off by default), optional greylisting |
| Sending | submission 587/465; sender must be an own address or alias; the mailbox's signature added to mail to outside addresses when its domain asks for it (`AddSignature`, #163); the same attachment rules and lists of known malware as for receiving (`transaction.checkAttachments`, refusals only, also between our mailboxes); DKIM; on-disk queue with retries and bounces (one DSN per message for the failures of a round, `Arrival-Date` the time it was queued, #177); at most 2 deliveries per recipient domain at once, and a domain none of whose servers could be connected to is remembered for 5 minutes, other mail to it put off without connecting and without counting an attempt (`queue/domains.go`, in memory); `BODY=8BITMIME` when offered (go-smtp), no conversion; listed, retried and removed by administrators over the admin socket with the queue id in every log line ([The outgoing queue](/concepts/outgoing-queue.md), #176); per-mailbox limits; IPv4 only unless `-ipv6-outbound`; optionally all mail to other servers through one relay (`config.Relay`, #19: TLS with a checked certificate, port 465 from the start or STARTTLS required, PLAIN sign-in; its failures are temporary), and per domain through a relay of its own (`config.Domain.Relay`, #179), chosen by the sender's domain (`queue.relayFor`: `directory.SenderDomain`, the mailbox's domain else the envelope sender's when configured, the same the outgoing queue reports); SRS-forwarded mail and the null sender use the server-wide setting. Incoming mail may come through trusted relays instead (`config.IncomingRelays`, #180, see [Receiving through a relay](/concepts/incoming-relays.md)) |
| Reading | IMAP 993 with shared folders at `Shared/<address>` and per-reader read state |
| Filters | own Sieve interpreter and ManageSieve (4190), out-of-office, forwarding with SRS; see [Own Sieve interpreter](/decisions/own-sieve-interpreter.md) |
| Sharing | personal, shared and resource mailboxes; rights read, write, manage, send-as, send-on-behalf; distribution groups |
| Self-service | `/account/api/`, see [Mailbox self-service](/concepts/mailbox-self-service.md) |
| Calendars, contacts | CalDAV/CardDAV at `/dav/` with sync-collection, per-organisation directory, `/.well-known` discovery, sharing within the organisation |
| Scheduling | iMIP to and from outside, internal invitations through durable jobs, scheduling inbox, free/busy within the organisation |
| Rooms | mailbox kind `resource` with a booking policy |
| AI programs | MCP per mailbox at `/mcp` with its own OAuth server |
| JMAP | `/jmap/` and `/.well-known/jmap`, see [JMAP](/subsystems/jmap.md) |
| Import/export | IMAP pull, mbox/eml/zip upload, zip export; bounded against hostile servers and files |

[^docs-arch] [^docs-groupware]

# Patterns worth knowing

* **Learning from Junk** (`internal/mail/bayes`, `storage/learn.go`): `Store.Copy`/`Move` are where every person's move passes (IMAP, JMAP, webmail, MCP), so they write learning jobs in the same transaction; the server works them off like the search index (`LearnPending`, `LearnWake`). Models live in `mail.db` (tables `learn_*`, `learned`), not in a file of their own, so backups copy them consistently; tokens are hashes, never words. Delivery judges each mailbox on its own (`smtpd` `learned`, `deliver.Message.ForMailbox`), and the points scale with the Junk threshold, so certain spam reaches Junk on its own.[^docs-arch]

* Late events: the control plane records when an admin last changed a
  mailbox's password, display name, app-passwords switch or grants (one
  timestamp per field) and ignores older events, so a stale event never
  undoes a newer admin change.
* One bad record never blocks the whole push: the control plane leaves out
  or trims what the mail service would reject.
* Out-of-office and forwarding set by a delegate stay private from the
  administration.
* Mail traffic is counted per hour in memory (`Store.CountTraffic`, never
  a write per message, so a flood of refusals costs nothing) and written to
  the `traffic` table of `mail.db` every minute and on shutdown; 8 days are
  kept. Only numbers: no addresses, senders or content. Received and junk
  count once per accepted message, sent per delivered recipient, bounced
  per recipient a bounce is made for, rejected per permanent (5xx) answer
  to a recipient or message; greylisting answers are a counter of their
  own, not "turned away", since most senders retry.[^traffic-go]
* Addresses with non-ASCII characters (SMTPUTF8, IDN): normalized to A-label domains and NFC local parts at the edges, sent with SMTPUTF8 only where offered — see [Addresses with non-ASCII characters](/concepts/internationalized-addresses.md).
* Connection slots: one listener wrapper (`smtpd/listener.go`) limits
  connections per client and in total for SMTP, submission, IMAP and
  ManageSieve. A client is an IPv4 address or an IPv6 /64, so one network
  cannot take every slot with many addresses. Reads never extend how long
  a connection may hold its slot: SMTP and submission give 5 minutes to
  start each message (`MAIL`) and one hour per connection; IMAP gives 30 s
  for the TLS handshake and 2 minutes to sign in. Only the protocol code
  moves that limit (`SetLifetime`: at `MAIL`, at sign-in), never the read
  deadlines the libraries set per command, which a client sending a byte
  now and then would otherwise renew for ever.[^listener-go] [^imapd-server]
* One `From`, at most one `Sender`: port 25 refuses mail from the internet
  with a second `From` or `Sender` field (`550 5.6.0`, loopback keeps only
  the points), like submission does. A message once signed for one of our
  domains could otherwise be replayed with a forged `From` put in front:
  DKIM and DMARC pass on the signed field below, while mail programs show
  the top one. For the same reason the signer oversigns `From`,
  `Reply-To`, `Subject` and `Sender` (RFC 6376 8.15).[^smtpd-session] [^dkim-go]
* Never `250` for mail kept nowhere (#175): a full mailbox anywhere
  behind the recipients (also one alias or group member) makes the whole
  message wait with `452 4.2.2`, checked at `RCPT` and again at `DATA`
  before anything is stored; junk that no local mailbox would get (only
  outside targets, or a moderated group) is refused with `550 5.7.1`,
  since junk is neither forwarded nor held; letting a held message
  through stores it everywhere first and only then removes it, so a full
  mailbox leaves it waiting and the moderator is told
  (`smtpd.ErrHeldMailboxFull`). The trade-off of the temporary answer
  (other mailboxes may get a second copy on the retry when one fills up
  between the check and storing) is the one already taken for local
  errors.[^smtpd-session]
* Loops: more than 100 `Received` fields are refused with `554 5.4.6`
  (RFC 5321 6.3). Alias forwards carry `Delivered-To` and the alias's
  `X-Ownmail-Loop` mark like Sieve redirects (`deliver.ForwardHeader`,
  the frozen HMAC label `"ownpanel loop\x00"`), and a message with that
  mark, that `Delivered-To` or 5 marks is not forwarded again
  (`deliver.ForwardLoop`, also reading `X-Ownpanel-Loop`); with nowhere
  else to go it gets `554 5.4.6`.[^smtpd-session]
* Every write that changes messages or folders raises the mailbox's
  change counter once and stamps the rows (`mailstate.go`); paths that
  change mail record what they changed in `changes` (`changedMsgs`,
  `newMsg`, `goneMsg`, …) so JMAP sees it. A new write path must do the
  same (see [JMAP](/subsystems/jmap.md)).
* The full-text index (`storage/fulltext.go`, #38) is SQLite FTS5 in
  `<data>/mail/search.db`, deliberately outside ablage: it is derived data,
  left out of backups and made again when missing, broken, of another
  version or after a restore. One document per message file of a mailbox
  (`box`, `head`, `body`); `IndexText` follows each mailbox's rows by
  (`created_seq`, id) and remembers how far it got; `SweepText` drops
  files that are gone. Searches (IMAP `TEXT`/`BODY`, JMAP, the MCP
  search) ask it and read only the messages it has not seen
  (`TextMatch.Has`). It finds words and word beginnings, not any part of
  a word.
* Scheduling writes into other mailboxes only through jobs that re-check
  the organisation at run time.
* `Mailbox.NoSignIn()` (shared mailboxes and resources), not `Shared()`, is
  the question for sign-in, grants and per-reader read state.
* Bounded shared tables must not fail closed for everyone because of
  entries that no longer matter: a full table of sign-in (IP, address)
  pairs stops recording new pairs but the per-IP limit still
  counts;[^signin-go] a full greylist drops the oldest triplets that passed,
  and each network holds at most 5000;[^greylist-go] a full program table
  of the OAuth server evicts programs without any grant, and only the
  newest pending authorization requests (2 per network, 250 in all)
  protect theirs.[^mcpauth-go]
* Mail that outside mail makes the server send (redirects, out-of-office
  replies, alias forwards, delivery reports passed on) is limited on the
  send log keys `autosend:` and `autodomain:`, apart from `send:` and
  `domain:` of the mailbox's own sending, so it can neither refuse that
  nor count towards a block.[^forward-go]

* A mailbox at 90 % of its quota gets one mail from the mail service
  itself, straight into its inbox, remembered in `quota_warnings` until it
  has room again (below 85 %); checked once a minute and after every push
  (see [Nearly full mailboxes](/concepts/nearly-full-mailboxes.md)).[^quotawarn-go]

# History

Built in the program it came from (groupware phases G0–G5b and G7) and
moved here unchanged. Webmail (G6, #13) lives in the mailbox area at
`/mail` on top of [JMAP](/subsystems/jmap.md) (see
[Web paths](/decisions/web-paths-admin-and-mailbox.md)). [^commit-move]

[^config-api]: internal/mail/config/api.go
[^serve-go]: cmd/ownmail/serve.go
[^commit-move]: "Commit 6bba17a: the mail service moves into this repository"
[^docs-arch]: docs/Architecture.md
[^docs-groupware]: docs/Groupware.md
[^signin-go]: internal/mail/signin/signin.go
[^greylist-go]: internal/mail/storage/greylist.go
[^forward-go]: internal/mail/deliver/forward.go
[^mcpauth-go]: internal/mail/storage/mcpauth.go
[^smtpd-session]: internal/mail/smtpd/session.go
[^dkim-go]: internal/mail/auth/dkim.go
[^quotawarn-go]: internal/mail/server/quotawarn.go

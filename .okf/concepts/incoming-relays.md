---
type: Core Concept
title: Receiving through a relay
description: Trusted incoming relays (#180) receive mail for the domains and hand it on (relay only on another port, or a backup MX); their mail is judged by the client named in the relay's topmost Received field, never refused after DATA (dangerous mail is held in a quarantine, #175), and the MX, SPF and MTA-STS records follow them.
tags: [mail, smtp, dns, spam, security]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T20:00:00Z }
sources:
  - id: incomingrelay-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/incomingrelay.go
    title: internal/control/incomingrelay.go (setting, permissions, wanted MX)
  - id: relayed-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/smtpd/relayed.go
    title: internal/mail/smtpd/relayed.go (Received parser, judging the client)
  - id: quarantine-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/storage/quarantine.go
    title: internal/mail/storage/quarantine.go (the quarantine for dangerous mail from a relay)
  - id: filtered-control
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/filtered.go
    title: internal/control/filtered.go (who may release or delete held mail)
  - id: config-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/config/config.go
    title: internal/mail/config/config.go (IncomingRelay, ParseRelayNetwork)
  - id: issue-180
    resource: https://github.com/ownlabs-dev/ownmail/issues/180
    title: "Issue #180: receive mail through a relay"
  - id: docs-usage
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Usage.md
    title: docs/Usage.md, Receiving through a relay
---

# What it is

For servers whose incoming port 25 cannot be reached (home connections,
hosts that block it, poor address reputation) or that want a backup MX,
another server receives mail for the domains and hands it on. Server admins
name each relay in the settings (`mail_incoming_relays`, JSON in the
settings table, no schema change): a name, the networks it connects from,
optionally its MX hosts and whether it is only a backup. The mail service
gets the names and networks only (`config.IncomingRelay`); the directory
precomputes the prefixes (`Directory.IncomingRelay`).

An incoming relay never sends mail for this server; that is the outgoing
relay (#19, `internal/control/relay.go`).

# Trust and permissions

- Only a person signed in with a password may change the relays
  (`needPerson` in `updateIncomingRelays`): a trusted relay decides which
  sender OwnMail believes. Access tokens and MCP read them.
- Networks wider than /16 (IPv4) or /32 (IPv6) are refused on both sides
  (`config.ParseRelayNetwork`, also in `Config.Validate`): anyone inside
  could claim any sender.

# How mail from a relay is judged (smtpd)

- A connection whose address is in a relay's networks is a relay session
  (`session.relay`). The port for relays (`-smtp-relay`, off by default,
  `smtpd.Options.RelayOnly`) refuses every other address before any SMTP
  (`relayRefusal`) and requires STARTTLS; port 25 treats relay addresses
  the same way (backup MX).
- The relay is not counted in the per-client connection limit (it carries
  many senders); greylisting is skipped (the relay retries anyway).
- At DATA, `relayedClient` reads the client's address and HELO from the
  topmost `Received` field, passing over the relay's own hops (loopback,
  or another trusted relay address, at most 5). Fields below are never
  read: they may be forged. XCLIENT is not supported. The parser knows the
  Postfix, Sendmail, Exim, qmail, Microsoft, Gmail and OwnMail formats; an
  address in brackets inside the comment wins over an address literal used
  as HELO.
- That address and HELO feed SPF, the blocklists, the reverse name
  (`filter.ReverseDNS`) and the score, also the HELO points
  (`session.scoredHelo`: the HELO the relay names, never the relay's own;
  none when it names none); the per-message state (`ip`, `helo`, `spf`,
  `bl`, `rdns` and their `…Done` flags) is reset in `Reset` and
  `judgeRelayedClient` (each message has its own client). If the field cannot be read, the relay's own address is
  judged and a warning is logged.
- No backscatter: refusals that would come at DATA (DMARC reject, a forged
  own domain, unreadable or several From fields, a listed client) become
  Junk with the reason `relay-refused` while every point is still counted
  (`check`'s `soft`). Dangerous attachments and known malware are held in
  the quarantine instead (see below; `relayedRefusal` returns `errHeld`,
  `session.quarantine`). Temporary errors stay temporary. Unknown
  recipients are still refused at RCPT. Direct connections still refuse
  such mail at DATA: their sender learns about it.
- Refusals that stay refusals through a relay (they come after
  `relayedRefusal`, or before `judgeRelayedClient`): more than
  `maxReceived` `Received` fields (`errTooManyHops`) and a message every
  forwarding address here would stop as a loop (`errLoop`), both
  `554 5.4.6`; junk, also junk because of `relay-refused`, that no mailbox
  here would keep, e.g. only forwarding addresses or moderated groups
  (`errJunkNowhere`, `550 5.7.1`): Junk is neither forwarded nor put before
  moderators, so accepting it would lose it, which "never accept mail kept
  nowhere" (#175) forbids; a bounce to a possibly forged sender is the
  lesser evil. A group refusing its sender at DATA (`errGroupDenied`,
  `550 5.7.1`, the sender not exactly authenticated) stays a refusal too.
  A full mailbox stays `452 4.2.2`, so the relay retries.
- Loopback exemptions (`session.local`) never apply to relayed mail.
- The trace field OwnMail adds names the relay that connected, not the
  client.

# The quarantine (#180)

Dropping dangerous mail from a relay meant nobody learned that a real
message was lost. It is kept instead, in no mailbox
(`storage.Store.Quarantine`):

- **Where.** The message as a mailbox would store it (our trace,
  `Authentication-Results`, score header, original header and body) is one
  file below `<data>/mail/quarantine/`, opened and removed only through an
  `os.Root`. Each mailbox recipient gets an entry in the record of filtered
  mail (table `filtered`) with the outcome `held` and the file's name in
  the new column `held` (indexed); the entry has recipient, sender,
  subject, time and why, as other entries. The file goes once no entry
  names it. Forwarding addresses and moderated groups can't get it later:
  they are recorded as refused. Without a mailbox recipient the message
  is refused at DATA with the attachment's or malware's `554 5.7.1`, as
  from a direct connection: mail from a relay is never answered `250` to
  be kept nowhere.
- **Bounds.** The message size limit of SMTP applies; at most 1,000 held
  messages per domain (`maxHeldPerDomain`); beyond that the answer is
  `452 4.3.1` (`errQuarantineFull`, logged at Info), so the relay retries
  once the sweep or an administrator made room. Failing to write it is a
  temporary answer too.
- **Release and delete.** Admin socket `POST /filtered/release` and
  `POST /filtered/delete`; control `ReleaseQuarantined` and `DeleteQuarantined`
  (API `POST …/filtered/{id}/release`, `DELETE …/filtered/{id}`) with the
  rules of filtered mail: the domain must be visible to the admin, a
  password session (`needSession`) and `needMailWrite`; access tokens
  never get there (they don't even list filtered mail); both are recorded
  in the activity log (`mail.filtered.released`, `mail.filtered.deleted`).
  The MCP has no filtered-mail tools. Release appends the file directly to
  the recipient's Junk folder (no Sieve, so no rule can forward it), with
  "[Dangerous attachment]" in front of the subject in the mailbox
  person's language; the entry is claimed in one write first, so two
  admins release it once, and a full mailbox puts it back.
- **Expiry.** The hourly sweep of the record (`SweepFiltered`, 30 days)
  also removes the files no entry names (also those of a crash between
  file and entries).
- **Backups.** The directory is inside `<data>/mail`, so the part `mail`
  of a snapshot has it; leaving out single mailboxes does not leave out
  held mail. The backup format is unchanged.

# DNS records

`Service.wantedMX`: without relay MX hosts, `MX 10 <mail host>`; with a
relay that is not only a backup, its hosts at 10 and no mail host MX; backup
relays at 20 after the mail host. The MX row is right when every wanted host
is there (others are left alone, as before), so the weekly DNS notice
(`dnsProblems`) stays quiet. When the mail host is no MX, the domain's SPF
wants `a:<mail host>` instead of `mx` (`mergeSPF` knows the qualified
mechanism). The MTA-STS policy lists every wanted MX host. The mail host
keeps its own address records.

# Server status

Health check `inbound`: directly on port 25, or through the named relays
and the port they hand mail on to. Listeners turned off on purpose
(`config.ListenerDisabled`) no longer count as broken ports.

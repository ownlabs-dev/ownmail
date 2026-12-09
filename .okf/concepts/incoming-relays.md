---
type: Core Concept
title: Receiving through a relay
description: Trusted incoming relays (#180) receive mail for the domains and hand it on (relay only on another port, or a backup MX); their mail is judged by the client named in the relay's topmost Received field, never refused after DATA, and the MX, SPF and MTA-STS records follow them.
tags: [mail, smtp, dns, spam, security]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T16:30:00Z }
sources:
  - id: incomingrelay-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/incomingrelay.go
    title: internal/control/incomingrelay.go (setting, permissions, wanted MX)
  - id: relayed-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/smtpd/relayed.go
    title: internal/mail/smtpd/relayed.go (Received parser, judging the client)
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
- That address and HELO feed SPF, the blocklists, the reverse name and the
  score; the per-message state is reset in `Reset` (each message has its
  own client). If the field cannot be read, the relay's own address is
  judged and a warning is logged.
- No backscatter: refusals that would come at DATA (DMARC reject, a forged
  own domain, unreadable or several From fields, a listed client) become
  Junk with the reason `relay-refused` while every point is still counted
  (`check`'s `soft`). Dangerous attachments and known malware are dropped
  instead and recorded as refused in the filtered-mail record
  (`relayedRefusal`, `drop`). Temporary errors stay temporary. Unknown
  recipients are still refused at RCPT.
- Loopback exemptions (`session.local`) never apply to relayed mail.
- The trace field OwnMail adds names the relay that connected, not the
  client.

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

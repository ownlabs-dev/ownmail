---
type: Core Concept
title: Addresses with non-ASCII characters (SMTPUTF8)
description: Internationalized addresses are taken on port 25 and at submission with SMTPUTF8 and sent on with it; domains are kept as A-labels and UTF-8 local parts in NFC and lowercase, so both spellings of a domain are one address; without SMTPUTF8 at the next server the recipients that need it bounce with 5.6.7; own mailboxes and aliases stay ASCII.
tags: [mail, smtp, smtputf8, idn, addresses, queue]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T17:00:00Z }
sources:
  - id: config-intl
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/config/intl.go
    title: internal/mail/config/intl.go (ASCIIDomain, EnvelopeAddress, ValidIntlAddress)
  - id: directory
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/directory/directory.go
    title: internal/mail/directory/directory.go (Normalize)
  - id: smtpd-session
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/smtpd/session.go
    title: internal/mail/smtpd/session.go (checkIntl, Received)
  - id: queue-utf8
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/queue/utf8.go
    title: internal/mail/queue/utf8.go and client.go (transact)
  - id: queue-bounce
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/queue/bounce.go
    title: internal/mail/queue/bounce.go (RFC 6533 bounces)
  - id: store-validate
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/store/validate.go
    title: internal/store/validate.go (NormalizeDomain)
  - id: issue-179
    resource: https://github.com/ownlabs-dev/ownmail/issues/179
    title: "Issue #179, item 7: addresses with non-ASCII characters"
  - id: docs-arch
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Architecture.md
    title: docs/Architecture.md, Receiving and Sending
  - id: docs-usage
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Usage.md
    title: docs/Usage.md, Addresses with non-Latin letters
---

# Addresses with non-ASCII characters (SMTPUTF8)

People elsewhere may have addresses like `jörg@example.de`,
`δοκιμή@παράδειγμα.δοκιμή` or `info@bücher.de` (RFC 6530–6533). OwnMail
receives from them and sends to them; its own mailboxes, aliases and
groups keep ASCII addresses.[^issue-179]

## One form for every address

* **Domains are A-labels.** An internationalized domain becomes its
  A-label (`bücher.de` → `xn--bcher-kva.de`, IDNA2008 with the UTS #46
  mapping, `golang.org/x/net/idna`) wherever an address is normalized:
  `directory.Normalize` for lookups, `config.EnvelopeAddress` for the
  envelope as it is kept and sent on, the header `From` domain for DMARC
  (`filter.CheckHeader`), and `store.NormalizeDomain` when an admin adds a
  domain. DNS, SPF, DKIM (RFC 8616), DMARC and the configuration all use
  that form, so `jörg@bücher.de` and `jörg@xn--bcher-kva.de` are one
  address.[^config-intl][^directory][^store-validate]
* **Local parts with non-ASCII characters** are put in Unicode
  normalization form C (RFC 6532 3.1); `Normalize` also lowercases them by
  Unicode rules, like ASCII ones. ASCII addresses are handled exactly as
  before (only lowercased), so nothing stored changes.
* **Why not U-labels:** configured domains, DKIM keys, DNS records and
  existing data are ASCII; converting at the edges keeps every comparison
  a plain string compare and needs no change to stored formats.
  `golang.org/x/net` and `golang.org/x/text` were dependencies already.

## Receiving

go-smtp's `EnableSMTPUTF8` is on for port 25 and submission (one
server, `smtpd.Reconfigure`). `checkIntl` takes an address with non-ASCII
characters only with the `SMTPUTF8` parameter on `MAIL` (`553 5.6.7`
otherwise) and only when it is valid UTF-8 without control characters,
spaces, `<>\"` or line separators, with at most 64 octets before the `@`
and 254 in all (`config.ValidIntlAddress`). The `Received` field says
`UTF8SMTP`/`UTF8SMTPS` (`UTF8SMTPSA` at submission, RFC 6531 4.3). The
stored `Return-Path` keeps the UTF-8 (`deliver.sanitize`). SRS keeps the
original local part, so a forwarded copy of such a sender goes on with
SMTPUTF8 and a bounce to the SRS address finds the way back
(`config.ValidOutsideAddress`).[^smtpd-session]

IMAP needs nothing of its own: go-imap offers IMAP4rev2 and
`UTF8=ACCEPT` (RFC 6855), and messages are stored as received.

## Sending

`Queue.transact` declares `SMTPUTF8` when the envelope has non-ASCII
characters, or the header an address with them in `From`, `Sender`,
`Reply-To`, `To` or `Cc` (`intlHeader`), and the server offers it. When it
does not: an internationalized envelope sender fails every recipient,
otherwise only the internationalized recipients fail, for good with
`5.6.7` (RFC 6531 3.2), and the rest are delivered. An internationalized
header alone goes out without the parameter, as before: refusing it would
bounce mail most servers take. The same holds for a relay.[^queue-utf8]

Bounces list internationalized recipients as `Final-Recipient: utf-8;`
(unitext encoding) in a `message/global-delivery-status` part, and an
original header with UTF-8 as `message/global-headers`
(RFC 6533).[^queue-bounce]

## Not built

Own mailboxes, aliases and groups with non-ASCII local parts, and alias
targets or forwarding rules to outside addresses with them
(`config.ValidAddress` stays ASCII). They touch sign-in names, app
passwords, the Apple profile, Sieve scripts and DAV paths; issue #193
describes what they would need.

[^config-intl]: internal/mail/config/intl.go
[^directory]: internal/mail/directory/directory.go
[^smtpd-session]: internal/mail/smtpd/session.go
[^queue-utf8]: internal/mail/queue/utf8.go
[^queue-bounce]: internal/mail/queue/bounce.go
[^store-validate]: internal/store/validate.go
[^issue-179]: https://github.com/ownlabs-dev/ownmail/issues/179

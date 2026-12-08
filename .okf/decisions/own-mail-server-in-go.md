---
type: Decision
title: Own mail server in Go
description: OwnMail implements SMTP, IMAP, queue, filtering and groupware itself in Go instead of running Postfix, Dovecot or another mail product, using libraries only for wire formats and well-specified algorithms.
tags: [decision, mail]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-08T12:00:00Z }
sources:
  - id: docs-arch
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Architecture.md
    title: docs/Architecture.md, "Decision in one paragraph"
  - id: readme
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/README.md
    title: README.md
---

# Decision

OwnMail is its own mail server in Go. It does not run Postfix, Dovecot,
Rspamd, Stalwart, ClamAV or any other mail product next to it.[^readme] [^docs-arch]
Libraries are used where writing a wire format or a well-specified
algorithm again would only add risk: `go-smtp`, `go-imap/v2` (OwnMail
implements session, storage and updates), `go-msgauth` (DKIM, DMARC
parsing), `blitiri.com.ar/go/spf`, `go-message`, `go-ical`/`go-vcard`,
the MCP Go SDK, `autocert`.[^docs-arch]

# Why

The decision was made before the move into this repository: everything that decides what
happens to mail (who may receive and send, aliases, forwarding, queueing,
retries, bounces, filtering, limits) is the project's own code, driven by
one desired state pushed as a whole, like the panel drove Caddy. One binary
with one data directory is also what lets OwnMail run as a single
container. [^docs-arch]

# Consequences

* Limits against hostile input (sizes, counts, time, cost) are ours to
  enforce in every parser.
* Missing features (MTA-STS, DANE, webmail) are built, not configured;
  [docs/Usage.md](https://github.com/ownlabs-dev/ownmail/blob/main/docs/Usage.md)
  lists what is not there yet.
* There is no virus scanner (#40). OwnMail's own attachment rules refuse
  what is dangerous by name or content, in mail from outside and in mail
  its mailboxes send, and the checksums of attachments can be looked up in
  lists of known malware (Team Cymru, Spamhaus) by DNS. A hand-off of the
  mail itself to an outside scanner was ruled out: it would send people's
  mail to another service. A checksum tells such a list nothing about a
  file it does not already know.
* Before the move, the mail service was a separate service so the panel stayed
  unprivileged and could not read mail. In OwnMail both parts share one
  process, user and data directory; the admin socket is still the only
  interface between them, but no longer a privilege boundary.

[^readme]: README.md
[^docs-arch]: docs/Architecture.md, "Decision in one paragraph"

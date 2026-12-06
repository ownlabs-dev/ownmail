---
type: Subsystem
title: Control plane
description: "internal/control: the desired state, operations and permission checks, the push and the sync loop, events, the mail host's certificate and the DNS records to enter."
resource: https://github.com/ownlabs-dev/ownmail/tree/main/internal/control
tags: [control, sync, tls, dns, permissions]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-04T22:45:00Z }
sources:
  - id: hostname-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/cmd/ownmail/hostname.go
    title: cmd/ownmail/hostname.go (cleanHostname)
  - id: control-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/control.go
    title: internal/control/control.go
  - id: mailsync
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mailsync.go
    title: internal/control/mailsync.go
  - id: mailtls
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mailtls.go
    title: internal/control/mailtls.go
  - id: settings-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/settings.go
    title: internal/control/settings.go
  - id: pr-2
    resource: https://github.com/ownlabs-dev/ownmail/pull/2
    title: "PR #2: run on its own with sign-in, administration and DNS records"
---

# Role

`internal/control` is the single place where OwnMail's operations are
defined, including who may do what. It keeps the desired state of the mail
service (domains, mailboxes, aliases, DKIM keys, organisations, app
passwords, sharing, filter settings) in `ownmail.db` and pushes the complete
configuration over the admin socket on every change and in a background
loop. It keeps the shape of the panel code it came from.[^control-go] [^pr-2]

# Files

| File | Area |
|------|------|
| `auth.go`, `actor.go`, `password.go` | admins, sessions, setup code, sign-in limits |
| `mail.go`, `mailboxes.go`, `mailaccounts.go`, `sharing.go`, `resources.go` | domains, DKIM, mailboxes, organisations, app passwords, grants, rooms |
| `mailrules.go`, `mailfilter.go`, `mailai.go` | out-of-office, forwarding, spam settings, AI access |
| `mailsync.go` | `buildMailConfig`, push, events |
| `mailrecords.go`, `mailhealth.go` | DNS records to enter, server health |
| `mailtls.go` | the mail host's certificate |
| `mailtransfer.go`, `mailsetup.go`, `mailweb.go` | import/export, mail-program settings (the Apple profile signed with the mail host's certificate when devices can trust it, `internal/mailsetup/sign.go`), the mail host's web paths |
| `settings.go` | mail host, postmaster, server addresses, ACME e-mail, filter settings |

# Settings locked by flags

`-hostname`, `-acme-email` and `-server-ip` override the matching settings
and lock them in the web interface.[^control-go] [^settings-go] `-hostname`
takes a URL too, since platforms like Coolify show the domain as one:
`cleanHostname` drops `http://` or `https://`, a trailing `/` and dot and
lower-cases; a port, path, query, user info or an address instead of a
name stops `ownmail serve` with a message naming `OWNMAIL_HOSTNAME`. The
Coolify certificate helper strips the same, the Caddy of the root compose
file cannot (it builds its addresses from the variable).[^hostname-go]

# Certificate of the mail host

`-tls acme` gets an ECDSA and an RSA certificate from Let's Encrypt
(autocert) with the HTTP-01 challenge answered on the main listener (only
HTTP-01: the ACME client's transport drops TLS-ALPN-01 from the CA's
authorizations, since port 443 is the reverse proxy's and autocert would
otherwise try it first and fail once per certificate);
`-tls internal` makes a self-signed one; `-tls files` reads `-tls-cert`
and `-tls-key` and reads them again when they change. `-tls auto` (#78)
uses the files while they are usable for the name (valid, not expired).
When they are not, a certificate read from them stays while valid, and
after `tlsAutoWait` (10 minutes from when they stopped being usable, or
from the start) the ACME path with its checks and back-off takes over once
it has a certificate; the files win again once usable. Own names the same,
except that a kept certificate stays until it expires. `MailCertSource` tells the status check which is in use, a change
is logged once. Certificates and the
ACME account live in `<data>/tls`. A mail host that does not point here yet
is looked up again every 10 minutes without asking the CA; failed issuance
backs off from 10 minutes to a day.[^mailtls] Behind a proxy that answers
ACME challenges itself, use `files`; see
[Certificate sharing on Coolify](/decisions/coolify-certificate-sharing.md).

# Sync

See [Request flow](/architecture/request-flow.md). `buildMailConfig`
contains secrets (DKIM keys, the app password key), so the configuration is
never logged. Nothing is pushed before the certificate was loaded once.[^mailsync]

[^control-go]: internal/control/control.go
[^pr-2]: "PR #2: run on its own with sign-in, administration and DNS records"
[^settings-go]: internal/control/settings.go
[^mailtls]: internal/control/mailtls.go
[^mailsync]: internal/control/mailsync.go
[^hostname-go]: cmd/ownmail/hostname.go (cleanHostname)

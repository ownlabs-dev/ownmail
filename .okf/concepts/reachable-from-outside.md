---
type: Core Concept
title: Reachable from outside
description: An admin-started check in which a checking service on another machine (ownmail probe) connects to the mail host's ports over IPv4 and IPv6 after fetching a token OwnMail serves only while the check runs; states per port, no default service yet, -reach-check=false turns it off for good.
tags: [mail, health, ports, firewall, probe]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T18:00:00Z }
sources:
  - id: reach-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/reach.go
    title: internal/control/reach.go (the client side)
  - id: probe
    resource: https://github.com/ownlabs-dev/ownmail/tree/main/internal/probe
    title: internal/probe (the checking service)
  - id: probe-cmd
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/cmd/ownmail/probe.go
    title: cmd/ownmail/probe.go (ownmail probe)
  - id: reach-section
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/src/modules/status/ReachSection.tsx
    title: web/src/modules/status/ReachSection.tsx
  - id: issue-182
    resource: https://github.com/ownlabs-dev/ownmail/issues/182
    title: "Issue #182: check from outside whether the mail ports can be reached"
  - id: issue-196
    resource: https://github.com/ownlabs-dev/ownmail/issues/196
    title: "Issue #196: don't report a closed port 25 when mail arrives through a relay"
  - id: docs-usage
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Usage.md
    title: docs/Usage.md, Reachable from outside
---

# Why from outside

`HealthListeners` sees that the mail service listens and
`HealthOutboundPort` that outgoing port 25 gets through, but nothing on the
server can tell whether connections from the Internet arrive: a host
firewall, a Docker port not published or a provider blocking incoming port
25 all look fine from inside.[^issue-182] Someone outside has to connect,
so the check asks a checking service on another machine. It complements the
[deliverability check](/concepts/deliverability-check.md), whose missing
answer can mean a closed port 25 but does not say so.

# The checking service: `ownmail probe`

A subcommand of the same binary, so anyone can run their own
(`internal/probe`, `cmd/ownmail/probe.go`).[^probe] [^probe-cmd] It takes
`POST /v1/check` with exactly `{"host", "token"}` (1 KiB, unknown fields
refused, host a DNS name with a dot, token 32 lower-case hex) and must not
become a port scanner:

- **Proof of control first.** It fetches
  `https://<host>/.well-known/ownmail-probe/<token>` over HTTPS with a
  certificate that fits the name, without following redirects, dialing only
  the addresses it looked up (no DNS rebinding between the fetch and the
  checks); the body must be the token. A refused token is `token_refused`
  and nothing else is connected.
- **Fixed ports, public addresses.** Only `probe.Ports` (25, 465, 587, 993,
  4190, 443), only the first IPv4 and IPv6 address of the host, never
  loopback, private, shared or documentation space.
- **Limits.** Per host name (6/hour), per requesting address (20/hour, an
  IPv6 /64 as one, `X-Forwarded-For` only from `-trusted-proxies`), counted
  before the token fetch; at most 4 checks at once (`busy`). The limiter
  keeps at most 10 000 keys and refuses new ones when full.
- **Little data back.** Per port and family a state (`open`, `closed`,
  `filtered`, `mismatch`, `no_address`, `untested`), for `mismatch` a code
  (`other_program`, `greeting_name`, `no_starttls`, `tls`, `certificate`)
  and the certificate fit (`fits`, `wrong`); never a banner or other server
  text.

Per port: 25 and 587 read the greeting (25 and 587 must greet with the
host's name), send EHLO, need STARTTLS and verify the certificate; 465 and
993 start with TLS and check the greeting (`220`, `* OK`); 4190 reads the
capabilities, needs `"STARTTLS"`, switches; 443 only TLS. The certificate is
verified after the handshake (`InsecureSkipVerify` plus `x509.Verify`), so
a wrong certificate is told from encryption that does not work. Lines are
bounded (1 KiB, 50 per answer), each port has 12 seconds.

Test hooks (`testHooks`: lookup, port map, private addresses, plain-HTTP
token, roots, dialer) are set only by the package's tests and by the
`e2etest` build tag (`OWNMAIL_E2E_PROBE_*`), never in release builds.

# The client side

`internal/control/reach.go`.[^reach-go] The checking service is the setting
`reach_check_url` (HTTPS, or plain HTTP on loopback only; no user, query or
fragment), empty by default: **there is no default service yet**, the
maintainer decides later. `-reach-check=false` (`Config.ReachCheckOff`)
turns the check off for good: the setting cannot be set, a stored one is
ignored, nothing is sent.

`StartReachCheck` needs an admin of the whole server signed in with a
password (`needAdmin` + `needPerson`): an access token or OAuth program may
read the result (`ReachCheck`, `needAdminRead`) but not send the server's
name to a third party. It makes a token, which `ReachTokenHandler` (in front
of the main HTTP handler) serves only while the check runs, and asks the
service in the background (90 seconds, answer at most 64 KiB, no
redirects). The answer is accepted only with the same host, ports of
`probe.Ports`, both families once each and known states; otherwise
`bad_answer`. The result (or the error code) goes to `reach_check_last` in
the settings table, so it survives a restart. At most one check runs, and a
new one waits 30 seconds after the last start. The activity log notes the
check and the service's host name.

# With an incoming relay

When the domains' MX records point to an [incoming relay](/concepts/incoming-relays.md)
instead of the mail host (`receivesThroughRelay`), no other mail server
connects to port 25 here.[^issue-196] `reachView` then marks a `closed` or
`filtered` port 25 `not_needed` (`ReachPort.NotNeeded`), which the status
page shows as **Not needed** with the relay's name, no advice, and not
counted as a problem; `open` and `mismatch` stay as they are. With only
backup relays the mail host stays the first MX and port 25 is judged as
without a relay; the hint adds that the backup keeps mail meanwhile. A relay
without MX hosts (it forwards mail it got another way) changes nothing.
`ReachCheck.IncomingRelay` (`incoming_relay`: `backup`, `names`) carries the
setting. Both are worked out when the result is read, never stored, so a
result kept from before a change of the relays follows the current setting.
The port the relays deliver to (`-smtp-relay`) is not checked: the probe
stays on its fixed ports, and the relay provider's own test shows whether
delivery works.

# Where

Server status, section **Reachable from outside** (polls every 2 seconds
while running); the service under **Settings → Sending → Checking service
for the ports**; API `GET`/`POST /api/mail/reach`, `reach_check_url` and
`reach_check_off` in `/api/settings`.[^reach-section] [^docs-usage]
Not offered during first-run setup and not run in the background yet.

[^reach-go]: internal/control/reach.go
[^probe]: internal/probe
[^probe-cmd]: cmd/ownmail/probe.go
[^reach-section]: web/src/modules/status/ReachSection.tsx
[^issue-182]: https://github.com/ownlabs-dev/ownmail/issues/182
[^issue-196]: https://github.com/ownlabs-dev/ownmail/issues/196
[^docs-usage]: docs/Usage.md, Reachable from outside

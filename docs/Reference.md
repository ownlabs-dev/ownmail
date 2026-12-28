# Reference: commands, flags and paths

What `ownmail` accepts on the command line and what it answers on its web
port. How to run it is in [Docker.md](Docker.md), [systemd.md](systemd.md)
and [Coolify.md](Coolify.md); a quick start on your own computer is in
[CONTRIBUTING.md](../CONTRIBUTING.md#run-it-locally).

## Commands

| Command | What |
|---------|------|
| `ownmail serve` | the mail server and its web interface, in one process (below) |
| `ownmail version` | the version |
| `ownmail admin reset-password` | a new password for an administrator ([below](#lost-the-admin-password)) |
| `ownmail backup`, `ownmail backup-target`, `ownmail restore` | backups and restoring on the command line ([Backups.md](Backups.md)) |
| `ownmail updater` | the update container ([Updates.md](Updates.md)) |
| `ownmail probe` | the checking service that tells other OwnMail servers whether their mail ports can be reached from outside ([below](#ownmail-probe)) |

Every command prints its own flags with `-h`.

## Flags of `ownmail serve`

`serve` runs the mail service (ports 25, 587, 465, 993, 4190) and serves
the web interface and the API on `-listen` (default `:8080`, plain HTTP
meant to sit behind a reverse proxy that terminates HTTPS for the mail
server's name).

Every flag can also be set in the environment as `OWNMAIL_<NAME>` (`-data`
is `OWNMAIL_DATA`, `-trusted-proxies` is `OWNMAIL_TRUSTED_PROXIES`); a flag
on the command line wins.

| Flag | Default | |
|------|---------|---|
| `-data` | `/data` | database, secret key, mail, certificates |
| `-listen` | `:8080` | web interface and API |
| `-hostname` | | the mail server's name; set here, it cannot be changed in the settings. A URL is taken too: `https://mail.example.com/` is `mail.example.com` (only `http://` or `https://`; a port, a path or an address instead of a name stops the start with a message naming `OWNMAIL_HOSTNAME`) |
| `-tls` | `acme` | `acme` (Let's Encrypt over HTTP on `-listen`), `internal` (self-signed), `files`, or `auto`: the files while they are there, valid and for the mail server's name. When they are not (missing, for another name, expired), a certificate read from them before stays while it is valid, and after 10 minutes without usable files OwnMail gets its own as with `acme`; the files are used again once usable. An expired certificate is never used. The log says when the source changes, Server status which one is in use |
| `-tls-cert`, `-tls-key` | | certificate and key for `-tls files` and `-tls auto` (read again when they change) |
| `-acme-email` | | e-mail for the certificate authority |
| `-acme-directory` | Let's Encrypt | another ACME certificate authority |
| `-trusted-proxies` | | addresses or CIDRs whose `X-Forwarded-For`/`X-Forwarded-Proto` are believed ([below](#behind-a-reverse-proxy)) |
| `-insecure-http` | off | let the admin cookie work over plain HTTP on any name (test setups only) |
| `-server-ip` | | the server's public addresses, for the DNS records to enter |
| `-smtp`, `-submission`, `-submissions`, `-imaps`, `-managesieve` | `:25`, `:587`, `:465`, `:993`, `:4190` | mail ports (`""` turns one off) |
| `-smtp-relay` | `""` (off) | port where the relays set in the settings hand on incoming mail, e.g. `:2525` when incoming port 25 is blocked; only their addresses may connect, STARTTLS required ([Usage.md](Usage.md#receiving-through-a-relay)) |
| `-ipv6-outbound` | off | also deliver over IPv6; only when the IPv6 address has a matching reverse name ([Docker.md](Docker.md#reverse-dns-ptr)) |
| `-update-check` | on | look for new versions every 6 hours; `false` turns it off for good ([Updates.md](Updates.md)) |
| `-error-reports` | on | offer anonymous error reports, sent only when chosen in the setup or the settings; `false` turns them off for good ([ErrorReports.md](ErrorReports.md)) |
| `-reach-check` | on | offer to check from outside whether the mail ports can be reached, only when an admin asks and a checking service is set in the settings; `false` turns it off for good ([Usage.md](Usage.md#reachable-from-outside)) |
| `-updates-dir` | | the volume shared with the update container (`ownmail updater`), which then updates OwnMail on a click |
| `-sync-every` | `30s` | how often the mail service is checked against the stored state |
| `-allow-private-mx` | off | deliver to mail servers on private addresses (test setups only) |

## Paths

What `serve` answers on `-listen`:

| Path | What |
|------|------|
| `/admin`, `/admin/...` | the administration in the browser |
| `/`, everything else | mailbox users sign in with their address and password and manage their own mailbox |
| `/api/...` | the administration API, with a session or an access token ([Usage.md](Usage.md#administration-api)) |
| `/api/mcp` | the administration for AI programs, with an access token ([MCP.md](MCP.md)) |
| `/account/api/`, `/dav/`, `/.well-known/caldav`, `/.well-known/carddav` | the mailbox's own account, calendars and contacts |
| `/mcp`, `/oauth/...`, `/.well-known/oauth-...` | one mailbox's mail for AI programs ([Usage.md](Usage.md#ai-programs)) |
| `/jmap/...`, `/.well-known/jmap` | mail, contacts and calendars over JMAP for mail programs ([Groupware.md](Groupware.md#jmap)) |
| `/send/emails` | sending from a person's own programs with a sending key ([Usage.md](Usage.md#sending-from-your-own-programs)) |
| `/.well-known/ownmail-probe/<token>` | the token of a running check from outside, only while it runs ([Usage.md](Usage.md#reachable-from-outside)) |
| `/.well-known/acme-challenge/...` | the mail server's certificate (`-tls acme`; the reverse proxy must pass port 80's challenges for the mail server's name on, as Caddy does and Traefik does not, see [Docker.md](Docker.md#certificates)) |
| `/mail/config-v1.1.xml`, `/autodiscover/autodiscover.xml` | settings for mail programs (under `autoconfig.<domain>` and `autodiscover.<domain>`; the reverse proxy needs certificates for those names, see [Docker.md](Docker.md#settings-for-mail-programs)) |

The two browser pages are built into release binaries and the image. A
plain `go build` leaves them out and answers a short note instead (see
[CONTRIBUTING.md](../CONTRIBUTING.md#build-and-test)).

## `ownmail probe`

The checking service behind **Reachable from outside** on the status page
([Usage.md](Usage.md#reachable-from-outside)). Run it on another machine
than the mail server, with a public IPv4 and IPv6 address, behind a
reverse proxy with HTTPS; then enter its address (`https://…`) under
**Settings → Sending → Checking service for the ports**. There is no
default service yet.

It takes `POST /v1/check` with `{"host": "mail.example.com", "token":
"…"}` and nothing else, and answers per port and address family. It
protects itself from being used to scan other machines:

- it fetches `https://<host>/.well-known/ownmail-probe/<token>` first,
  over HTTPS with a certificate that fits the name and without following
  redirects; the answer must be the token, which OwnMail serves only while
  its own check runs;
- it connects only to the host named in the request and only to ports 25,
  465, 587, 993, 4190 and 443, and never to loopback or private addresses;
- it limits checks per host name, per requesting address (an IPv6 /64
  counts as one) and how many run at once;
- its answer holds only a state per port (open, refused, no answer, does
  not fit) and whether the certificate fits, never anything the checked
  server sent.

Flags (in the environment as `OWNMAIL_PROBE_<NAME>`, for example
`OWNMAIL_PROBE_LISTEN`):

| Flag | Default | |
|------|---------|---|
| `-listen` | `:8081` | address of the service (plain HTTP, meant to sit behind a reverse proxy) |
| `-name` | `ownmail-probe.invalid` | the name it greets mail servers with |
| `-trusted-proxies` | | reverse proxies whose `X-Forwarded-For` names the requesting address |
| `-per-host` | `6` | checks of one mail server name per hour |
| `-per-requester` | `20` | checks per hour from one address |
| `-max-running` | `4` | checks at the same time |

## The setup code

On the first start OwnMail prints a one-time **setup code** to its log.
Open the administration and create the first admin with it (or
`POST /api/setup` with `{"code", "email", "password"}`); without the code
nobody can take over a fresh server. A new code is printed on every start
until the first admin exists.

## Behind a reverse proxy

Tell OwnMail which proxy terminates HTTPS in front of it, so it sees each
client's real address (sign-in limits count per client) and knows the
connection is secure, for example with a proxy on the same server:

```sh
OWNMAIL_DATA=/data \
OWNMAIL_HOSTNAME=mail.example.com \
OWNMAIL_ACME_EMAIL=you@example.com \
OWNMAIL_TRUSTED_PROXIES=127.0.0.1/32,::1/128 \
ownmail serve
```

The compose file and the systemd unit already set it for their proxy.
What the proxy itself must do (certificates, ACME challenges, the names
for mail programs) is in [Docker.md](Docker.md#behind-your-own-reverse-proxy).

Without it every client looks like the proxy; OwnMail logs a warning when
requests with forwarding headers come from an address it does not trust.
The admin session cookie is always marked secure (`__Host-` prefix) unless
OwnMail is opened as `localhost` or a loopback address, or `-insecure-http`
is set. Opened at any other `http://` address (such as
`http://192.168.1.10:8080`), the browser drops the cookie and signing in
leads back to the sign-in screen; that screen says so, and the log has a
warning. Open OwnMail over HTTPS, or for a test setup set
`OWNMAIL_INSECURE_HTTP=true` (it helps only the administration; the mailbox
page always needs HTTPS).

## Lost the admin password

```sh
ownmail admin reset-password -data /var/lib/ownmail you@example.com
```

prints a new password, ends every session of that admin and turns their
two-factor sign-in off. With Docker Compose:
`docker compose exec ownmail ownmail admin reset-password you@example.com`;
with systemd, see [systemd.md](systemd.md#updates-and-the-admin-password).

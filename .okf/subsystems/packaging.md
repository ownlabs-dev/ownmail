---
type: Subsystem
title: Packaging and deployment
description: One image and one binary; the generic Docker Compose setup with Caddy in front, systemd, and Coolify as one option.
resource: https://github.com/ownlabs-dev/ownmail/blob/main/Dockerfile
tags: [packaging, docker, systemd, coolify, deployment]
generated: { by: claude-code/claude-opus-5-6, at: 2026-12-25T12:00:00Z }
sources:
  - id: dockerfile
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/Dockerfile
    title: Dockerfile
  - id: image-yml
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/.github/workflows/image.yml
    title: .github/workflows/image.yml
  - id: pr-3
    resource: https://github.com/ownlabs-dev/ownmail/pull/3
    title: "PR #3: container image and Coolify setup"
  - id: reference
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Reference.md
    title: docs/Reference.md (flags, paths, behind a reverse proxy)
  - id: compose
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docker-compose.yml
    title: docker-compose.yml (generic Docker setup)
  - id: docs-docker
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Docker.md
    title: docs/Docker.md
  - id: install-sh
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/deploy/install.sh
    title: deploy/install.sh (the install script)
  - id: docs-systemd
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/systemd.md
    title: docs/systemd.md
  - id: docs-coolify
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Coolify.md
    title: docs/Coolify.md
  - id: coolify-proxies
    resource: https://coolify.io/docs/knowledge-base/server/proxies
    title: Coolify docs, server proxies (Traefik or Caddy)
  - id: coolify-dir
    resource: https://github.com/ownlabs-dev/ownmail/tree/main/deploy/coolify
    title: deploy/coolify/ (compose file and traefik-certs.sh)
---

# The image

`ghcr.io/ownlabs-dev/ownmail`: `X.Y.Z`, `X.Y`, `X` and `latest` from a
release (made by hand, see [Releases by hand](/decisions/releases-by-hand.md);
pre-releases only their own tag), `edge` from `main`, for `linux/amd64` and
`linux/arm64`. The binary carries its version (`-X main.version`):
`X.Y.Z`, `edge-<commit>` or `dev`.[^image-yml] Multi-stage: the web app is
built when `web/package.json` exists, the Go binary is cross-compiled with
`CGO_ENABLED=0` (plus `-tags webui` with a web build), the runtime is
Alpine pinned by digest, user 10001, `VOLUME /data`, a health check on
`/api/setup`. The binary has the file capability `cap_net_bind_service` so
it binds the mail ports as non-root also where unprivileged low ports are
not open (Podman, Kubernetes, host networking).[^dockerfile] [^pr-3]

# Ways to run

| Where | Files | Docs |
|-------|-------|------|
| any Docker server | root `docker-compose.yml`: OwnMail, a small Caddy in front for HTTPS on the web interface, and the update container (`ownmail updater`, see [Updates](/subsystems/updates.md)); the compose file takes care of the mail ports' certificate | `docs/Docker.md`[^compose] [^docs-docker] |
| a server with systemd | the unit and its env file | `docs/systemd.md`[^docs-systemd] |
| Coolify (one option; proxy Traefik or Caddy) | Traefik: `deploy/coolify/docker-compose.yml` with `deploy/coolify/traefik-certs.sh`; Caddy: a variant `deploy/coolify/docker-compose.caddy.yml` | `docs/Coolify.md`[^coolify-dir] [^docs-coolify] |

In every setup the mail ports (25, 465, 587, 993, 4190) are published
directly and the HTTP listener (`:8080`) sits behind a reverse proxy that
terminates HTTPS for the mail host's name. `-trusted-proxies` names that
proxy so OwnMail sees each client's address (sign-in limits count per
client) and knows the connection is secure.[^reference]

# The install script

`deploy/install.sh` checks the server first (public IPv4 address on the
blocklists of `filter.SenderZones`, outgoing port 25, reverse name, free
ports), then installs Docker if needed and starts the newest release's
compose file in `/opt/ownmail`. A blocklist counts as clear only when it
also finds the test entry `127.0.0.2`, because `getent` cannot tell "not
listed" from "no answer". `deploy/install_test.sh` tests the decisions and
that the lists match `config.SenderBlocklists`.[^install-sh]

It installs with Docker only, on purpose: a second way without Docker would
need its own installing and updating tested for every release, work only on
some distributions and have no update on a click. systemd stays a guide to
follow by hand.

# Certificates for the mail ports

Either OwnMail gets its own (`-tls acme`, the proxy passes port 80's
challenges for the mail host on) or it uses a certificate from files
(`-tls files`) that something else obtained.

A Coolify server's proxy is Traefik or Caddy (Coolify supports both):

* **Traefik** answers every ACME challenge itself, so a helper
  (`deploy/coolify/traefik-certs.sh`) copies Traefik's certificate for the
  mail host; see [Certificate sharing on Coolify](/decisions/coolify-certificate-sharing.md).[^pr-3]
* **Caddy** passes ACME HTTP-01 tokens it does not know on, so OwnMail can
  get its own certificate through the proxy (`-tls acme`); the Traefik
  helper is not used. The Caddy variant of the compose file
  (`deploy/coolify/docker-compose.caddy.yml`) is for that setup.[^coolify-proxies] [^coolify-dir]

# Certificates for the names mail programs ask

Thunderbird and Outlook fetch their settings over HTTPS from
`autoconfig.<domain>` and `autodiscover.<domain>`, which point at the mail
host by CNAME. The proxy needs a certificate for each. Until #29 none of the
setups had one: the generic Caddy had sites only for the mail host (the TLS
handshake for other names failed, port 80 redirected into that failure), and
Coolify routes only the service's domains. Now:

* **Generic Caddy** (root compose file, the systemd example) gets them on
  demand (`on_demand_tls`), and only after asking OwnMail
  (`GET /api/mail/proxy-certificate?domain=`, `Service.ProxyCertificateAllowed`:
  only those two names of active domains), so names pointed at the server by
  others cannot make it request certificates. Those names pass on only the
  three setup paths; the rest is 404.[^compose] [^docs-docker]
* **Coolify** (Traefik or Caddy): the two names of each domain are added to
  the service's domains by hand; Coolify's proxies have no on-demand
  certificates through Coolify's settings.[^docs-coolify]

The generic Caddy also passes ACME challenges of every other name on port 80
to OwnMail (`http://` catch-all), so OwnMail gets certificates for the
domains' [own names for mail programs](/concepts/own-name-for-mail-programs.md).
On Coolify that works behind Caddy once the name is a service domain, not
behind Traefik.

[^image-yml]: .github/workflows/image.yml
[^dockerfile]: Dockerfile
[^pr-3]: "PR #3: container image and Coolify setup"
[^compose]: docker-compose.yml (generic Docker setup)
[^docs-docker]: docs/Docker.md
[^install-sh]: deploy/install.sh (the install script)
[^docs-systemd]: docs/systemd.md
[^coolify-dir]: deploy/coolify/ (compose file and traefik-certs.sh)
[^docs-coolify]: docs/Coolify.md
[^reference]: docs/Reference.md (flags, paths, behind a reverse proxy)
[^coolify-proxies]: Coolify docs, server proxies (Traefik or Caddy)

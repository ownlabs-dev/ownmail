# Documentation

New here? The [README](../README.md) has what OwnMail is, the
requirements and a quick start.

## Running OwnMail

- [Docker.md](Docker.md): the install script, before you start (port 25, reverse DNS,
  firewall, DNS), Docker Compose with
  [`../docker-compose.yml`](../docker-compose.yml), certificates, IPv6,
  and the image behind your own reverse proxy.
- [systemd.md](systemd.md): running it as a service on a server without
  containers.
- [Coolify.md](Coolify.md): running it on Coolify.
- [Reference.md](Reference.md): the commands, every flag of `ownmail
  serve`, the paths it answers, the setup code, trusted proxies, a lost
  admin password.
- [Updates.md](Updates.md): the notice about new versions and updating
  from the administration (update container, deploy hook, by hand).
- [ErrorReports.md](ErrorReports.md): anonymous error reports, what
  they hold and how to turn them off.
- [Releases.md](Releases.md): versions, image tags, which version runs,
  and how releases are made.
- [Backups.md](Backups.md): backups to a Storage Box, SFTP, S3-compatible
  storage or a folder, leaving mailboxes out, restoring a mailbox or the
  whole server, moving mail over from another server, the format.

## Using OwnMail

- [Usage.md](Usage.md): the first administrator, domains and the DNS
  records to enter, mailboxes, app passwords, two-factor sign-in,
  forwarding, organisations, sharing, out-of-office and filters, import
  and export, AI programs, mail programs, spam checks, administrators,
  the administration API.
- [MCP.md](MCP.md): managing the server from AI programs and scripts with
  access tokens, and the list of tools.
- [Groupware.md](Groupware.md): shared mailboxes, calendars and contacts,
  scheduling, rooms, and access for AI programs, in detail.

## How it is built

- [Architecture.md](Architecture.md): how the mail service is built and
  why. Receiving, sending, forwarding, filtering, DNS records, limits,
  import and export.
- [`../.okf/`](../.okf/index.md): project knowledge for maintainers
  (vocabulary, conventions, decisions).

## Taking part

- [CONTRIBUTING.md](../CONTRIBUTING.md): building, testing, running it
  locally, pull requests.
- [SECURITY.md](../SECURITY.md): reporting a vulnerability.

The screenshots in [`images/`](images/) come from a test setup with
example domains only.

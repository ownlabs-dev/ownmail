# Subsystems

* [Mail service and groupware](mail-service.md) - OwnMail's own mail server for receiving, sending, filtering and sharing mail plus calendars, contacts, scheduling and MCP per mailbox, configured by the control plane over the admin socket.
* [JMAP](jmap.md) - internal/mail/jmap serves JMAP (core, mail, submission, vacation response, push over EventSource) on the mail service's storage, with change counters in mail.db so changes from every protocol are seen; the basis of the webmail.
* [Control plane](control-plane.md) - internal/control: the desired state, operations and permission checks, the push and the sync loop, events, the mail host's certificate and the DNS records to enter.
* [Store on ablage](store-ablage.md) - internal/store keeps ownmail.db as typed ablage repositories with string ids, no joins and Go-side validation; mail tables keep the column names of an earlier version.
* [Administration for AI programs and access tokens](admin-mcp.md) - internal/mcp serves the administration's MCP endpoint at /api/mcp; admins' access tokens (oma_…) authenticate it and the administration API, and programs connected with OAuth authenticate /api/mcp, acting as their admin, read-only or read and change.
* [Web UI](web-ui.md) - The React app, embedded with the webui build tag, with lazy-loaded modules, a strict CSP and a reload after an update.
* [Backups and restore](backups.md) - Encrypted, incremental backups of the whole server to a Storage Box, SFTP, S3-compatible storage or a folder, run inside ownmail serve on a schedule, with mailboxes left out, one mailbox restored into a new folder (also from another server's backups) and the whole server restored from the command line.
* [Updates](updates.md) - The check for new releases every 6 hours, the notice and Settings page, and the three ways a click updates (the update container, a deploy hook, by hand).
* [Packaging and deployment](packaging.md) - One image and one binary; the generic Docker Compose setup with Caddy in front, systemd, and Coolify as one option.

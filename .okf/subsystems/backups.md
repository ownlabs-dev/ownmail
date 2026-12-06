---
type: Subsystem
title: Backups and restore
description: Encrypted, incremental backups of the whole server to a Storage Box, SFTP, S3-compatible storage or a folder, run inside ownmail serve on a schedule, with mailboxes left out, one mailbox restored into a new folder (also from another server's backups) and the whole server restored from the command line.
resource: https://github.com/ownlabs-dev/ownmail/tree/main/internal/backup
tags: [backup, restore, encryption, storage-format]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-04T15:00:00Z }
sources:
  - id: issue-9
    resource: https://github.com/ownlabs-dev/ownmail/issues/9
    title: "Issue #9: Backups: format and contract"
  - id: docs-backups
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Backups.md
    title: docs/Backups.md
  - id: parts-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/backup/parts.go
    title: internal/backup/parts.go
  - id: restore-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/backup/restore.go
    title: internal/backup/restore.go
  - id: mailbox-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/backup/mailbox.go
    title: internal/backup/mailbox.go
  - id: control-backups
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/backups.go
    title: internal/control/backups.go (targets, permissions, recovery key)
  - id: control-run
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/backuprun.go
    title: internal/control/backuprun.go (scheduler and runs)
  - id: control-mailrestore
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mailrestore.go
    title: internal/control/mailrestore.go
---

# Layers

| Layer | Where | Job |
|-------|-------|-----|
| Transport | [depot](https://github.com/ownlabs-dev/depot) | put/get/list/delete on S3-compatible storage, SFTP (pinned host keys), a local folder |
| Format | `internal/backup/repo` | the earlier format v1, unchanged: snapshots, pages, encrypted deduplicated objects, locks, prune, check, restore |
| Targets | `internal/backup/target` | settings (JSON, `OWNMAIL_BACKUP_*`), validation, opening a store |
| Producers | `internal/backup` | the parts of a snapshot (`Parts`), the `tar.gz` archive, `WriteMail` |
| Restore | `internal/backup` | `RestoreDataDir` (whole server), `mailbox.go` (one mailbox as an import file) |
| Operations | `internal/control` | targets, schedule, retention, runs, recovery key, exclusion, mailbox restore, permissions |
| Front doors | `internal/api`, `internal/mcp`, `cmd/ownmail`, `web/src/modules/backups` | HTTP, admin MCP, `backup`, `backup-target`, `restore`, the Backups page |

See [Backups keep the earlier format unchanged](/decisions/backup-format-kept.md).[^issue-9]

# Parts of a snapshot (frozen)

`ownmail.db` (`VACUUM INTO`), `secret.key`, `mail` (the earlier layout:
`mail.db` via `VACUUM INTO`, `config.json`, `messages/<storage id>/`,
`dav/<storage id>/`, `queue/`, an empty `restored`; without `tmp`,
`trash`, `imports` (upload spools of imports under way, which belong to
single mailboxes), the search index `search.db` (derived, rebuilt after a
restore) and journals) and `tls`. The command line honours the
mailboxes left out in `ownmail.db` like the scheduler. A target chooses `server` (always), `mail` and
`certificates`.[^parts-go] [^issue-9]

# One process, no root

The program OwnMail came from hands backups to a root worker and a child
running as an unprivileged user; OwnMail is one unprivileged process, so the scheduler
is a goroutine of `ownmail serve` (`RunBackups`, a tick every minute):
daily times in local time, one backup at a time, "back up now" first, a
scheduled time marked as taken only once its backup ended (a stop or crash
runs it again at the next start),
prune by retention after each backup, the newest 100 runs per target in
`ownmail.db`, progress in memory. The cache is `<data>/backup-cache`; the
mailbox restore works in `<data>/tmp-restore`.[^control-run]

# Recovery key and targets

One recovery key per server, made with the first target, shown until an
admin confirms it (only to a password sign-in), kept sealed with
`secret.key`. Credentials are sealed too and never come back in answers,
logs or errors (`scrubBackupError`). When a target's settings change with
a secret left empty, the saved one is kept only while it signs in to the
same place (`sameS3Destination`: endpoint, region, bucket, access key id;
`sameSFTPDestination`: address, user, host keys, root); otherwise the
change is refused until the secret is entered again. A target with **another server's**
backups (`restore_only`) has its own sealed key and is only read.[^control-backups]
A failed run (not one cut off by a stop) and a target overdue by its alert
days are mailed to the admins of the whole server
([Mails to administrators](/concepts/notifications.md)).

# Permissions

Read: admins and read-only tokens. Start a backup or test a stored
target: admins and write tokens. Everything else is for people only
(`needPerson`): adding, changing (settings, parts, schedule, keeping) or
removing a target, testing new settings, and leaving a mailbox out —
fewer parts plus keeping one backup would let a token make the next run
prune every mail backup, and a target receives every mailbox and the key.
Recovery key: password sessions only. Restoring a mailbox: people only,
like imports.[^control-backups]

# Restore

* Whole server: `ownmail restore` into a data directory while OwnMail is
  stopped (`ownmail serve` holds a flock on `<data>/ownmail.lock`, the
  restore checks it and the admin socket and holds the lock while it
  writes); never overwrites (`-move-aside`), removes stale journals,
  refuses links leaving their part and snapshots made by a different program (`ErrOtherServerSnapshot`).[^restore-go]
* One mailbox: the messages and `mail.db` of the snapshot are fetched,
  `storage.ReadBackupIndex` reads folders and flags of that mailbox, the
  result is packed as a mailbox export (messages over 1 MB pass through a
  file, so memory stays small) and imported through the mail
  service into a new folder. On a `restore_only` target the mailbox is
  found by address in the snapshot's `mail/config.json` — the migration
  path from another server.[^mailbox-go] [^control-mailrestore]

[^issue-9]: "Issue #9: Backups: format and contract"
[^parts-go]: internal/backup/parts.go
[^control-run]: internal/control/backuprun.go (scheduler and runs)
[^control-backups]: internal/control/backups.go (targets, permissions, recovery key)
[^restore-go]: internal/backup/restore.go
[^mailbox-go]: internal/backup/mailbox.go
[^control-mailrestore]: internal/control/mailrestore.go

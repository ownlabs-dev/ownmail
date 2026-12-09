---
type: Core Concept
title: Sealed secrets and frozen purposes
description: Secrets in ownmail.db are sealed with panzerschrank and <data>/secret.key; the purpose strings keep the names of an earlier version and must never change.
tags: [secrets, security, storage-format]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T17:00:00Z }
sources:
  - id: purpose-relay
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/domainrelay.go
    title: internal/control/relay.go and domainrelay.go (relayPurpose, server-wide and per domain)
  - id: agents
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/AGENTS.md
    title: AGENTS.md, purpose strings and secrets rules
    last_modified: 2026-11-30
  - id: purpose-dkim
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mail.go
    title: internal/control/mail.go (dkimPurpose)
  - id: purpose-apppw
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mailaccounts.go
    title: internal/control/mailaccounts.go (appPasswordKeyPurpose)
  - id: purpose-blocklist
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mailfilter.go
    title: internal/control/mailfilter.go (blocklistPurpose)
  - id: purpose-backup
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/backups.go
    title: internal/control/backups.go (backupCredentialsPurpose, backupKeyPurpose)
  - id: issue-9
    resource: https://github.com/ownlabs-dev/ownmail/issues/9
    title: "Issue #9: Backups: format and contract"
  - id: purpose-hook
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/updates.go
    title: internal/control/updates.go (updateHookTokenPurpose)
  - id: pr-2
    resource: https://github.com/ownlabs-dev/ownmail/pull/2
    title: "PR #2: run on its own with sign-in, administration and DNS records"
---

# Rule

Passwords, app passwords, DKIM private keys, tokens and sessions never
appear in logs, activity entries, API responses after creation or error
messages. The one exception is the one-time setup code (see
[Admins](/concepts/admins-and-sessions.md)).[^agents]

Secrets stored in `ownmail.db` are sealed with
[panzerschrank](https://github.com/ownlabs-dev/panzerschrank) and the key in
`<data>/secret.key`. The purpose passed to `Seal`/`Open` is authenticated
data: **changing it makes existing values unreadable**.[^agents]

# Purpose strings in use

| Constant | Value |
|----------|-------|
| `dkimPurpose` | `ownpanel dkim key` |
| `appPasswordKeyPurpose` | `ownpanel mail app password key` |
| `blocklistPurpose` | `ownpanel blocklist zone` |
| `backupCredentialsPurpose` | `ownpanel/backup/target-credentials` |
| `backupKeyPurpose` | `ownpanel/backup/recovery-key` (the server's recovery key, and that of a target with another server's backups) |
| key file of `ownmail backup-target` | `ownpanel/backup-target/recovery-key` |
| `updateHookTokenPurpose` | `ownmail update hook token` (the deploy hook's token, new in OwnMail) |
| `relayPurpose` | `ownmail relay password` (the password of the relay for outgoing mail, #19, and of a domain's own relay, #179, stored in `mail_domains.relay`) |
| sesam's `twofactor` plugin | `twofactor:<sesam user id>` (an admin's authenticator app key; the name is the plugin's own, OwnMail does not choose it) |
| the same, in the mail service | `twofactor:<sesam user id>` of `mail.db`, sealed with the mail service's own key `<data>/mail/secret.key`, not with `<data>/secret.key` (a mailbox's authenticator app key, see [Mailbox self-service](/concepts/mailbox-self-service.md)) |

[^purpose-dkim] [^purpose-apppw] [^purpose-blocklist] [^purpose-backup] [^purpose-hook]

The backup purposes are the earlier version's for the same values, so
both read them alike ([Backups keep the earlier format](/decisions/backup-format-kept.md)).[^issue-9]
The recovery key itself is never derived from `secret.key`: a backup can
be read with it alone, after the server and its key are gone.

They are kept from an earlier version so values sealed there can be taken
over when such an installation is imported.[^pr-2] A new kind of secret gets a
**new** purpose string, which may say `ownmail`.

See also [Stored-format names](/concepts/stored-format-names.md).

[^agents]: AGENTS.md, purpose strings and secrets rules
[^purpose-dkim]: internal/control/mail.go (dkimPurpose)
[^purpose-apppw]: internal/control/mailaccounts.go (appPasswordKeyPurpose)
[^purpose-blocklist]: internal/control/mailfilter.go (blocklistPurpose)
[^purpose-backup]: internal/control/backups.go (backupCredentialsPurpose, backupKeyPurpose)
[^issue-9]: "Issue #9: Backups: format and contract"
[^purpose-hook]: internal/control/updates.go (updateHookTokenPurpose)
[^pr-2]: "PR #2: run on its own with sign-in, administration and DNS records"

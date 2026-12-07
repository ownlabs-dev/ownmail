---
type: Decision
title: A standalone mail server
description: The mail service left the panel it was built in to run on its own (container, Coolify, systemd) with its own state, sign-in and web interface, and without writing DNS.
tags: [decision, history]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-07T12:00:00Z }
sources:
  - id: issue-1
    resource: https://github.com/ownlabs-dev/ownmail/issues/1
    title: "Issue #1: Run on its own: state, sign-in, web interface, DNS records to enter"
  - id: commit-move
    resource: https://github.com/ownlabs-dev/ownmail/commit/6bba17a
    title: "Commit 6bba17a: the mail service moves into this repository"
  - id: pr-2
    resource: https://github.com/ownlabs-dev/ownmail/pull/2
    title: "PR #2: run on its own with sign-in, administration and DNS records"
  - id: readme
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/README.md
    title: README.md
  - id: agents
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/AGENTS.md
    title: AGENTS.md, "What this is"
    last_modified: 2026-11-30
---

# Decision

The mail service (`internal/mail`), argon2id hashing (`internal/passwd`) and
the mail-program setup (`internal/mailsetup`) were moved out of the panel
program they were built in into this repository, with the module path changed
and stored-format names kept.[^commit-move] OwnMail gets its own state,
administration, web interface and list of DNS records to enter.[^agents]

# Why

So the mail server runs without the panel: as one container (also on
Coolify), or as a systemd service on any server, administered on its own.[^readme] [^issue-1]
The panel's architecture is kept where it worked: a control plane holds
the desired state and pushes it whole over the admin socket, as the panel
did, with no changes to `internal/mail` beyond what running
without the panel needs.[^issue-1]

# What changed against the panel

* No panel users owning domains; admins instead, of the whole server or of some domains ([one admin role](/decisions/one-admin-role.md), later [admins of some domains](/decisions/domain-admins.md)).
* No DNS provider connection; [records are entered by hand](/decisions/never-write-dns.md).
* One process instead of separate services; the mail service's web handler
  is mounted in process.
* Same `/api/mail/...` routes and JSON shapes, minus panel users, sites, DNS
  providers, DNS writing and backup exclusion; plus setup, session,
  settings, admins and activity.[^pr-2]

# Later

Importing an existing mail installation of the panel (rows and mail data)
is planned, not built; the webmail was built in OwnMail (v1.2.0).[^issue-1] [^pr-2] Backups are built, in
the same format, so mail comes over mailbox by mailbox from the panel's
backups ([Backups keep their format](/decisions/backup-format-kept.md)).
That import is why purpose strings and stored-format names must not change.

[^commit-move]: "Commit 6bba17a: the mail service moves into this repository"
[^agents]: AGENTS.md, "What this is"
[^readme]: README.md
[^issue-1]: "Issue #1: Run on its own: state, sign-in, web interface, DNS records to enter"
[^pr-2]: "PR #2: run on its own with sign-in, administration and DNS records"

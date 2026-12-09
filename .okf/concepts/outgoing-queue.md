---
type: Core Concept
title: The outgoing queue for administrators
description: Administrators list the mail waiting to be sent (sender, recipients, attempts, next try, last answer; never content), try it again now per message or per recipient domain, and remove a message with or without a bounce; every log line of a message names its queue id and recipient domain.
tags: [mail, queue, delivery, permissions, logging]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T15:00:00Z }
sources:
  - id: control-mailqueue
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/mailqueue.go
    title: internal/control/mailqueue.go (who sees and changes which message)
  - id: config-queue
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/config/queue.go
    title: internal/mail/config/queue.go (admin socket contract)
  - id: server-queue
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/server/queue.go
    title: internal/mail/server/queue.go (sender domain, handlers)
  - id: queue-admin
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/queue/admin.go
    title: internal/mail/queue/admin.go (retry and remove around running deliveries)
  - id: storage-queueadmin
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/storage/queueadmin.go
    title: internal/mail/storage/queueadmin.go
  - id: issue-176
    resource: https://github.com/ownlabs-dev/ownmail/issues/176
    title: "Issue #176: outgoing queue for administrators"
  - id: docs-usage
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Usage.md
    title: docs/Usage.md, Outgoing mail
---

# The outgoing queue for administrators

Mail to other servers waits in the mail service's queue (rows in
`mail.db`, files under `<data>/mail/queue/`) and is retried for up to 5
days. Administrators see and act on it from the control plane, which
talks to the mail service over the admin socket like everywhere else
([Actor and permission checks](actor-and-permissions.md)).

## What is shown

Per message: the queue id, the envelope sender, the **sender domain**, when
it was queued, the size and its recipients still pending with attempts,
next try and the last answer of the receiving server. Never the content
or the subject. At most 500 messages (the oldest), with the total.

The sender domain is worked out by the mail service: the domain of the
mailbox the message belongs to (its `StorageID`), else the domain of the
envelope sender if it is a configured domain, else empty (forwarded mail
with an SRS sender, delivery reports with the null sender).

## Who may do what

- Admins of the whole server see every message; admins of some domains
  see only messages whose sender domain they manage, with the full
  recipient addresses. Others answer "not found" (`not_queued`), as for
  missing messages. The mail service filters by sender domain on request
  and the control plane checks again.
- Reading is open to access tokens and OAuth programs (`needMailRead`);
  the admin MCP has `list_mail_queue` only.
- Trying again (one message, or all to a recipient domain among those the
  actor sees) and removing are changes (`needMailWrite`: a password
  session or a token with write access) and go to the activity log
  (`mail.queue.retried`, `mail.queue.retried-domain`, `mail.queue.removed`;
  target the sender or the domain, the queue id in the detail).
- No hold and release: blocking a mailbox from sending covers that.

## Around deliveries running at the time

A delivery attempt claims its recipients (their next try moves 30 minutes
ahead). Trying again skips (message, domain) groups being delivered right
now, and forgets that the domain's servers could not be reached
(`queue/domains.go`), so the try really connects; removing refuses with
409 (`queue_busy`) while any of the message's deliveries runs, so a
message is never removed under a delivery that might still send it.
Removing with a bounce sends the sender a delivery status notification
for the pending recipients (status 5.0.0, the last answer in the
diagnostic, `Arrival-Date` the time it was queued), the same way as a
failure.

## Logging

Every log line about a message carries `queue_id`, and the recipient
domain (`domain`, or `domains` where there are several): `queued`,
`deferred` (new: temporary failures, with the next try), `host failed`,
`delivered`, `bounced`, `retry now`, `removed`. Addresses and domains stay
in the log only; error reports never carry log attributes
([Error reports](/decisions/error-reports.md)).

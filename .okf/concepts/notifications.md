---
type: Core Concept
title: Mails to administrators
description: OwnMail mails admins when something needs them (certificate, disk, backups, blocked mailboxes, DNS records, own names' certificates, failed encrypted deliveries, server addresses on blocklists, and the server status problems — mail host records, reverse name, outgoing port 25, relay, queue, ports); a problem is mailed when it starts and weekly while it lasts, kept in the notices table, sent from no-reply at the mail host to the admins it concerns unless they turned it off.
tags: [notifications, mail, backups, dns, operations]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T12:00:00Z }
sources:
  - id: notify-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/notify.go
    title: internal/control/notify.go
  - id: notifyserver-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/notifyserver.go
    title: internal/control/notifyserver.go (problems of the server itself)
  - id: issue-181
    resource: https://github.com/ownlabs-dev/ownmail/issues/181
    title: "Issue #181: mail admins about server problems the status page shows"
  - id: store-notices
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/store/notices.go
    title: internal/store/notices.go (table notices, row in repos.go)
  - id: send-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/server/send.go
    title: internal/mail/server/send.go (POST /send accepts the mail host as sender)
  - id: issue-24
    resource: https://github.com/ownlabs-dev/ownmail/issues/24
    title: "Issue #24: notifications by mail, with the decisions in its comments"
  - id: docs-usage
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Usage.md
    title: docs/Usage.md, Mails to administrators
---

# What is mailed

`RunNotifications` (started by `ownmail serve` next to `Run` and
`RunBackups`) runs a round every hour, right after each backup run and
when the mail service reports a blocked mailbox. A round lists what is
wrong now.[^notify-go] For the whole server: the mail host's certificate
expires within `certWarnBefore` (14 days) or has expired; the mail
service's disk has less than twice the free space it needs to accept mail
(`Status.DiskFreeBytes`, `DiskMinFreeBytes`); a backup target's newest run
failed (not one cut off by a stop); a target had no good backup for longer
than its alert days; a public address of the server is listed in a
sender blocklist, unless mail goes through a relay (`listedProblem`, see
[Checking delivery from outside](/concepts/deliverability-check.md); a
round where no list answered keeps the notice). For a domain: a mailbox the mail service stopped from
sending (`Status.Mailboxes[].Blocked`); DNS records the domain needs
(`MailRecords`, without the mail host's own) missing or
different in `noticeBadChecks` (2) checks in a row, each active domain
checked every 6 hours. Optional records count only for the kinds in
`watchedOptional` (the MTA-STS name and policy id, the own name's CNAME or
A/AAAA records; listed only while the feature is on) and only once a check
found them right (`dnsWatch.right`, in memory); optional records never
entered stay quiet; the certificate of the domain's
[own name](/concepts/own-name-for-mail-programs.md) ending within 14
days; the TLS reports received in the last 3 days count at least 3 failed
connections and at least one in 20 (`tlsProblems`, see
[DNS records to enter](/concepts/dns-records-to-enter.md)).[^notify-go]

The problems of the server itself that the status page shows
(`serverProblems`, issue #181) go to the admins of the whole server, one
notice each: the mail host's own A/AAAA and SPF records (`mail-host`,
`mailHostRecords`, every 6 hours); the reverse name of an IPv4 address
that is not the mail host (`ptr`, `checkPTR`, every 6 hours; a wrong IPv6
name only shows on the status page); outgoing port 25 blocked (`outbound-port`,
through the cached `outbound` check, every 3 hours); the relay not
reachable or refusing the sign-in (`relay`, `RelayChecker.CheckRelay`
signs in without sending, every 50 minutes); the queue holding more than
`noticeQueueMax` (50) messages or one older than `noticeQueueAge` (12
hours) (`queue`, `Status.QueueLength` and `Status.QueueOldest`, which the
mail service reports); a port of the mail service not listening
(`listeners`). With a relay, `ptr` and `outbound-port` count as fine
(receivers see the relay; port 25 is not used). Each has a `problemWatch`:
reported after `noticeBadChecks` (2) checks in a row found it, a check that
could not tell counts for nothing, and a reported one stays until a check
finds it gone; after a start the kind counts as not checked until a check
could tell.[^notifyserver-go]

Notices go out through the server's own outgoing mail, so a notice about
broken port 25 or a broken relay reaches only admins whose address is a
mailbox here until sending works again. Decided on #181: no second
sending path; `docs/Usage.md` says so, and the status page shows the
problem anyway.[^issue-181]

The DNS checks are kept in memory only. A check whose lookups failed and
found nothing wrong changes nothing; a domain reported before stays
reported after a start until a check finds its records right, so a start
does not mail it again.[^notify-go]

# When

Each problem has an id (`certificate`, `disk`, `backup-failed:<target>`,
`backup-overdue:<target>`, `blocked:<storage id>`, `dns:<domain>`,
`own-certificate:<domain>`, `tls:<domain>`, `listed:<address>`,
`mail-host`, `ptr`, `outbound-port`, `relay`, `queue`, `listeners`), kept in the table `notices` with when it was
first and last mailed.[^store-notices] A new problem is mailed at once; one
that lasts again after 7 days (with "since"); one that is over is deleted
without a mail, so it is mailed again if it comes back. A kind that could
not be checked (the mail service did not answer) is not over. What a round
finds goes out as one mail per admin. A notice counts as mailed when
someone got it or nobody was to get it; one whose every mail failed, or
any while there is no mail host name or mail service, is tried again next
round.[^notify-go]

# Who and how

Problems of the whole server go to the admins of the whole server
(`DomainsOnly` false), problems of a domain also to the admins of that
domain, at their sign-in address; never to the postmaster address. An
admin with `NoNotices` (stored on the admin row; `PUT /api/session/notices`,
password session only, activity `admin.notices`) gets none; the web
interface has the switch at `#/admins/notices`, an own page that admins of
some domains may open too. The control plane sends through the mail
service's `POST /send` as `no-reply@<mail host>`: the service accepts a
sender at the mail host's name besides the mail domains, unsigned (the
mail host has no DKIM key; its SPF record, checked on the status page,
covers it).[^send-go] Plain text, in the language the admin chose in the
web interface (`store.Admin.Language`, English until then): a notice is
found once as `phrase`s (`notifytexts.go`) and written in each admin's
language when it is mailed. A link to the page in the administration and
to the switch. Every mail sent is an activity entry `notice.sent` (target
the admin, detail the titles in English).[^notify-go] [^docs-usage]

[^notify-go]: internal/control/notify.go
[^notifyserver-go]: internal/control/notifyserver.go (problems of the server itself)
[^issue-181]: Issue #181: mail admins about server problems the status page shows
[^store-notices]: internal/store/notices.go (table notices, row in repos.go)
[^send-go]: internal/mail/server/send.go (POST /send accepts the mail host as sender)
[^issue-24]: Issue #24: notifications by mail, with the decisions in its comments
[^docs-usage]: docs/Usage.md, Mails to administrators

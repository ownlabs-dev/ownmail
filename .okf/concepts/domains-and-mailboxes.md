---
type: Core Concept
title: Domains, mailboxes, forwarding addresses and organisations
description: "The administered state: mail domains with DKIM keys, mailboxes of three kinds, aliases and distribution groups, and organisations as the sharing boundary."
tags: [mail, domains, mailboxes, organisations]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-09T15:00:00Z }
sources:
  - id: repos-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/store/repos.go
    title: internal/store/repos.go
  - id: docs-groupware
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Groupware.md
    title: docs/Groupware.md, Decisions
  - id: docs-usage
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Usage.md
    title: docs/Usage.md
  - id: api-mail
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/api/mail.go
    title: internal/api/mail.go
  - id: directory-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/mail/directory/directory.go
    title: internal/mail/directory/directory.go
---

# Domains

A mail domain (`mail_domains`, id = the domain) is added inactive and
becomes active once its MX record points at the mail host (the sync loop
checks) or an admin activates it (`POST …/activate`). It has DKIM keys
(`mail_dkim_keys`, private key sealed; one active key per domain through a
unique `ActiveDomain`), an optional organisation and a switch that forbids
AI access for all its mailboxes (`NoMCP`).[^repos-go] [^api-mail]

# Mailboxes

`mailboxes` rows (unique per domain and local part) carry a `StorageID`
(the name of its data in the mail service), the password hash, quota and
send limits, display name, the app-passwords-only switch, `Revision`, and a
`Kind`: personal, shared (no sign-in, used through grants) or resource
(rooms and equipment with a booking policy as JSON). `Admin…At` timestamps
record when an admin last changed a field, so an older event from the mail
service never undoes it.[^repos-go] [^docs-groupware]

Deleting a mailbox leaves a `mail_pending_deletes` row until the mail
service has removed its data.[^repos-go]

# Forwarding addresses

`mail_aliases` (unique per domain and local part) forward to one or more
targets; one with several mailbox targets is a distribution group, and its
`SenderPolicy` limits who may write to it (anyone, the organisation, its
members including outside targets, or `chosen`: the addresses and domains
in `Senders`, at most 100, also outside the organisation). Outside senders
need SPF or DKIM to pass for exactly their domain. `HideFromDirectory` keeps it out of the organisation's directory.
`mailbox_no_forwarding` lists mailboxes whose own filters may not forward
mail.[^repos-go] [^docs-usage]

# Archive

A domain can keep a copy of every message that reaches or leaves one of
its mailboxes for 1–30 years (`ArchiveYears`, with `ArchiveHold` to keep
everything), apart from the mailboxes, in the mail service's
`archive/<domain>/` and its table `archive` (#41). Each copy carries the
time its years ran out when it was made, so turning archiving off or
deleting the domain leaves no copy forever. Looking into it needs a
password session and every look is recorded in the activity log.[^docs-usage]

# Signatures added by the server

`AddSignature` on a domain (store `add_signature`) has the submission
pipeline add the mailbox's own signature (`account_prefs.signature`) at the
end of mail sent from the domain to outside addresses (#163), so mail
programs that only speak SMTP get it too. The From mailbox's signature is
used; the message is changed before DKIM signs it, and only the text parts
(every part of a `multipart/alternative`, the first of any other
multipart), byte for byte leaving the rest. It goes at the very end, also
below quoted text, because the quote's boundary is not recognisable across
programs; signed or encrypted messages, other charsets and messages that
already hold the signature (white space collapsed) are left alone
(`internal/mail/submission/signature.go`).[^docs-usage]

# Addresses with a tag

Mail to `name+tag@domain` goes where `name@domain` goes when the whole
address is neither a mailbox nor an alias, before the catch-all (#178).
Only `+` separates the tag, at its first occurrence. The mail service's
directory does it in one place (`Directory.recipient`), used by `Resolve`,
alias expansion, `Group` (so a group's sender policy and moderators hold
for every tag; sharing with a group compares the exact address),
`MaySendAs` and `SendMode` (a mailbox may send from its own addresses and
aliases with a tag). The recipient as given stays the envelope recipient of
the delivery, so Sieve sees the tag (`subaddress`: `:user`, `:detail`).
`NoPlusAddressing` on a domain (store `no_plus_addressing`, API and MCP
`plus_addressing`, default on) turns it off: then only exact addresses and
the catch-all count.[^directory-go] [^docs-usage]

# Organisations

Every domain stands alone by default; admins group domains into an
organisation. Grants, delegation, calendar and address-book sharing,
free/busy and the directory never cross an organisation, and the mail
service checks it on every access, not only when a share is made.[^docs-groupware]

# Grants and app passwords

`mailbox_grants` give one mailbox rights on another (`MailboxID !=
GranteeID`, checked in Go); `mailbox_group_grants` give the members of an
alias rights on a shared mailbox or resource (#155), pushed as the alias's
address in `config.Mailbox.GroupGrants` and expanded by the mail service's
directory on every load (nested aliases, no catch-all, same organisation,
personal mailboxes only; rights add up with a person's own grant). Making
the mailbox personal drops them. Aliases can have moderators (#154,
`mail_aliases.moderators`, pushed with any policy but anyone): mail from
outside that the policy refuses waits for them in the mail service
(`held/`, table `held`, 7 days, 100 per group, 10 per sender; junk is
never held and is refused when nothing else gets it) instead of being
refused, and the sender is never told. Letting one through keeps it
waiting when a member's mailbox is full (#175). `mailbox_app_passwords` keep a MAC, never the
password. See [Mailbox self-service](/concepts/mailbox-self-service.md).[^repos-go]

[^repos-go]: internal/store/repos.go
[^api-mail]: internal/api/mail.go
[^docs-groupware]: docs/Groupware.md, Decisions
[^docs-usage]: docs/Usage.md
[^directory-go]: internal/mail/directory/directory.go

---
type: Decision
title: No Exchange ActiveSync for now
description: Exchange ActiveSync is currently not planned, because its specifications are not covered by Microsoft's Open Specifications Promise and the patents are licensed in a programme of Microsoft's own; phones and Outlook connect with IMAP, CalDAV and CardDAV.
tags: [decision, groupware, activesync, licensing]
generated: { by: claude-code/claude-fable-5-2, at: 2026-12-06T10:00:00Z }
sources:
  - id: issue-34
    resource: https://github.com/ownlabs-dev/ownmail/issues/34
    title: "Issue #34: Exchange ActiveSync for Outlook and phones"
  - id: docs-groupware
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/Groupware.md#not-doing
    title: docs/Groupware.md, Not doing
  - id: osp-list
    resource: https://learn.microsoft.com/en-us/openspecs/dev_center/ms-devcentlp/1c24c7c8-28b0-4ce1-a47d-95fe1ff504bc
    title: Microsoft Open Specifications Promise, covered specifications
  - id: ms-ashttp
    resource: https://learn.microsoft.com/en-us/openspecs/exchange_server_protocols/ms-ashttp/4cbf28dc-2876-41c6-9d87-ba9db86cd40d
    title: "[MS-ASHTTP] Exchange ActiveSync: HTTP Protocol, rights notice"
---

# Decision

OwnMail does not offer Exchange ActiveSync, and it is not planned for now.
The issue stays open with the label `not planned` so people find the reason
in the issue list; the docs name the reason too.[^issue-34][^docs-groupware]
Mail programs, phones and Outlook connect with IMAP, CalDAV and CardDAV
([Mail service and groupware](/subsystems/mail-service.md)).

# Why

* **No patent promise.** None of the ActiveSync specifications (MS-AS*) is
  on the list of specifications covered by Microsoft's Open Specifications
  Promise (checked 2026-12-04).[^osp-list]
* **The specifications grant no patent licence.** Their rights notice says
  Microsoft has patents that might cover implementations and that
  publishing the documentation grants no licence under them; licences come
  from Microsoft's own programme. Copying the documentation to build an
  implementation is allowed under copyright.[^ms-ashttp]
* **The risk would sit with whoever runs OwnMail.** The project cannot take
  it off the people who host it, least of all those who host it for others.
* **The scope is large.** The binary format, device sign-in, folder and
  content sync for mail, calendar and contacts, push, sending and automatic
  setup, tested against real phones and Outlook: many pull requests, not
  one. This fits [Own mail server in Go](/decisions/own-mail-server-in-go.md)
  only for protocols that are openly specified and free to implement.

# Not checked

* Microsoft's Patent Map: which patents apply to which specification, and
  when they expire.
* The terms of Microsoft's licensing programme. Nobody has asked.
* This is not a legal opinion.

# What would change this

* Written terms from Microsoft that a self-hosted open source server and the
  people running it can meet, or
* the relevant patents expiring.

Record the outcome in the issue first; building needs a new decision here.

[^issue-34]: "Issue #34: Exchange ActiveSync for Outlook and phones"
[^docs-groupware]: docs/Groupware.md, Not doing
[^osp-list]: Microsoft Open Specifications Promise, covered specifications
[^ms-ashttp]: "[MS-ASHTTP] Exchange ActiveSync: HTTP Protocol, rights notice"

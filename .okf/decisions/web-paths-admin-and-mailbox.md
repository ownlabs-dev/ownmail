---
type: Decision
title: "Web paths: /admin for admins, / for mailbox users"
description: "The administration is served at /admin/ and everything else is the area for mailbox users; /api stays."
tags: [decision, web]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-06T18:00:00Z }
sources:
  - id: pr-6
    resource: https://github.com/ownlabs-dev/ownmail/pull/6
    title: "PR #6: mailbox area at /, administration at /admin"
  - id: webui-handler
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/webui/handler.go
    title: internal/webui/handler.go
  - id: http-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/cmd/ownmail/http.go
    title: cmd/ownmail/http.go
  - id: web-agents
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/AGENTS.md
    title: web/AGENTS.md, Two apps
  - id: account-screen
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/src/account/AccountScreen.tsx
    title: web/src/account/AccountScreen.tsx
---

# Decision

* The administration is served at `/admin/` (`https://<mail host>/admin/`),
  talking to `/api/`.
* `/` and every other path the web interface answers is the area for the
  people who use a mailbox: they sign in with address and password and
  manage their own mailbox; the webmail program is at `/mail` (#13).
* `/api/` stays where it was.[^pr-6] [^http-go]

`internal/webui` serves two single-page apps from one Vite build:
`admin/index.html` for paths below `/admin` and `index.html` for the rest,
sharing `/assets/`. Reserved prefixes (`/api`, `/account`, `/dav`,
`/.well-known`, `/mcp`, `/oauth`, the mail-program settings) are never
answered with an app page.[^webui-handler] [^web-agents]

# Why

The mail host's name is the one web address for the people who read mail;
the mail service's account API was written for a page at
`https://<mail host>/`, and the OAuth connect flow for AI programs sends the
browser to `/?connect=<request>`, which the mailbox area answers with its
connect page.[^account-screen] Moving the administration aside gives that
page its natural place.

# Consequences

* The mailbox area (`web/src/account/`) talks only to `/account/api/` with its own client and never to
  `/api/` or the admin session; the two apps never import from each other.[^web-agents]
* The setup code in the log points to `/admin/`.

[^pr-6]: "PR #6: mailbox area at /, administration at /admin"
[^http-go]: cmd/ownmail/http.go
[^webui-handler]: internal/webui/handler.go
[^web-agents]: web/AGENTS.md, Two apps
[^account-screen]: web/src/account/AccountScreen.tsx

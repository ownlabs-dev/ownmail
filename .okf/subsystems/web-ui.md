---
type: Subsystem
title: Web UI
description: Two React apps (the administration at /admin/ and the mailbox area at /), embedded with the webui build tag, with a strict CSP and a reload after an update.
resource: https://github.com/ownlabs-dev/ownmail/tree/main/web
tags: [web, react, ui]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-06T23:00:00Z }
sources:
  - id: web-agents
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/AGENTS.md
    title: web/AGENTS.md
  - id: webui-handler
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/webui/handler.go
    title: internal/webui/handler.go
  - id: api-go
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/api/api.go
    title: internal/api/api.go (BuildHeader)
  - id: client-ts
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/src/shared/api/client.ts
    title: web/src/shared/api/client.ts
  - id: pr-6
    resource: https://github.com/ownlabs-dev/ownmail/pull/6
    title: "PR #6: mailbox area at /, administration at /admin"
  - id: makefile
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/Makefile
    title: Makefile
  - id: pr-4
    resource: https://github.com/ownlabs-dev/ownmail/pull/4
    title: "PR #4: administration in the browser"
  - id: sidebar
    resource: https://github.com/ownlabs-dev/ownmail/tree/main/web/src/app/sidebar
    title: web/src/app/sidebar
  - id: backups-module
    resource: https://github.com/ownlabs-dev/ownmail/tree/main/web/src/modules/backups
    title: web/src/modules/backups
  - id: settings-module
    resource: https://github.com/ownlabs-dev/ownmail/tree/main/web/src/modules/settings
    title: web/src/modules/settings
  - id: mail-page
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/src/modules/mail/MailPage.tsx
    title: web/src/modules/mail/MailPage.tsx (the addresses of the mail pages)
  - id: account-router
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/src/account/router.ts
    title: web/src/account/router.ts
  - id: brand
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/src/app/Brand.tsx
    title: web/src/app/Brand.tsx
  - id: format
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/src/shared/format/index.ts
    title: web/src/shared/format/index.ts
  - id: guide
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/web/src/shared/routing/guide.ts
    title: web/src/shared/routing/guide.ts
---

# Stack and layout

React 19, TypeScript, Vite, ui-sdk and TanStack Query, one stack and
one set of conventions. One Vite build
has two entries:[^web-agents] [^pr-4] [^pr-6]

| Entry | Served at | Code | Talks to |
|-------|-----------|------|----------|
| `admin/index.html` → `src/main.tsx` | `/admin/` (routes in the hash, `/admin/#/domains/…`) | `src/app/` shell, `src/modules/<name>/` per area (`mail`, `status`, `activity`, `settings`, `admins`, `tokens`) | `/api/` |
| `index.html` → `src/account/main.tsx` | `/` and every other page path | `src/account/` (sign-in, account page, connecting AI programs, the mail program at `/mail` in `src/account/mail/`) | `/account/api/` with its own client; the mail program `/jmap/` with the same session |

Both share `src/shared/` and `src/app/global.css`; the mailbox area never
imports from `src/modules/` and the reverse. Admin pages load on demand.[^web-agents]

# Navigation and start page

The administration's sidebar has the mail domains as its families: a rail of tiles ("All domains", "Add", one tile per domain with a
dot for whether it receives mail yet, then the server's own areas, the
account and a toggle for names, remembered per browser) and a column with
the rows of the selected tile. For "All" these are the start page and the
areas of the `main` group with their counts; for a domain its pages, its
mailboxes and its forwarding. Grouping subdomains under their registrable domain, site icons and a
separate family page are left out: a
mail domain stands on its own and its page already is its overview.[^sidebar] [^web-agents]
The start page at `#/` (`src/app/start/`) shows what needs attention, the
server at a glance, the mail traffic of the last 24 hours or 7 days
(totals and one chart of received and sent mail, drawn as inline SVG: the
web interface has no chart library) and, while the server is new, the
first steps.

An admin of some domains (`admin.all_domains` false in the session) gets
no area marked `wholeServer` (status, activity, settings, backups, admins),
neither as a tile nor by address (`modulesFor`, `routeFor`; only a module's
`ownPages`, such as their own `#/admins/two-factor`, stay open), no "Add domain", no update
notice or recovery key check, and a start page with only their domains,
mailboxes, forwarding and storage. Buttons the server refuses them (delete
domain, receive mail now, allow sending, restore, raising limits) are not
shown. Admins choose what someone manages when adding them and with
**Change domains** (`modules/admins/AccessChoice.tsx`). See
[Admins of some domains](/decisions/domain-admins.md).

# Dialogs and pages

A dialog is for something done in passing: a confirmation, something shown
once (a new secret, the recovery key), or one quick change with at most
about three fields and no sections. Anything bigger gets its own page with
an address, as a segment under its area (`ModuleProps.segments`), opened by
a link rather than local state, with Cancel going back: setting something
up, forms that change with a choice, several sections, instructions people
come back to, anything worth linking to or going back from. A single value
already shown on a page is edited inline where possible.[^web-agents]

Backups follow it: adding a place is `#/backups/new?for=backup|restore`, and
each place has `#/backups/<id>` with sections for what is backed up,
schedule and keeping, the connection and removing it (the list links there
with `?section=parts|schedule`, which scrolls once). Saving a new place
replaces the form's address with the place's page, so Back never returns to
a filled form. The recovery key stays a dialog above the pages; while it
waits, only `#/backups` and a place's page may stay in the address.[^backups-module]

Settings follows it without pages, since each of its values already stands
on the page:[^settings-module]

- A single value (name of the mail server, addresses, postmaster address,
  e-mail for certificate notices) shows a **Change** button; the field
  replaces the value in place, Save or Cancel (Escape) bring the value
  back and the focus returns to the button. `?edit=name`, linked from a
  domain that waits for a name, opens the name's field.
- The spam checks (four fields) and how this server updates (method,
  deploy hook address, token, removing the token) are forms that are
  always open in their section, with Save enabled only once something
  differs and "Undo changes" next to it. After saving they start again
  from the saved values (the form's `key` follows them).
- The deploy hook's saved address is never filled in or shown in full,
  even to admins signed in with a password: only its scheme and host,
  since some platforms keep a secret in its path or query. An empty field
  keeps it, like the token. Changing the method still needs a password
  session; the server checks that (`needSession`).

The mail pages follow it. A domain's sub-pages (Addresses, DNS records,
Settings) are reached only through the sidebar, which shows them under the
open domain (on a phone in the drawer); the pages have no tabs of their
own. A sub-page's title names it ("DNS records") and links back to the
domain, and the phone's top bar shows "DNS records · example.com".
Importing mail (`#/domains/<d>/mailboxes/<lp>/import`, `?upload=<id>` to
choose the folders of a file read already), connecting a device
(`…/connect`, `?created=1` right after creating a personal mailbox) and
forwarding (`#/domains/<d>/forwarding/new` and `…/forwarding/<address>`,
the catch-all as `*@<d>`) are pages; their Cancel goes back in the history
when the person came from within the app, otherwise to the page they
belong to. The old `?new=forwarding` and `?forwarding=<id>` addresses are
redirected. A mailbox's display name and an organisation's name are
changed in place; a room's booking rules are a section on its page.[^mail-page] [^sidebar]

# Pages of the mailbox area

The mailbox area has a dark rail at the left like the administration's, in
the same colours (`AccountRail.tsx`): Mail, Calendar, Contacts, Tasks and
Notes, and at its end the account menu (account page, language, signing
out). On a phone the rail is a bar along the bottom. The programs fill the
height next to it (`--app-height`).

The mailbox area keeps its pages in the path, not the hash (the server
answers every page path with its app): `/` is the account page, whose
groups stay anchors (`/#account-mail`, `/#account-sign-in`,
`/#account-sharing`, `/#account-rules`); a filter rule has a page of its
own at `/rules/new` or `/rules/<place in the list, from 1>`, plus
`?mailbox=<address>` for a mailbox the person manages. `router.ts` is a
small router on `history.pushState`: opening a page first gives the
account page's entry the group's anchor (and the mailbox shown), so the
browser's back button and Cancel return to the list; a page opened by its
address leaves to the group with `replaceState`. The rule page loads the
filters itself and saves the rule at once; the list saves moving and
deleting at once too (there is no separate "save filters" step any more).
The display name is changed inline at the top of the account page.
Dialogs stay for confirmations, things shown once (a new app password) and
quick changes of a few fields (password, app password, sharing).[^account-router]

# Serving

`make build` builds `web/` into `internal/webui/dist` and then
`bin/ownmail` with `-tags webui`, which embeds both apps (`index.html`,
`admin/index.html`, `assets/`). Without the tag `/` answers a short note
and the API still works.[^makefile] [^webui-handler]
Every answer carries a strict Content-Security-Policy (`script-src 'self'`,
no inline script, `frame-ancestors 'none'`); unknown page paths get the matching app's index
so deep links survive a reload; reserved prefixes (`/api`, `/account`,
`/dav`, `/mcp`, …) are never answered with an app page.[^webui-handler]

# Brand

The mark is a rounded square with a round cut-out holding two bars (server
slots). `Brand.tsx` draws it inline with `fill="currentColor"`, so it
follows light and dark. In the administration it stands at the top of the
desktop sidebar's rail (the mark one tile wide, the wordmark beside it while
the names show, a link to the start page) and in the phone's top bar; the
phone's drawer has none of its own. `BrandMark` alone stands next to the server's name
in the mailbox area. The wordmark "OwnMail" next to it is Manrope
ExtraBold (800, `letter-spacing: -0.03em`), the only text in that font:
one WOFF2 file with Latin letters only, served by OwnMail itself
(`src/app/fonts/`, with its SIL Open Font License), so the CSP's
`font-src 'self'` is enough and no font is loaded from elsewhere. The rest
of the interface keeps the system font. `public/favicon.svg` switches
between the dark and the light mark with the browser's colour scheme;
`favicon.ico` and `apple-touch-icon.png` sit next to it. The brand colours
are anthracite `#141820` and warm white `#F7F7F2`; the README shows the
mark from `docs/images/ownmail-icon-{dark,light}.svg`.[^brand]

# Dates and times

Dates and times follow the browser's locale everywhere (a German browser
gets `02.12.2028` and `18:00`, an American one `Dec 2, 2028` and
`6:00 PM`): only the helpers in `src/shared/format/` format them, never a
fixed locale. A time next to a weekday takes the locale's own hour cycle,
so it reads the same as a time alone. The words around them are in the
interface's language (see [Languages of the web interface](/conventions/languages.md)). Tests
pass a locale and a time zone.[^format]

# Links to the documentation

Links for what can't be done in the interface (restoring a whole server,
updating by hand, scripts with access tokens) go to the page of the
project's GitHub wiki, which is copied from `docs/`
([Documentation](/conventions/documentation.md)), built by
`guideHref()`.[^guide]

# Reload after an update

Every API answer carries `X-Ownmail-Build`; when it changes the page
reloads itself, but holds the reload back while something shown only once
(a new app password) is on screen.[^api-go] [^client-ts]

See [Web paths](/decisions/web-paths-admin-and-mailbox.md).

UI text rules: [UI text](/conventions/ui-text.md).

[^web-agents]: web/AGENTS.md
[^format]: web/src/shared/format/index.ts
[^guide]: web/src/shared/routing/guide.ts
[^pr-4]: "PR #4: administration in the browser"
[^makefile]: Makefile
[^webui-handler]: internal/webui/handler.go
[^api-go]: internal/api/api.go (BuildHeader)
[^client-ts]: web/src/shared/api/client.ts
[^pr-6]: "PR #6: mailbox area at /, administration at /admin"
[^sidebar]: web/src/app/sidebar
[^backups-module]: web/src/modules/backups
[^settings-module]: web/src/modules/settings
[^mail-page]: web/src/modules/mail/MailPage.tsx (the addresses of the mail pages)
[^account-router]: web/src/account/router.ts
[^brand]: web/src/app/Brand.tsx

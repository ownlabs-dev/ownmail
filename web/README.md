# OwnMail web

OwnMail in the browser: React 19, TypeScript, Vite and ui-sdk. Two apps from one build, sharing code, styles
and the files below `/assets/`:

- **the administration** at `/admin/` (`admin/index.html`, `src/main.tsx`, `src/app/`, `src/modules/`), for the
  people who run the server, through `/api/`;
- **the mailbox area** at `/` (`index.html`, `src/account/`), where mailbox users sign in with their address and
  password and manage their own mailbox, through the mail service's own API `/account/api/`.

## Run

```sh
npm ci
npm run dev      # http://localhost:5173 (mailbox area) and /admin/, forwards /api and /account/api to http://127.0.0.1:8080
```

Start `ownmail serve -listen 127.0.0.1:8080 …` first (see [CONTRIBUTING.md](../CONTRIBUTING.md#run-it-locally)). The mailbox area only works under the
mail server's name and over HTTPS (its sign-in is refused otherwise), so try it against a built `bin/ownmail` behind
an HTTPS proxy rather than the dev server.

## Build and check

```sh
npm run build    # type check, then bundle into ../internal/webui/dist
npm run lint
npm test -- --run
```

`make build` in the repository root runs the build and then builds `bin/ownmail` with the app embedded.

## Pages

`internal/webui` serves `admin/index.html` for every address below `/admin` that is not a file and `index.html`
for every other one, except the paths other parts of OwnMail answer (`/api`, `/account`, `/dav`, `/.well-known`,
`/mcp`, `/oauth`, `/mail/config-v1.1.xml`, `/autodiscover`).

### Administration (`/admin/`)

| Address | Page |
|---------|------|
| `#/domains` | the domains (the start page; `?new=1&domain=…` opens the add dialog) |
| `#/domains/<domain>` | its mailboxes and forwarding; `/dns` the records to enter with their check state; `/settings` AI access, organisation, delete |
| `#/domains/<domain>/mailboxes/<local part>` | one mailbox: password, devices and app passwords, sharing, out-of-office and forwarding, AI access, import and download |
| `#/organisations` | organisations, the groups of domains whose mailboxes may share |
| `#/status` | the mail service and the checks other mail servers see |
| `#/activity` | what administrators and the mail server did |
| `#/settings` | name of the mail server, its addresses, postmaster, spam checks, certificate (`?edit=name` opens the name) |
| `#/admins` | who can sign in here |

Before anyone is signed in, the administration shows the first-run setup (while the server has no administrator; it asks
for the setup code from the server's log) or the sign-in. Every request that changes something carries the
`X-Ownmail-Request` header (see `src/shared/api/client.ts`). The sign-in links to the mailbox area.

### Mailbox area (`/`)

One page after signing in with the mailbox address and password (app passwords don't work here): name and storage,
password, devices and app passwords (with the settings to type into mail programs and the setup for Apple devices),
out-of-office, forwarding (where the administration allows it) and filters, sharing the mailbox and mailboxes the
person may use, calendars and address books (sharing, import, download), AI programs, sign out. `/?connect=<request>`
is where an AI program sent by address asks to be connected. **Mail** (`/mail`, `src/account/mail/`) is the mail
program: `/mail/<account>/<folder>[/<message>]?q=` and `/mail/compose?account=…&reply|forward|draft=…`, loaded
on demand, talking JMAP to `/jmap/` with the same session; messages are shown in a sandboxed frame from
`/jmap/view/…`. Every request that changes something carries the
`X-Ownmail-Request` header (the same as the administration's) the mail service expects (`src/account/api.ts`). The sign-in links to the
administration.

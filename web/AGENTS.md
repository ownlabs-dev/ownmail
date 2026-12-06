# web

OwnMail's web interface: React 19 + TypeScript + Vite, built with ui-sdk. Same stack, versions and
conventions throughout.

## ui-sdk

Before using ui-sdk, read `node_modules/@ui-sdk/react/docs/llms.txt`. To build a new component, also
search `node_modules/@ui-sdk/react/docs/core.md` by heading, and read `rendering.md` next to it.

## Two apps

One Vite build with two entries (`build.rolldownOptions.input` in `vite.config.ts`), served by
`internal/webui`:

- `admin/index.html` → `src/main.tsx`: the administration at `/admin/`, talking to `/api/`. Its routes stay
  in the hash (`/admin/#/domains/…`).
- `index.html` → `src/account/main.tsx`: the mailbox area at `/` (`src/account/`), talking only to the mail
  service's `/account/api/` with its own client (`src/account/api.ts`, header `X-Ownmail-Request`), never
  to `/api/` or the admin session. It only works under the mail server's name over HTTPS.

Both use `src/shared/` and `src/app/global.css`; the account area never imports from `src/modules/`, and
modules never import from `src/account/`. Asset paths are absolute (`/assets/…`), shared by both apps. Links
between the two are plain `<a href="/admin/">` and `<a href="/">`.

## Structure

- `src/app/` is the administration's shell: sidebar, routing, the setup and sign-in screens, global styles.
- `src/account/` is the mailbox area (sign-in, the account page, connecting AI programs).
- `src/shared/` holds code every module may use: `api/` (API client), `query/` (data loading, see
  below), `session/` (the signed-in admin, `useSession()`, password rules), `format/` (dates and
  times, see below), `routing/` (`guideHref()` for links to the documentation in `docs/`), `hooks/`, `ui/` (small UI pieces and the inline icons; there is no icon library),
  `settings/` (the mail server's settings and its health checks, used by Settings, Server status and
  the records of a domain), `mailrules/` and `sharing/` (out-of-office, forwarding and sharing rights).
- `src/modules/<name>/` is one area. A module exports `PanelModule`s from its `index.ts`, listed in
  `src/modules/registry.ts`. Modules never import from each other. `mail` holds Domains and
  Organisations; `status`, `activity`, `settings`, `admins` and `tokens` one area each.
- Pages load on demand: `PanelModule.page` is a loader,
  `() => import('./MailPage.tsx').then((page) => page.MailPage)`, rendered through `ModulePage`
  (`src/app/ModulePage.tsx`), which shows the loading state and, if the download fails (for example
  after an update), an error with a reload action. Keep `index.ts` light and never import a page
  there statically.

## Navigation

The sidebar (`src/app/sidebar/`) is a dark rail of tiles and a column next to it. The rail
starts with OwnMail's mark (the wordmark shows with the names; a link to the start page), then has
"All domains" and "Add", one tile per domain (initials, a colour of its own and a dot:
receives mail, or waits for its mail records; right-click or Shift+F10 for its menu) in a list that
scrolls, and at the bottom the areas of the `server` group, the account menu and the toggle that shows
names next to the tiles (`[`, remembered in the browser, `railPrefs.ts`). The column shows the rows of
the selected tile: for "All" the start page and the areas of the `main` group with their counts
(`useCount`), for a domain its pages, mailboxes and forwarding (`modules/mail/sidebar.ts`). Which tile a
page belongs to is decided in `selection.ts`. On a phone the sidebar is a drawer behind a menu button
and the top bar shows the brand and the page's title (the drawer has no brand of its own). The start page at `#/` is `src/app/start/`. Sub-pages keep their
place in the address as a segment (`/admin/#/domains/example.com/dns`) and are reached through the sidebar only; the page heading names the sub-page, so no
tabs repeat what the sidebar already shows.

The mailbox area (`src/account/AccountRail.tsx`) has a rail in the same colours: OwnMail's mark, Mail,
Calendar, Contacts, Tasks and Notes (picture and name), and at its end the round face with the account
menu (account page, language, signing out). On a phone it is a bar along the bottom. The programs fill the
height beside it (`--app-height`, set on `.account`).

## Dates and times

Dates and times follow the browser's locale (a German browser gets `02.12.2028` and `18:00`, an
American one `Dec 2, 2028` and `6:00 PM`), everywhere: format them only with the helpers in
`src/shared/format/` (`formatDate`, `formatDateTime`, `formatTime`, `formatWeekday`,
`formatWeekdayTime`), never with `Intl.DateTimeFormat` or `toLocale…String` and a fixed locale. The
words around them are in the interface's language (see Languages). Tests pass `{ locale, timeZone }` to the helpers.

## Languages

The interface is in English or German (#26): `react-intl` with FormatJS.
`src/shared/i18n` has the setup.

- **Every text people see** is written in English in the call, never as a bare string:
  `t({ defaultMessage: 'Delete {name}?' }, { name })` in components and plain functions alike, and
  `<FormattedMessage defaultMessage="<b>{name}</b> wants …" values={{ b: (c) => <strong>{c}</strong> }} />`
  when parts are elements. Add a `description` (English, for translators) when the text alone is
  ambiguous ("From" as a filter field); never write an `id`: the build (`@formatjs/unplugin` in
  `vite.config.ts`) gives each text the hash of text and description.
- **Never at module level**: a `const LABELS = { read: t(…) }` is evaluated once, in English. Use a
  function, or `defineMessages` and `t(LABELS[key])` at the use.
- **Whole sentences**, with placeholders, plurals and selects in ICU form
  (`{count, plural, one {# entry} other {# entries}}`, `{mailbox, select, none {Your mail} other {…}}`),
  never sentences glued from pieces; spaces at the start or end of a text are dropped, so put them
  outside. Labels inside a sentence go through `inSentence(label)` (lower case in English only).
- **Catalogs:** `npm run i18n:extract` writes `src/shared/i18n/lang/en.json`; `lang/de.json` is kept by
  hand, informal (du), no machine translation. `i18n.test.ts` fails when a text has no German
  translation or a translation loses or invents a placeholder; CI runs `npm run i18n:check`
  (the extracted catalog is up to date).
- **Choosing the language:** the switch (`LanguageSwitch` on the sign-in and setup screens, a choice in the
  account menus of the administration and of the mailbox page) is kept in the browser (`ownmail.language`); without a choice the browser's languages
  decide (German, else English). Changing it draws the interface again.
- **Texts from the server** come in English with a stable `code` and named `params`: the web words the
  codes it knows (`src/shared/servertexts`, `serverText`) and keeps the English text for others. Error
  answers of both APIs do this, and so do the notes on DNS records (`note_words`) and the details of
  health checks (`detail_words`), shown with `wordsText`. A Go test writes `servertexts/*.json` with
  every code and its English text, and `servertexts.test.ts` fails when a code has no message or a
  message other values. The details of some activity entries are English for now.
- **Mails** the server writes follow the language stored for the signed-in person (admin row, mailbox
  preferences in `mail.db`); `useKeepLanguage` saves it from the admin's sidebar and the mailbox page.
  Their texts are Go catalogs (`internal/lang`), not these catalogs. Details the server records in a fixed shape (limits, tokens,
  forwarding, imports) are read and put into words in `modules/activity/sentences.ts`.
- **Lists** go through `currentIntl().formatList` ("a, b and c" in German, "a, b, and c" in English),
  numbers through `{count, number}` or `toLocaleString(currentIntl().locale)`, never a fixed `'en'`.
- **Words for screen readers** after a button label (`<span className="visually-hidden">`) are their own
  message with a description (`'of {address}'`); when the hidden part sits inside a sentence, write the
  whole sentence with a tag (`'Leave<hidden> {address}</hidden> out of backups'`). A toast or sentence
  is never put together from a phrase of another message: German needs the whole sentence to agree.
- **Areas and module labels** are getters (`AREA`, `ADD`, `PanelModule.label`), so each read is in the
  current language.

## Data

Pages load server data with `useQuery` from `src/shared/query` (never import
`@tanstack/react-query` directly). Keys are arrays starting with the area (`['mail', 'domains']`);
one key always means the same loader, so put shared keys next to the loader. Poll with
`refetchInterval`, not timers. Failures are not retried: show `ErrorState` with
`onRetry={() => query.refetch()}`.

Changes go through `useMutation` in the component, one mutation per action, awaited with
`mutation.mutateAsync(variables)` so buttons and dialogs show the busy state. **Every change
refreshes by itself**, also a failed one: don't refetch after a change. `meta: { slow: true }` marks
queries looked up outside OwnMail (DNS answers, health checks): changes don't wait for them.
`meta: { changesNoData: true }` on a mutation that alters nothing on the pages (signing out).

A change started from a button or a confirmation shows its failure as a toast:
`meta: { errorToast: true }`, awaited with `wentThrough(mutation.mutateAsync(v))`. A 502 the server
marks `not_applied` ("saved, but the mail server hasn't taken it over yet") is a warning. Changes made
in a form show the failure next to the fields. Mutations don't keep their variables or answers
(`gcTime: 0`), since they can hold passwords; show a secret a change returns from component state.

## Names, actions and headings

- Area names come from `AREA` in `src/shared/areas`, add buttons from `ADD` ("Add …").
- **Delete** destroys (a mailbox, a domain, an app password); **Remove** only takes away access (an
  administrator). The confirm button names the thing ("Delete mailbox").
- The page title is the only `h1` (`PageHeader`). Lists live in a `Section` (`h2`) with row titles
  as `h3`.

## Dialog or page

A dialog is for something done in passing: a confirmation, something shown once (a new secret, the recovery
key), or one quick change with at most about 3 fields and no sections. Anything bigger gets its own page with
an address: setting something up or creating something with more fields, forms that change depending on a
choice, several sections, instructions people come back to, or anything they would want to link to or go back
from. Add it as a segment under the area, opened by a link rather than local state, with Cancel going back.
Editing a single value already shown on the page happens inline where possible.

Example: backups. `#/backups/new?for=backup|restore` adds a place, `#/backups/<id>` changes one in sections
(what is backed up, schedule and keeping, connection, remove); the recovery key stays a dialog.

## Rules

- Text shown to people describes what happens for them. No library, protocol or implementation
  names in labels, titles, hints or messages. "Cache time", not "TTL". Record types (MX, TXT) stay,
  since people type them at their DNS provider.
- Light and dark (follows the system), desktop and 375 px wide.
- Passwords and app passwords are never written to storage or logs.
- The build output goes to `../internal/webui/dist` (`index.html`, `admin/index.html`, `assets/`), which the
  Go binary embeds with `-tags webui`.

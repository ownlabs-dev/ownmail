# AGENTS.md

Guidance for AI coding agents (and people) working on OwnMail. The web
interface has its own rules in [`web/AGENTS.md`](web/AGENTS.md); read both
when you touch `web/`. User documentation lives in [`docs/`](docs/README.md)
and is copied to the [GitHub wiki](https://github.com/ownlabs-dev/ownmail/wiki).
Project knowledge for maintainers (architecture, vocabulary, conventions
and why decisions were made) is in [`.okf/`](.okf/index.md); see
[Project knowledge](#project-knowledge-okf).

## What this is

OwnMail is a self-hosted mail server in Go (SMTP, submission, IMAP,
ManageSieve, CalDAV/CardDAV, an MCP endpoint per mailbox, and one for the
administration at `/api/mcp`). Its mail service started inside an earlier
program, where a panel held the desired state and pushed it to the mail
service over an admin socket (`internal/mail/config`). OwnMail is
standalone: it has its
own state, administration, web interface and the list of DNS records the
person enters at their DNS provider. It never changes DNS itself.

`ownmail serve` is one process: the mail service (`internal/mail/server`)
with its admin socket in `<data>/run/admin.sock`, and the control plane
(`internal/control`), which keeps the desired state in `<data>/ownmail.db`
and pushes the complete configuration to the mail service through
`internal/mail/config`.

## Layout

```
cmd/ownmail/          entry point: serve, version, admin reset-password, backup, backup-target, restore; flags with OWNMAIL_* env
scripts/              release version and notes from Conventional Commits (next-version.sh, commit-type.sh), the wiki from docs/ (wiki.sh)
internal/control/     the single place where operations and permission checks live
internal/api/         the administration HTTP API, one file per area (mail routes below /api/mail/...)
internal/mcp/         the administration for AI programs at /api/mcp (tools on top of internal/control, access tokens)
internal/store/       data in ablage repositories (repos.go): admins, sessions, mail state, settings
internal/backup/      backups: the parts of a backup, the archive, restoring a data directory, one mailbox from a snapshot;
                      repo/ is the encrypted format on a target (frozen), target/ the target settings (depot)
internal/dns/         DNS lookups only (authoritative nameservers); OwnMail never writes DNS
internal/webui/       serves the embedded web interface (build tag webui; dist/ is built from web/)
web/                  the web interface: React + Vite (see web/AGENTS.md)
internal/updates/     releases from GitHub, versions, the files shared with the update container
internal/updater/     `ownmail updater`: the update container (Docker Engine API over the socket)
internal/errorreports/ anonymous error reports (Sentry), only when chosen; an allowlist of fields (.okf decisions/error-reports)
internal/timeouts/    time limits of the HTTP server
internal/mail/        the mail service (server/ is the process, config/ the pushed configuration)
internal/mailsetup/   how mail programs connect, Apple setup profile
internal/passwd/      argon2id hashing
deploy/               running OwnMail: install.sh (checks the server, installs with Docker), systemd, Coolify (deploy/coolify/)
docker-compose.yml    OwnMail with Caddy in front, for any Docker server
docs/                 user documentation (usage, running it, reference of flags and paths, architecture, groupware), copied to the wiki; images/ has the screenshots
.okf/                 project knowledge bundle (Open Knowledge Format), see below
CONTRIBUTING.md       building, testing, running it locally; SECURITY.md: reporting vulnerabilities
.claude/skills/       agent skills for this repository (okf, okf-validate)
```

## Rules that are easy to break

- **Permissions are checked only in `internal/control`.** Every operation
  takes the acting `Actor`; the API and the MCP tools only translate.
  Admins manage either the whole server or only chosen mail domains; for
  the latter, other domains and everything in them answer "not found", and
  everything about the server (admins, settings, backups, updates, adding
  or deleting domains) is refused. An admin's access token acts as them,
  narrowed to reading with access "read", and never manages tokens, admins
  or passwords; a program connected to `/api/mcp` with OAuth
  (`control/oauth.go`, `Via` `oauth`) is treated the same way. Mailbox
  owners never act through the API; they use the mail service's
  self-service (`/account/api/`).
- **Schema changes** are changes to the row structs in
  `internal/store/repos.go`; ablage only adds tables, fields and indexes.
  No joins: batch-load related rows.
- **Purpose strings of sealed secrets are frozen.** DKIM keys, the app
  password key and blocklist access keys are sealed with panzerschrank and
  `<data>/secret.key`; their purposes (`"ownpanel dkim key"`,
  `"ownpanel mail app password key"`, `"ownpanel blocklist zone"`) are names
  kept from an earlier version so values sealed there can be taken over. The deploy hook's
  token uses `"ownmail update hook token"`, the relay password
  `"ownmail relay password"`. Never change them.
  Admins' authenticator app keys are sealed by sesam's `twofactor` plugin
  under its own name (`twofactor:<sesam user id>`); mailboxes' the same way
  in `mail.db`, but with the mail service's own key `<data>/mail/secret.key`
  (never `<data>/secret.key`; losing it locks the second step until an admin
  turns it off).
  The same holds for the backups' purposes (`"ownpanel/backup/target-credentials"`,
  `"ownpanel/backup/recovery-key"`, `"ownpanel/backup-target/recovery-key"`),
  and for the HMAC label of sending keys, `"ownmail sending key\x00"`
  (`config.AppPasswordMAC`): it differs from the app passwords' label on
  purpose, so a sending key that lost its `SendOnly` flag stops working
  instead of reading mail.
- **The backup format is frozen.** `internal/backup/repo` is the
  format v1 of an earlier version, unchanged (`testdata/v1` pins it; its
  strings keep that version's name because they name the format), and the parts of an OwnMail snapshot
  (`ownmail.db`, `secret.key`, `mail`, `tls`) are stored data too (#9).
  Changes need a design review on an issue first.

- **Stored formats keep their old names.** Strings such as
  `urn:ownpanel:sync:`, `urn:ownpanel:directory:`, the HMAC labels (`"ownpanel app password\x00"`,
  `"ownpanel mcp grant\x00"`, `"ownpanel loop\x00"`, `"ownpanel directory\x00"`),
  the directory card ids `ownpanel-directory-<id>`, `ownpanel-mail-export` and
  `-//ownpanel//calendar//EN` are part of data and client caches that
  already exist. Never rename them, or existing mailboxes moved from
  the earlier version break (app passwords stop working, calendar programs
  resync). The same holds for the Apple profile's `ownpanel.mail.`
  identifiers and the part name `ownpanel.db` in other servers' backups.
- **Visible names were renamed with a way back.** The mail headers
  `X-Ownmail-Score` and `X-Ownmail-Loop`, the generated Sieve script
  `ownmail` (settings line `# ownmail:settings `) and the calendar values
  `X-OWNMAIL-*` replaced `X-Ownpanel-Score`, `X-Ownpanel-Loop`, `ownpanel`
  (`# ownpanel:settings `) and `X-OWNPANEL-*`. Only the new names are
  written; the old ones keep being read and must stay: incoming
  `X-Ownpanel-Score` is still removed (`filter.IsScoreHeader`), marks in
  `X-Ownpanel-Loop` still count, `X-OWNPANEL-*` values are read and
  written back under the new name (`sched.ownParam`, `isOwn`), and the mail
  service renames `ownpanel` scripts at start
  (`Server.renameRulesScripts`, `rules.Upgrade`); `include "ownpanel"`
  finds the renamed script (`deliver`). Docs in `docs/` name only
  the new names.
- **Untrusted input** is everything from the network and every uploaded
  file. Keep size limits, strict parsing and `os.Root`; never shell out
  with user input.
- **Secrets** (passwords, app passwords, DKIM private keys, tokens, sessions) never
  appear in logs, events, API responses after creation or error messages.
  The one exception is the one-time setup code, printed to the log on
  purpose (it is useless once the first admin exists).
- **Error reports** are built from an allowlist (`errorreports.Report`);
  never add a message text, an address, a host name or request data to
  them. A log record at level Error becomes a report when they are on, so
  keep Error for failures inside OwnMail, not for bad input from outside.
- **New dependencies** need a good reason; prefer the standard library. Pin
  GitHub Actions to commit SHAs with a version comment.
- **UI text** describes the effect for the person, never the technology.
- **Updates** come only from releases of ownlabs-dev/ownmail and the image
  `ghcr.io/ownlabs-dev/ownmail` by digest (`internal/updates/source.go`).
  Only the `e2etest` build tag may change that, for tests; never weaken the
  checks in `internal/updater`. Updating and changing how it is done need a
  password session (`needSession`), never an access token.

## Commands

```sh
make test                      # go vet + go test
go test -race ./...            # what CI runs
cd web && npm ci && npm run lint && npm test -- --run && npm run build
make build                     # web build, then bin/ownmail with -tags webui
uv run .claude/skills/okf-validate/scripts/okf_validate.py .okf --strict  # the .okf bundle (Python 3.11+, uv)
scripts/ci-changes_test.sh && scripts/commit-type_test.sh && scripts/next-version_test.sh && scripts/wiki_test.sh && deploy/install_test.sh  # the CI, release and wiki scripts
scripts/next-version.sh notes.md   # the next version and its notes (what a release would publish)
docker build -t ownmail:test . && scripts/upgrade-test.sh ghcr.io/ownlabs-dev/ownmail:<previous> ownmail:test  # the update from the previous release
scripts/update-e2e-test.sh     # "Update now" end to end: update container, local registry, rollback (Docker, curl, jq)
```

Node comes from nvm on the maintainer's machine: load it first
(`export NVM_DIR="$HOME/.nvm"; . "$NVM_DIR/nvm.sh"`). The web interface has
its own rules in [`web/AGENTS.md`](web/AGENTS.md); read both when you touch
`web/`. For UI changes, run `bin/ownmail serve` (see [CONTRIBUTING.md](CONTRIBUTING.md#run-it-locally)) and
click through the flow in a browser, light and dark, desktop and 375 px.

## Documentation

Update the page in [`docs/`](docs/README.md) (and the README where it
covers the same) in the same PR as the behaviour it describes. Never edit
the [wiki](https://github.com/ownlabs-dev/ownmail/wiki) itself: the `wiki`
workflow copies `docs/` there on every push to `main` and overwrites it
(`scripts/wiki.sh`: `README.md` becomes `Home`, links between pages lose
`.md`, links out of `docs/` point at the repository). Links within `docs/`
stay relative (`Usage.md#…`, `../deploy/…`) so they work in both places.

## Project knowledge (.okf)

[`.okf/`](.okf/index.md) is a knowledge bundle in the
[Open Knowledge Format](https://github.com/GoogleCloudPlatform/knowledge-catalog/tree/main/okf):
one markdown file per concept, with YAML frontmatter. It explains the
architecture, the vocabulary, the conventions and the reasons behind
decisions, and links to the code, this file and `docs/`. When the bundle and
the code disagree, the code and this file win; fix the bundle.

- **Read** `.okf/index.md` first when you start on an unfamiliar area, then
  follow links only into what the task needs.
- **Keep it current:** a PR that changes a rule, a decision, a stored format
  or how a subsystem works updates the matching concept in the same PR (new
  `generated` date, `sources`, a dated line in `.okf/log.md`). Retired
  concepts get `status: deprecated` instead of being deleted.
- **Public repository:** no names of people, customers or private projects,
  no internal ids or local paths, and no security findings that are not
  fixed yet.
- **Tools:** the skills in `.claude/skills/` (`okf` to write and maintain,
  `okf-validate` to check; see `.claude/skills/README.md`). Before
  committing changes to the bundle run
  `uv run .claude/skills/okf-validate/scripts/okf_validate.py .okf --strict`;
  CI runs it too (job `okf`).

## Git

- `main` is protected: pull requests only, merged with a merge commit.
- Conventional Commits for every commit and PR title (the `commits` check
  enforces it); release versions are computed from them.
- Releases are made by hand: the `release` workflow from `main`
  (`dry-run` first). Never push a `v*` tag or publish a release yourself;
  the maintainer decides when a version goes out (docs/Releases.md).
- Done means tested end to end; say explicitly what could not be tested.

# Contributing to OwnMail

Thanks for wanting to help. A few things make it easier for everyone:

- **Open an issue first** for anything bigger than a small fix, so we can
  agree on the approach before you spend time on it. Changes to stored
  formats (the backup format, sealed secrets, names kept from an earlier version)
  always need a design discussion on an issue first.
- **Read [AGENTS.md](AGENTS.md).** It has the rules that are easy to break
  (where permissions are checked, what must never be renamed, how untrusted
  input and secrets are handled), for people and AI coding agents alike.
  The web interface has its own in [web/AGENTS.md](web/AGENTS.md).
- **Conventional Commits** for every commit and the pull request title
  (`feat: …`, `fix: …`, `docs: …`); the `commits` check enforces it, and
  release versions are computed from them ([docs/Releases.md](docs/Releases.md)).
- **Docs in the same pull request:** update the page in [`docs/`](docs/README.md)
  (the [wiki](https://github.com/ownlabs-dev/ownmail/wiki) is copied from it
  after the merge; don't edit the wiki itself)
  that describes the behaviour you change, and the matching concept in
  [`.okf/`](.okf/index.md) when a rule, a decision or how a subsystem works
  changes (see [AGENTS.md](AGENTS.md#project-knowledge-okf)).
- **Text in the interface** says what something does for the person, not
  which technology is behind it.
- Security problems go through [SECURITY.md](SECURITY.md), never a public
  issue.

## Build and test

You need Go (the version in [`go.mod`](go.mod)) and Node.js for the web
interface.

```sh
make test                      # go vet + go test
go test -race ./...            # what CI runs
cd web && npm ci && npm run lint && npm test -- --run && npm run build
make build                     # web build, then bin/ownmail with the web interface built in
uv run .claude/skills/okf-validate/scripts/okf_validate.py .okf --strict  # the .okf bundle (Python 3.11+, uv)
scripts/ci-changes_test.sh && scripts/commit-type_test.sh && scripts/next-version_test.sh && scripts/wiki_test.sh && deploy/install_test.sh  # the CI, release and wiki scripts
scripts/update-e2e-test.sh     # "Update now" end to end with Docker (needs curl and jq)
```

`make build` builds the web interface into `internal/webui/dist` and then
`bin/ownmail` with the `webui` build tag, which embeds it. A plain
`go build ./cmd/ownmail` leaves the web interface out and answers a short
note instead. Working on the web interface itself: [web/README.md](web/README.md).

`scripts/update-e2e-test.sh` builds two images from your checkout with the
build tag `e2etest` (Dockerfile build argument `GO_TAGS`), starts the older
one from `docker-compose.yml` with the update container, and has an admin
update it over the API from a local registry and a fake release list:
once to a release that never becomes healthy (it goes back), once to a
good one. It removes everything it started; the workflow `update-e2e` runs
it on pull requests that touch updating.

## Run it locally

```sh
make build
bin/ownmail serve -data /tmp/ownmail-data -listen 127.0.0.1:8080 \
  -hostname mail.localhost -tls internal \
  -smtp 127.0.0.1:2525 -submission 127.0.0.1:2587 -submissions 127.0.0.1:2465 \
  -imaps 127.0.0.1:2993 -managesieve 127.0.0.1:4190
```

Keep `-data` short: the mail service's admin socket lives in
`<data>/run/admin.sock`, and Unix socket paths are limited to about 100
characters. Open <http://localhost:8080/admin/> and create the first admin
with the setup code from the log, or use the API:

```sh
curl -c jar -X POST localhost:8080/api/setup \
  -d '{"code":"…","email":"you@example.com","password":"…"}'
H='X-Ownmail-Request: 1'   # every changing request with a session needs it
curl -b jar -H "$H" -X POST localhost:8080/api/mail/domains -d '{"domain":"example.test"}'
curl -b jar -H "$H" -X POST localhost:8080/api/mail/domains/example.test/activate
curl -b jar -H "$H" -X POST localhost:8080/api/mail/domains/example.test/mailboxes \
  -d '{"local_part":"info","password":"…"}'
curl -b jar localhost:8080/api/mail/domains/example.test/records
```

`activate` makes a domain receive mail before its MX record points here
(useful locally); otherwise OwnMail activates it by itself once the MX
record is in place. All flags and paths: [docs/Reference.md](docs/Reference.md).

For changes to the web interface, click through the flow in a browser, in
light and dark, on a desktop width and at 375 px. The mailbox area (`/`)
only works under the mail server's name over HTTPS, so try it behind an
HTTPS proxy (see [web/README.md](web/README.md)).

## Pull requests

- `main` is protected: pull requests only, merged with a merge commit.
- Fill in the pull request template; say what you tested end to end and
  what you could not test.
- Releases are made by the maintainer ([docs/Releases.md](docs/Releases.md)).

By contributing you agree that your contribution is licensed under the
[AGPL-3.0](LICENSE), like the rest of OwnMail.

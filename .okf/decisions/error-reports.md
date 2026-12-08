---
type: Decision
title: Anonymous error reports, chosen by the person running the server
description: OwnMail can send error reports to its developers with Sentry's Go library, off until someone chooses it, built from an allowlist of fields, server only, and only from release builds.
tags: [decision, privacy, errorreports]
generated: { by: claude-code/claude-opus-5-5, at: 2026-12-08T12:00:00Z }
sources:
  - id: package
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/errorreports/errorreports.go
    title: internal/errorreports
  - id: control
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/internal/control/errorreports.go
    title: internal/control/errorreports.go
  - id: docs
    resource: https://github.com/ownlabs-dev/ownmail/blob/main/docs/ErrorReports.md
    title: docs/ErrorReports.md
---

# Decision

OwnMail sends anonymous error reports to its developers when the person
running the server has chosen it.[^docs]

* **Opt-in without a default.** The setup screen asks with nothing
  selected; until a choice is made nothing is sent. Admins of the whole
  server change it under Settings → Error reports, with a password session
  only (`needSession`), like updates; access tokens and OAuth programs can
  read it, never change it.[^control] `-error-reports=false` turns it off
  for good.
* **Sentry's Go library, not an own format.** `github.com/getsentry/sentry-go`
  sends to Sentry in the EU. Any service that speaks the same protocol
  (GlitchTip) can take its place by changing the address.
* **An allowlist, not a filter.** A report is `errorreports.Report`: kind,
  error type, a detail only when Go or the system wrote it (`runtime.Error`,
  `syscall.Errno`), frames (function, file named by its package, line),
  version, system and a random installation id that is made new each time
  reports are turned on. `clean` copies only these into the outgoing event,
  so what the library adds (host name, breadcrumbs, request, contexts,
  modules) never leaves.[^package] Log messages and attributes are never
  sent: they hold addresses and domains.
* **Three sources:** crashes (`debug.SetCrashOutput` to `<data>/run/crash.txt`,
  sent at the next start), panics while answering HTTP (`errorreports.Recover`
  around the handlers, panicking on afterwards), and records at level Error
  (`errorreports.LogHandler` around the default slog handler). Reports wait
  until the stored choice is known; at most 60 leave a server an hour.
* **Release builds only.** The address is set with
  `-ldflags -X …/errorreports.DSN=` from the repository variable
  `ERROR_REPORTS_DSN` when the release image is built; other builds never
  offer reports.
* **The server only.** No reporting library in the web interface: it would
  see mail and contacts.

# Why

Crashes and failures of installations are otherwise only in their logs;
people running a mail server rarely file an issue. People who host their own
mail chose to keep their data, so the default is no, the contents are
limited to what identifies a place in the code, and the settings show an
example of exactly what is sent.

# Consequences

* New fields in a report are a privacy change: update `Report`, `clean`,
  the example on the settings page and `docs/ErrorReports.md` together.
* A log message at level Error is a report when they are on: keep Error for
  failures inside OwnMail, not for bad input from outside.

[^docs]: docs/ErrorReports.md
[^control]: internal/control/errorreports.go
[^package]: internal/errorreports

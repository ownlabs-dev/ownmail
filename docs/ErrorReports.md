# Error reports

OwnMail can tell its developers when something goes wrong inside it: a
crash, a request that failed unexpectedly, or an error it writes to its log.
The report says where in the program it happened, so it can be fixed.

Reports are **off until you turn them on**. When you set up the server,
the setup screen asks, with nothing chosen for you; you can change your
mind at any time under **Settings → Error reports**. Only published
versions can send reports; a version you built yourself never offers them.

## What a report holds

A report holds these parts and nothing else. The settings page shows an
example from your own server.

| Part | Example |
|------|---------|
| What happened | OwnMail stopped, a request failed, or an error was written to the log |
| Kind of error | the type from the program, such as `*fs.PathError`; for errors of the system or of Go itself also their fixed wording, such as `no space left on device` or `index out of range [3] with length 2` |
| Where in the program | function names, file names and lines of OwnMail's code and the libraries it uses, such as `smtpd.(*session).store smtpd/session.go:727` |
| Version | `1.4.0` |
| System | `linux/amd64` |
| Random id of this server | 32 random characters, made new each time you turn reports on; it only lets the developers see that several reports came from the same server |

**Never sent:** what an error or the log said, e-mail addresses, names of
domains, the server's name, contents of mail, calendars or contacts,
passwords, anything from the requests to the server, the folders the
program was built or runs in. A report is put together from the parts
above only; what the reporting library would add on its own (the server's
name, earlier log lines, request data, the list of libraries) is removed
before sending.

## Where reports go

Reports go to the developers' error tracking service (Sentry), hosted in
the EU. Like every connection, sending one shows the server's internet
address to that service; it is not stored with the reports. At most 60
reports leave a server an hour, so a failure that repeats does not send
thousands.

A crash stops the program before it can send anything: OwnMail keeps the
crash in `<data>/run/crash.txt` and sends it when it starts again (if
reports are on; otherwise the file is emptied). Errors while it starts wait
until it knows your choice.

## Turning them off for good

Start OwnMail with `-error-reports=false` (or `OWNMAIL_ERROR_REPORTS=false`)
and reports stay off whatever is chosen in the settings, and the setup
screen doesn't ask.

Who can change the choice: administrators who manage the whole server,
signed in with their password. An access token or a connected AI program
can see the choice but never change it.

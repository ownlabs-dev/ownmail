// Command ownmail is OwnMail, a self-hosted mail server: one process that
// runs the mail service (SMTP, submission, IMAP, ManageSieve, calendars and
// contacts) and its administration (web interface and API).
//
//	ownmail serve                         run the server
//	ownmail version                       print the version
//	ownmail updater                       the update container (Docker)
//	ownmail admin reset-password <email>  set a new password for an admin
//	ownmail backup -out FILE              write an archive of the data directory
//	ownmail backup-target <command>       back up to a target (S3, SFTP, a directory)
//	ownmail restore -snapshot <id>        restore a whole server from a target
//	ownmail probe                         check other mail servers' ports from outside
package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/ownlabs-dev/ownmail/internal/errorreports"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

const usage = `usage:
  ownmail serve [flags]                       run the mail server and its administration
  ownmail version                             print the version
  ownmail updater [flags]                     the update container: replaces OwnMail's container with a
                                              new release when the administration asks (Docker only)
  ownmail admin reset-password [-data DIR] <email>
                                              set a new password for an admin (printed once) and turn their two-factor sign-in off
  ownmail backup [-data DIR] -out FILE [-no-mail]
                                              write an archive of the data directory
  ownmail backup-target init|run|list|prune|check|forget [flags]
                                              back up to a target (S3, SFTP, a local directory)
  ownmail restore [-data DIR] -target FILE -list | -snapshot <id|latest> [flags]
                                              restore a whole server from a target
  ownmail probe [flags]                       the checking service other OwnMail servers ask whether their
                                              mail ports can be reached from outside

Run "ownmail <command> -h" for the flags of a command. Every flag of serve
can also be set in the environment as OWNMAIL_<NAME>, and -data of every
command as OWNMAIL_DATA (for example OWNMAIL_DATA=/data); a flag on the
command line wins (those of probe as OWNMAIL_PROBE_<NAME>). A backup target's settings can be given as
OWNMAIL_BACKUP_<SETTING> variables, its recovery key as
OWNMAIL_BACKUP_RECOVERY_KEY.
`

func main() {
	// Errors in the log also become error reports, once turned on
	// (errorreports.Use, in serve).
	slog.SetDefault(slog.New(errorreports.LogHandler(slog.NewTextHandler(os.Stderr, nil))))
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "ownmail:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return fmt.Errorf("no command given")
	}
	switch args[0] {
	case "serve":
		return runServe(args[1:])
	case "version", "-version", "--version":
		fmt.Fprintln(stdout, "ownmail", version)
		return nil
	case "admin":
		return runAdmin(args[1:], stdout, stderr)
	case "backup":
		return runBackup(args[1:], stdout, stderr)
	case "backup-target":
		return runBackupTarget(args[1:], stdout, stderr)
	case "restore":
		return runRestore(args[1:], os.Stdin, stdout, stderr)
	case "updater":
		return runUpdater(args[1:])
	case "probe":
		return runProbe(args[1:])
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return nil
	}
	fmt.Fprint(stderr, usage)
	return fmt.Errorf("unknown command %q", args[0])
}

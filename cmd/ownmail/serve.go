package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ownlabs-dev/panzerschrank"

	"github.com/ownlabs-dev/ownmail/internal/api"
	"github.com/ownlabs-dev/ownmail/internal/control"
	"github.com/ownlabs-dev/ownmail/internal/errorreports"
	"github.com/ownlabs-dev/ownmail/internal/mail/account"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/dav"
	"github.com/ownlabs-dev/ownmail/internal/mail/jmap"
	"github.com/ownlabs-dev/ownmail/internal/mail/mcpd"
	"github.com/ownlabs-dev/ownmail/internal/mail/oauth"
	"github.com/ownlabs-dev/ownmail/internal/mail/sendapi"
	"github.com/ownlabs-dev/ownmail/internal/mail/server"
	"github.com/ownlabs-dev/ownmail/internal/mail/web"
	"github.com/ownlabs-dev/ownmail/internal/store"
	"github.com/ownlabs-dev/ownmail/internal/timeouts"
	"github.com/ownlabs-dev/ownmail/internal/updates"
	"github.com/ownlabs-dev/ownmail/internal/webui"
)

// Layout of the data directory.
const (
	dbFile     = "ownmail.db"
	mailDir    = "mail" // the mail service's data: index and messages
	runDir     = "run"  // the admin socket (0700)
	adminSock  = "admin.sock"
	crashFile  = "crash.txt" // in runDir: the output of the last crash, for an error report
	tlsDir     = "tls"       // the mail host's certificates and the ACME account
	syncPeriod = 30 * time.Second
	// adminWait bounds waiting for the mail service's admin socket at start.
	adminWait = 15 * time.Second
)

type serveFlags struct {
	data, listen, hostname                                       string
	tls, tlsCert, tlsKey, acmeEmail, acmeDirectory               string
	trustedProxies, serverIP                                     string
	smtp, smtpRelay, submission, submissions, imaps, managesieve string
	updatesDir                                                   string
	ipv6Outbound, allowPrivateMX, insecureHTTP                   bool
	updateCheck, errorReports, reachCheck                        bool
	syncEvery                                                    time.Duration
}

func serveFlagSet(f *serveFlags) *flag.FlagSet {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.StringVar(&f.data, "data", "/data", "data directory: database, secret key, mail, certificates")
	fs.StringVar(&f.listen, "listen", ":8080", "address of the web interface, the administration API and the mailbox web access (plain HTTP, meant to sit behind a reverse proxy)")
	fs.StringVar(&f.hostname, "hostname", "", "name of the mail server, e.g. mail.example.com; a URL such as https://mail.example.com is taken too (set here, it cannot be changed in the settings)")
	fs.StringVar(&f.tls, "tls", control.TLSACME, "certificate of the mail server: acme (from Let's Encrypt over HTTP on -listen), internal (self-signed), files (-tls-cert, -tls-key) or auto (the files while they are there and valid, acme otherwise)")
	fs.StringVar(&f.tlsCert, "tls-cert", "", "certificate chain (PEM) for -tls files and auto")
	fs.StringVar(&f.tlsKey, "tls-key", "", "private key (PEM) for -tls files and auto")
	fs.StringVar(&f.acmeEmail, "acme-email", "", "e-mail address for the certificate authority (set here, it cannot be changed in the settings)")
	fs.StringVar(&f.acmeDirectory, "acme-directory", "", "ACME directory URL (default: Let's Encrypt)")
	fs.StringVar(&f.trustedProxies, "trusted-proxies", "", "addresses or CIDRs of reverse proxies whose X-Forwarded-For and X-Forwarded-Proto are believed, separated by commas")
	fs.StringVar(&f.serverIP, "server-ip", "", "public addresses of this server, separated by commas, for the DNS records to enter (set here, they cannot be changed in the settings)")
	fs.StringVar(&f.smtp, "smtp", ":25", "address for incoming mail from other servers")
	fs.StringVar(&f.smtpRelay, "smtp-relay", "", "address for incoming mail handed on by the relays set in the settings, e.g. :2525 when incoming port 25 is blocked; only they may connect, STARTTLS required (\"\" to disable)")
	fs.StringVar(&f.submission, "submission", ":587", "address for mail programs sending mail, STARTTLS required before sign-in (\"\" to disable)")
	fs.StringVar(&f.submissions, "submissions", ":465", "address for mail programs sending mail over TLS (\"\" to disable)")
	fs.StringVar(&f.imaps, "imaps", ":993", "address for mail programs reading mail with IMAP over TLS (\"\" to disable)")
	fs.StringVar(&f.managesieve, "managesieve", ":4190", "address for mail programs managing their filters, STARTTLS required before sign-in (\"\" to disable)")
	fs.BoolVar(&f.ipv6Outbound, "ipv6-outbound", false, "also deliver outgoing mail over IPv6 (only if the server's IPv6 address has a reverse name naming the mail server)")
	fs.BoolVar(&f.insecureHTTP, "insecure-http", false, "let the admin session cookie work over plain HTTP on any host name (only for test setups without HTTPS; localhost always works)")
	fs.BoolVar(&f.allowPrivateMX, "allow-private-mx", false, "for test setups only: deliver outgoing mail to mail servers with loopback or private network addresses")
	fs.StringVar(&f.updatesDir, "updates-dir", "", "volume shared with the update container (ownmail updater), which then updates OwnMail when an admin asks; \"\" for none")
	fs.BoolVar(&f.updateCheck, "update-check", true, "look for new versions every 6 hours (asks the release list; nothing about this server is sent); false turns it off for good")
	fs.BoolVar(&f.errorReports, "error-reports", true, "offer to send anonymous error reports (only when chosen in the setup or the settings); false turns them off for good")
	fs.BoolVar(&f.reachCheck, "reach-check", true, "offer to check from outside whether the mail ports can be reached (only when an admin asks, and only with a checking service set in the settings); false turns it off for good")
	fs.DurationVar(&f.syncEvery, "sync-every", syncPeriod, "how often the mail service is checked against the stored state")
	return fs
}

func runServe(args []string) error {
	var f serveFlags
	fs := serveFlagSet(&f)
	if err := parseFlags(fs, args, os.LookupEnv); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("serve takes no arguments, got %q", fs.Args())
	}
	host, err := cleanHostname(f.hostname)
	if err != nil {
		return fmt.Errorf("-hostname (%s): %w", envName("hostname"), err)
	}
	f.hostname = host
	trusted, err := api.ParseTrustedProxies(f.trustedProxies)
	if err != nil {
		return fmt.Errorf("-trusted-proxies: %w", err)
	}
	var serverIPs []netip.Addr
	if f.serverIP != "" {
		if serverIPs, err = control.ParseServerIPs([]string{f.serverIP}, f.tls != control.TLSACME && f.tls != control.TLSAuto); err != nil {
			return fmt.Errorf("-server-ip: %w", err)
		}
	}
	data, err := filepath.Abs(f.data)
	if err != nil {
		return err
	}
	if err := prepareDataDir(data); err != nil {
		return err
	}
	lock, err := lockDataDir(data)
	if errors.Is(err, errDataDirInUse) {
		return fmt.Errorf("%s is in use by another ownmail serve or ownmail restore", data)
	}
	if err != nil {
		return err
	}
	defer lock.Close()

	st, err := store.Open(filepath.Join(data, dbFile))
	if err != nil {
		return err
	}
	defer st.Close()
	box, err := panzerschrank.OpenKeyFile(filepath.Join(data, panzerschrank.KeyFile))
	if err != nil {
		return fmt.Errorf("secret key: %w", err)
	}

	// Error reports stay off until the stored choice is known
	// (control.New). A crash of the last run is kept until then.
	reporter, err := errorreports.New(version)
	if err != nil {
		return err
	}
	if err := errorreports.CrashFile(reporter, filepath.Join(data, runDir, crashFile)); err != nil {
		slog.Warn("crashes are not kept for error reports", "err", err)
	}
	errorreports.Use(reporter)
	defer reporter.Flush(5 * time.Second)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The mail service. Its handlers need the server, the server needs the
	// handlers: they are set right after New.
	adminPath := filepath.Join(data, runDir, adminSock)
	var acct *account.Handler
	var davH *dav.Handler
	var mcpH http.Handler
	var sendH http.Handler
	var jmapH *jmap.Handler
	var oa *oauth.Server
	srv, err := server.New(server.Options{
		DataDir:         filepath.Join(data, mailDir),
		AdminSocket:     adminPath,
		SMTPAddr:        f.smtp,
		SMTPRelayAddr:   f.smtpRelay,
		SubmissionAddr:  f.submission,
		SubmissionsAddr: f.submissions,
		IMAPSAddr:       f.imaps,
		ManageSieveAddr: f.managesieve,
		IPv6Outbound:    f.ipv6Outbound,
		AllowPrivateMX:  f.allowPrivateMX,
		AccountHandler:  errorreports.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { acct.ServeHTTP(w, r) })),
		DAVHandler:      errorreports.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { davH.ServeHTTP(w, r) })),
		MCPHandler:      errorreports.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { mcpH.ServeHTTP(w, r) })),
		OAuthHandler:    errorreports.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { oa.ServeHTTP(w, r) })),
		JMAPHandler:     errorreports.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { jmapH.ServeHTTP(w, r) })),
		SendHandler:     errorreports.Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sendH.ServeHTTP(w, r) })),
		Logger:          slog.Default(),
	})
	if err != nil {
		return fmt.Errorf("mail service: %w", err)
	}
	// The mail service's own key, next to mail.db: it seals the secrets of
	// two-factor sign-in to the mailbox area. The mail service never sees
	// secret.key, which is the control plane's.
	mailBox, err := panzerschrank.OpenKeyFile(filepath.Join(data, mailDir, panzerschrank.KeyFile))
	if err != nil {
		return fmt.Errorf("mail service secret key: %w", err)
	}
	oa = oauth.New(oauth.Options{Backend: srv, Logger: slog.Default()})
	acct = account.New(account.Options{Backend: srv, Logger: slog.Default(), OAuth: oa, TwoFactorKey: mailBox})
	davH = dav.New(dav.Options{Backend: srv, Logger: slog.Default(), Authenticate: acct.Grant, SessionCookie: account.CookieName})
	mcpH = mcpd.Handler(mcpd.Options{Backend: srv, Logger: slog.Default(), Version: version, OAuth: oa})
	sendH = sendapi.Handler(sendapi.Options{Backend: srv, Logger: slog.Default()})
	jmapH = jmap.New(jmap.Options{Backend: srv, Logger: slog.Default(), Authenticate: acct.Grant,
		SessionCookie: account.CookieName, Calendars: davH})
	go jmapH.Run(ctx)
	go acct.Run(ctx)
	go davH.Run(ctx)
	go oa.Run(ctx)
	mailDone := make(chan error, 1)
	go func() { mailDone <- srv.Run(ctx) }()

	client := config.NewClient(adminPath)
	if err := waitForAdmin(ctx, client, adminPath, mailDone); err != nil {
		return err
	}

	svc, err := control.New(ctx, control.Config{
		Store:           st,
		Secrets:         box,
		Mail:            client,
		MailHost:        f.hostname,
		TLSMode:         f.tls,
		TLSDir:          filepath.Join(data, tlsDir),
		TLSCertFile:     f.tlsCert,
		TLSKeyFile:      f.tlsKey,
		ACMEEmail:       f.acmeEmail,
		ACMEDirectory:   f.acmeDirectory,
		ServerIPs:       serverIPs,
		DataDir:         data,
		Version:         version,
		Releases:        updates.NewClient(),
		UpdatesDir:      f.updatesDir,
		UpdateCheckOff:  !f.updateCheck,
		ErrorReports:    reporter,
		ErrorReportsOff: !f.errorReports,
		ReachCheckOff:   !f.reachCheck,
	})
	if err != nil {
		stop()
		<-mailDone
		return err
	}
	if code := svc.SetupCode(); code != "" {
		// The only way to the first admin: whoever can read this log runs
		// the server anyway.
		slog.Warn("OwnMail is not set up yet: open /admin/ in the browser and enter this setup code to create the first admin", "setup_code", code)
	}
	controlDone := make(chan struct{})
	go func() {
		defer close(controlDone)
		svc.Run(ctx, f.syncEvery)
	}()
	// Scheduled backups and "back up now"; a backup under way stops with
	// ctx.
	backupsDone := make(chan struct{})
	go func() {
		defer close(backupsDone)
		svc.RunBackups(ctx)
	}()

	// Mails to the admins when something needs them.
	noticesDone := make(chan struct{})
	go func() {
		defer close(noticesDone)
		svc.RunNotifications(ctx)
	}()

	apiSrv := &api.Server{Control: svc, Build: webui.Build(webui.FS()), TrustedProxies: trusted, InsecureHTTP: f.insecureHTTP}
	h := handler(apiSrv, svc, web.Handler(web.Options{Account: acct, DAV: davH, MCP: mcpH, OAuth: oa, JMAP: jmapH, Send: sendH}), webui.Handler(webui.FS()))
	httpSrv := timeouts.Server(f.listen, errorreports.Recover(h))
	ln, err := net.Listen("tcp", f.listen)
	if err != nil {
		stop()
		<-mailDone
		<-controlDone
		<-backupsDone
		<-noticesDone
		return fmt.Errorf("-listen: %w", err)
	}
	httpDone := make(chan error, 1)
	go func() { httpDone <- httpSrv.Serve(ln) }()
	slog.Info("ownmail started", "version", version, "data", data, "listen", ln.Addr().String(), "hostname", svc.MailHost(), "tls", f.tls)

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-httpDone:
		runErr = fmt.Errorf("web listener: %w", err)
	case err := <-mailDone:
		runErr = fmt.Errorf("mail service stopped: %w", err)
		mailDone <- nil
	}
	stop()
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(sctx)
	if err := <-mailDone; err != nil && runErr == nil {
		runErr = err
	}
	<-controlDone
	<-backupsDone
	<-noticesDone
	slog.Info("ownmail stopped")
	return runErr
}

// waitForAdmin waits until the mail service answers on its admin socket.
func waitForAdmin(ctx context.Context, c *config.Client, path string, mailDone chan error) error {
	deadline := time.Now().Add(adminWait)
	for {
		sctx, cancel := context.WithTimeout(ctx, time.Second)
		_, err := c.Status(sctx)
		cancel()
		if err == nil {
			return nil
		}
		select {
		case err := <-mailDone:
			if err == nil {
				err = errors.New("stopped")
			}
			return fmt.Errorf("mail service: %w", err)
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the mail service did not answer on %s: %w", path, err)
		}
	}
}

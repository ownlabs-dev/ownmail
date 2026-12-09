// Package control is the single place where OwnMail's operations are
// defined, including who may do what. The HTTP API only authenticates and
// translates to and from it.
//
// OwnMail keeps the desired state of the mail service (domains, mailboxes,
// aliases, DKIM keys, organisations, app passwords, sharing, filter
// settings) in its database and pushes the complete configuration to the
// mail service over its admin socket (internal/mail/config), on every
// change and in a background loop. It obtains the mail host's certificate,
// lists the DNS records to enter at the DNS provider and checks them; it
// never changes DNS itself.
package control

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/ownlabs-dev/panzerschrank"
	"github.com/ownlabs-dev/sesam/v2"
	"github.com/ownlabs-dev/sesam/v2/plugins/password"
	"github.com/ownlabs-dev/sesam/v2/plugins/twofactor"

	"github.com/ownlabs-dev/ownmail/internal/dns"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
	"github.com/ownlabs-dev/ownmail/internal/updates"
)

// TLS modes of the mail host's certificate.
const (
	// TLSACME: from a public certificate authority (Let's Encrypt) with the
	// HTTP-01 challenge, answered on the main HTTP listener.
	TLSACME = "acme"
	// TLSInternal: a self-signed certificate (tests, private setups).
	TLSInternal = "internal"
	// TLSFiles: a certificate and key from files (-tls-cert, -tls-key),
	// read again when they change.
	TLSFiles = "files"
	// TLSAuto: the files when they are there and usable (valid for the
	// name, not expired); otherwise, after tlsAutoWait, a certificate from
	// the CA as with TLSACME, until the files are usable again.
	TLSAuto = "auto"
)

// lookupTimeout bounds one round of DNS lookups.
const lookupTimeout = 8 * time.Second

// Config is what New needs.
type Config struct {
	Store *store.Store
	// Secrets seals DKIM keys, the app password key and blocklist access
	// keys in the database (<data>/secret.key).
	Secrets *panzerschrank.Box
	// Mail is the mail service's admin socket; nil means nothing is pushed
	// (tests). *config.Client satisfies it.
	Mail MailService
	// MailHost, when set, comes from -hostname: it overrides (and locks)
	// the setting.
	MailHost string
	// TLSMode is TLSACME, TLSInternal, TLSFiles or TLSAuto; TLSDir keeps the ACME
	// account and the certificates ("" means none are obtained: tests).
	TLSMode string
	TLSDir  string
	// TLSCertFile and TLSKeyFile are read with TLSFiles and TLSAuto.
	TLSCertFile, TLSKeyFile string
	// ACMEEmail, when set, comes from -acme-email: it overrides (and locks)
	// the setting.
	ACMEEmail string
	// ACMEDirectory is the ACME directory URL; "" means Let's Encrypt.
	ACMEDirectory string
	// ServerIPs, when set, come from -server-ip: they override (and lock)
	// the setting. They are the addresses the mail host should point to.
	ServerIPs []netip.Addr
	// Interfaces lists the machine's addresses, offered as suggestions; nil
	// means DetectAddresses.
	Interfaces func() ([]netip.Addr, error)
	// Resolver looks up DNS records; nil means asking a domain's
	// authoritative nameservers directly (which sees a new record at once),
	// falling back to the system resolver.
	Resolver dns.Resolver
	// MXResolver looks up MX records to activate mail domains; nil means
	// Resolver if it can.
	MXResolver dns.MXResolver
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// DataDir is the data directory (ownmail.db, secret.key, mail, tls):
	// what backups read, and where restores of mailboxes do their work.
	// "" means backups do not run here (tests).
	DataDir string
	// BackupCacheDir keeps the cache of backups (which files are on a
	// target already); "" means <DataDir>/backup-cache.
	BackupCacheDir string
	// Version is the version the binary was built as (main.version); ""
	// means "dev".
	Version string
	// Releases looks up OwnMail's releases (updates.NewClient()); nil
	// means never (tests).
	Releases updates.Source
	// UpdatesDir is the volume shared with the update container
	// (-updates-dir); "" means there is none.
	UpdatesDir string
	// UpdateCheckOff turns looking for new versions off for good
	// (-update-check=false).
	UpdateCheckOff bool
	// ErrorReports sends anonymous error reports when they are turned on
	// (errorreports.go); nil means this server cannot send them.
	ErrorReports ErrorReporter
	// ErrorReportsOff turns error reports off for good
	// (-error-reports=false).
	ErrorReportsOff bool
	// ReachCheckOff turns checking the ports from outside off for good
	// (-reach-check=false).
	ReachCheckOff bool
}

// Service owns every operation of OwnMail.
type Service struct {
	store   *store.Store
	secrets *panzerschrank.Box
	now     func() time.Time
	opts    options
	version string

	// releases, updates and hookClient: updates.go.
	releases   updates.Source
	updates    updateState
	hookClient *http.Client

	// reporter sends error reports (errorreports.go); nil when there is none.
	reporter ErrorReporter

	resolver dns.Resolver
	mx       dns.MXResolver

	// settingsMu guards settings; settingsWrite serializes changes to them.
	settingsMu    sync.RWMutex
	settings      settingsState
	settingsWrite sync.Mutex
	serverIPs     []netip.Addr
	interfaces    func() ([]netip.Addr, error)

	// signin holds the setup code and the slots for password checks
	// (auth.go); auth and pw are sesam and its password plugin, which keep
	// the admins' sign-in (signin.go); tf is its two-factor plugin
	// (twofactor.go), which cannot be set up when twoFactorSetupOff.
	signin            signin
	auth              *sesam.Auth
	pw                *password.Plugin
	tf                *twofactor.Plugin
	twoFactorSetupOff bool

	mail         MailService
	mailHostFlag string
	certs        *mailCerts
	// mailSyncMu serializes mailSync.
	mailSyncMu sync.Mutex
	// mailEventsMu serializes recordMailEvents (the background loop and an
	// admin's change that catches up first).
	mailEventsMu sync.Mutex
	// failAccountEvent, when set (tests), makes recording an account event
	// fail.
	failAccountEvent func(config.Event) error
	// mailLeftOut is what buildMailConfig last left out, so it is logged
	// once (mailsync.go).
	mailLeftOutMu sync.Mutex
	mailLeftOut   string
	// mailHealth caches the outbound port check of MailHealth.
	mailHealth mailHealthState
	// Deliverability check (deliverability.go).
	checks      deliverabilityState
	listedCache listedCache
	// The check from outside (reach.go).
	reach reachState
	// The authorization server for programs (oauth.go).
	oauthSt oauthState
	// importRate limits imports per admin (mailtransfer.go).
	importRate importRate
	// appKeyMu guards appKey, the app password key once read or made
	// (mailaccounts.go).
	appKeyMu sync.Mutex
	appKey   string
	// backups are the backup targets' runs and the restores of mailboxes
	// (backups.go, backuprun.go, mailrestore.go).
	backups *backups
	// dkimChecks paces the lookups for DKIM key changes (dkim.go).
	dkimChecks dkimChecks
	// notices wakes RunNotifications (notify.go).
	notices *notifier
	// unhealthyRetry is how soon Run retries while the mail service is out
	// of sync. A field so tests can lower it.
	unhealthyRetry time.Duration
}

// options are the startup options that are not settings.
type options struct {
	TLSMode                 string
	TLSCertFile, TLSKeyFile string
	ACMEEmail               string
	ACMEDirectory           string
	UpdatesDir              string
	UpdateCheckOff          bool
	ErrorReportsOff         bool
	ReachCheckOff           bool
}

// New returns a Service and loads the settings.
func New(ctx context.Context, cfg Config) (*Service, error) {
	switch cfg.TLSMode {
	case TLSACME, TLSInternal, TLSFiles, TLSAuto:
	case "":
		cfg.TLSMode = TLSInternal
	default:
		return nil, fmt.Errorf("unknown TLS mode %q (acme, internal, files or auto)", cfg.TLSMode)
	}
	if (cfg.TLSMode == TLSFiles || cfg.TLSMode == TLSAuto) && (cfg.TLSCertFile == "" || cfg.TLSKeyFile == "") {
		return nil, fmt.Errorf("-tls %s needs -tls-cert and -tls-key", cfg.TLSMode)
	}
	s := &Service{
		store:   cfg.Store,
		secrets: cfg.Secrets,
		now:     cfg.Now,
		opts: options{TLSMode: cfg.TLSMode, TLSCertFile: cfg.TLSCertFile, TLSKeyFile: cfg.TLSKeyFile,
			ACMEEmail: cfg.ACMEEmail, ACMEDirectory: cfg.ACMEDirectory, UpdatesDir: cfg.UpdatesDir, UpdateCheckOff: cfg.UpdateCheckOff,
			ErrorReportsOff: cfg.ErrorReportsOff, ReachCheckOff: cfg.ReachCheckOff},
		resolver:       cfg.Resolver,
		mx:             cfg.MXResolver,
		serverIPs:      slices.Clone(cfg.ServerIPs),
		interfaces:     cfg.Interfaces,
		mail:           cfg.Mail,
		certs:          newMailCerts(cfg.TLSDir, cfg.TLSMode, cfg.TLSCertFile, cfg.TLSKeyFile),
		unhealthyRetry: 2 * time.Second,
		backups:        newBackups(cfg.DataDir, cfg.BackupCacheDir),
		notices:        newNotifier(),
		version:        cfg.Version,
		releases:       cfg.Releases,
		hookClient:     newHookClient(),
		reporter:       cfg.ErrorReports,
	}
	if s.version == "" {
		s.version = "dev"
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.certs != nil {
		s.certs.directory = cfg.ACMEDirectory
	}
	if s.interfaces == nil {
		s.interfaces = DetectAddresses
	}
	if cfg.MailHost != "" {
		d, err := store.NormalizeDomain(cfg.MailHost)
		if err != nil {
			return nil, fmt.Errorf("mail host: %w", err)
		}
		s.mailHostFlag = d
	}
	if s.resolver == nil {
		s.resolver = dns.NewAuthoritative(net.DefaultResolver)
	}
	if s.mx == nil {
		if mx, ok := s.resolver.(dns.MXResolver); ok {
			s.mx = mx
		} else {
			s.mx = noMX{}
		}
	}
	if err := s.loadSettings(ctx); err != nil {
		return nil, err
	}
	s.loadErrorReports(ctx)
	if d := s.mailHostFlag; d != "" {
		if _, err := s.store.MailDomain(ctx, d); err == nil {
			return nil, fmt.Errorf("mail host %s is also a mail domain; the mail server needs a name of its own", d)
		}
	}
	if err := s.initSignIn(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// Run keeps the mail service in sync until ctx ends: it activates domains
// whose MX record now points here, pushes the configuration, records the
// service's events, looks after the mail host's certificate and removes
// ended sessions.
func (s *Service) Run(ctx context.Context, interval time.Duration) {
	// Certificates found in the cache or on disk are used before the
	// first push, without asking a certificate authority.
	s.refreshMailCerts(ctx, false)
	go s.runSessionCleanup(ctx)
	go s.runOAuthCleanup(ctx)
	go s.runUpdateChecks(ctx)
	s.runMail(ctx, interval)
}

// record writes an entry of the activity log; failures are logged only.
func (s *Service) record(ctx context.Context, a Actor, action, target, detail string) {
	err := s.store.AddActivity(context.WithoutCancel(ctx), store.Activity{Actor: a.label(), Action: action, Target: target, Detail: detail})
	if err != nil {
		slog.Error("could not write the activity log", "action", action, "err", err)
	}
}

// Activity is one entry of the activity log.
type Activity struct {
	At     time.Time `json:"at"`
	Actor  string    `json:"actor"`
	Action string    `json:"action"`
	Target string    `json:"target"`
	Detail string    `json:"detail"`
}

// Activities returns the newest entries of the activity log first.
func (s *Service) Activities(ctx context.Context, a Actor, limit int) ([]Activity, error) {
	if err := needAdminRead(a); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	list, err := s.store.Activities(ctx, limit)
	if err != nil {
		return nil, storeError(err)
	}
	out := make([]Activity, len(list))
	for i, e := range list {
		out[i] = Activity{At: e.At, Actor: e.Actor, Action: e.Action, Target: e.Target, Detail: e.Detail}
	}
	return out, nil
}

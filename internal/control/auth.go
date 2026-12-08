package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/mail"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/sesam/v2"

	"github.com/ownlabs-dev/ownmail/internal/lang"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// Admins sign in with their e-mail address and password and get a session
// cookie. Users, password hashes (argon2id), sessions and attempt counters
// are sesam's (signin.go), in ownmail.db next to OwnMail's own tables. The very first admin is
// created in the first-run setup, which needs the one-time setup code
// printed to the log at start, so an exposed fresh instance cannot be
// taken over by whoever finds it first.

// A session ends after SessionIdleTimeout without use, and in any case
// SessionLifetime after it started.
const (
	SessionIdleTimeout = 3 * 24 * time.Hour
	SessionLifetime    = 30 * 24 * time.Hour
	// sessionCleanupEvery is how often ended sessions and old attempt
	// counters are removed.
	sessionCleanupEvery = time.Hour
)

// Sign-in throttling, counted in failed attempts within loginWindow:
//
//   - per address and client (loginMaxPerName): the client that guesses
//     an admin's password is stopped, also for the right password, without
//     locking that admin out everywhere else;
//   - per address over all clients (loginMaxPerAddress): bounds guessing
//     spread over many clients. It is what can still lock an admin out, and
//     only after that many failures within the window, which one client
//     cannot reach alone (it is stopped after loginMaxPerName);
//   - per client over all addresses (loginMaxPerClient): once exceeded,
//     every wrong attempt from the client is answered "too many attempts",
//     but a correct password still signs in (as long as the two limits
//     above allow it). Many people may share one client address (an office,
//     a reverse proxy without -trusted-proxies), so this limit alone must
//     never shut out someone who knows their password; guessing is bounded
//     by the per-address limits anyway.
//
// The counters are sesam's (auth_rate_limits in ownmail.db), so they
// survive a restart. sesam's password plugin counts per address itself
// (loginMaxPerAddress); the per address and client and the per client
// limits are OwnMail's own on sesam's counters (signIn in signin.go),
// because sesam's own per-client limit refuses a correct password too.
// A window starts with the first failure and lasts loginWindow.
//
// The setup code counts per client. ChangePassword counts per admin.
const (
	loginWindow        = 15 * time.Minute
	loginMaxPerName    = 5
	loginMaxPerAddress = 50
	loginMaxPerClient  = 20
	// maxPasswordChecks bounds the sign-ins and password changes in flight;
	// beyond it requests are turned away instead of queueing for the
	// memory-hungry password hashing.
	maxPasswordChecks = 8
)

// signin is the state of signing in that lives in memory only.
type signin struct {
	mu sync.Mutex
	// setupCode is the one-time code of the first-run setup; "" once an
	// admin exists.
	setupCode string
	checks    chan struct{}
}

// Admin is what callers see of an admin; never the password hash.
type Admin struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
	// AllDomains: the admin manages the whole server; otherwise only
	// Domains, with their mailboxes and aliases.
	AllDomains bool     `json:"all_domains"`
	Domains    []string `json:"domains"`
	// TwoFactor: the admin signs in with a code after the password.
	TwoFactor bool `json:"two_factor"`
	// Notices: the admin gets mails about problems (notify.go).
	Notices bool `json:"notices"`
	// Language is the language of the mails to the admin, as they chose it
	// in the web interface ("en", "de"); "" before they chose one (English).
	Language string `json:"language"`
}

// adminView is ad as callers see it, without its domains (addAdminDomains).
func adminView(ad store.Admin) Admin {
	return Admin{ID: ad.ID, Email: ad.Email, CreatedAt: ad.CreatedAt, AllDomains: !ad.DomainsOnly, Domains: []string{}, Notices: !ad.NoNotices, Language: ad.Language}
}

// adminViews are the admins with their domains.
func (s *Service) adminViews(ctx context.Context, list ...store.Admin) ([]Admin, error) {
	var ids []string
	for _, ad := range list {
		if ad.DomainsOnly {
			ids = append(ids, ad.ID)
		}
	}
	domains, err := s.store.AdminDomains(ctx, ids...)
	if err != nil {
		return nil, storeError(err)
	}
	out := make([]Admin, len(list))
	for i, ad := range list {
		out[i] = adminView(ad)
		if d := domains[ad.ID]; d != nil {
			out[i].Domains = d
		}
		if out[i].TwoFactor, err = s.twoFactorOn(ctx, ad.AuthUserID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// AdminAccess is what an admin manages: everything (AllDomains) or only
// the mail domains in Domains.
type AdminAccess struct {
	AllDomains bool
	Domains    []string
}

// adminDomains checks the domains of access; nil for the whole server.
func (s *Service) adminDomains(ctx context.Context, access AdminAccess) ([]string, error) {
	if access.AllDomains {
		return nil, nil
	}
	out := []string{}
	for _, v := range access.Domains {
		d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(v), "."))
		if d == "" || slices.Contains(out, d) {
			continue
		}
		if _, err := s.store.MailDomain(ctx, d); errors.Is(err, store.ErrNotFound) {
			return nil, coded(Invalid, "domain_not_enabled", `e-mail is not enabled for "{domain}"`, "domain", d)
		} else if err != nil {
			return nil, storeError(err)
		}
		out = append(out, d)
	}
	if len(out) == 0 {
		return nil, coded(Invalid, "admin_domains_needed", "choose at least one domain, or let them manage the whole server")
	}
	slices.Sort(out)
	return out, nil
}

func accessDetail(domains []string) string {
	if domains == nil {
		return "manages the whole server"
	}
	return "manages " + strings.Join(domains, ", ")
}

// Credentials are a sign-in attempt. ClientIP keys the attempt limits;
// UserAgent is kept with the session.
type Credentials struct {
	Email     string
	Password  string
	ClientIP  string
	UserAgent string
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	// crypto/rand.Read never fails on supported platforms.
	rand.Read(b)
	return b
}

func randomString(n int) string { return base64.RawURLEncoding.EncodeToString(randomBytes(n)) }

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// setupAlphabet leaves out letters and digits that are easily confused.
const setupAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func newSetupCode() string {
	var b strings.Builder
	// 32 symbols: each random byte maps without bias via its low 5 bits.
	for i, r := range randomBytes(24) {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(setupAlphabet[r&31])
	}
	return b.String()
}

// clientKey is the unit attempts are counted in per client: the address
// for IPv4, the /48 for IPv6 (one customer often gets a whole /48).
func clientKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if !a.Is6() {
		return a.String()
	}
	p, err := a.WithZone("").Prefix(48)
	if err != nil {
		return ip
	}
	return p.String()
}

// SetupCode returns the one-time code of the first-run setup, "" when the
// server is set up. cmd/ownmail prints it to the log at start.
func (s *Service) SetupCode() string {
	s.signin.mu.Lock()
	defer s.signin.mu.Unlock()
	return s.signin.setupCode
}

// SetupRequired reports whether there is no admin yet.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	n, err := s.store.CountAdmins(ctx)
	if err != nil {
		return false, storeError(err)
	}
	return n == 0, nil
}

var errThrottled = coded(Throttled, "too_many_attempts", "too many failed attempts; wait a few minutes and try again")

// passwordCheck takes a slot for hashing; false means too many are running.
func (s *Service) passwordCheck() (release func(), ok bool) {
	select {
	case s.signin.checks <- struct{}{}:
		return func() { <-s.signin.checks }, true
	default:
		return nil, false
	}
}

func validAdminEmail(v string) (string, error) {
	e := store.NormalizeEmail(v)
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e || a.Name != "" || len(e) > 254 || !strings.Contains(e[strings.LastIndex(e, "@")+1:], ".") {
		return "", coded(Invalid, "address_invalid", `"{address}" is not a valid e-mail address`, "address", strings.TrimSpace(v))
	}
	return e, nil
}

// SetupChoices are what the person setting up the server decides along
// with the first admin.
type SetupChoices struct {
	// ErrorReports turns anonymous error reports on or off; nil leaves the
	// choice for later (errorreports.go).
	ErrorReports *bool
}

// Setup creates the first admin with the one-time setup code and signs
// them in. Once an admin exists it always answers Conflict.
func (s *Service) Setup(ctx context.Context, code string, c Credentials) (Admin, string, error) {
	return s.SetupWith(ctx, code, c, SetupChoices{})
}

// SetupWith is Setup with the choices made on the setup screen.
func (s *Service) SetupWith(ctx context.Context, code string, c Credentials, choices SetupChoices) (Admin, string, error) {
	alreadySetUp := coded(Conflict, "already_set_up", "the server is set up already; sign in instead")
	if needed, err := s.SetupRequired(ctx); err != nil {
		return Admin{}, "", err
	} else if !needed {
		return Admin{}, "", alreadySetUp
	}
	key := "ownmail:setup:" + clientKey(c.ClientIP)
	if err := s.auth.Limit(ctx, key, loginMaxPerName, loginWindow); err != nil {
		return Admin{}, "", authError(err)
	}
	want := s.SetupCode()
	got := strings.ToUpper(strings.TrimSpace(code))
	if want == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return Admin{}, "", coded(Invalid, "setup_code_wrong", "the setup code is wrong; it is in the server's log")
	}
	email, err := validAdminEmail(c.Email)
	if err != nil {
		return Admin{}, "", err
	}
	if err := validatePassword(c.Password); err != nil {
		return Admin{}, "", err
	}
	release, ok := s.passwordCheck()
	if !ok {
		return Admin{}, "", errThrottled
	}
	au, err := s.pw.CreateUser(ctx, sesam.NewUser{Email: email}, c.Password)
	release()
	if errors.Is(err, sesam.ErrEmailTaken) {
		return Admin{}, "", alreadySetUp
	}
	if err != nil {
		return Admin{}, "", authError(err)
	}
	a, err := s.store.CreateAdmin(ctx, email, au.ID, true)
	if err != nil {
		s.dropAuthUser(ctx, au.ID)
		if errors.Is(err, store.ErrConflict) {
			return Admin{}, "", alreadySetUp
		}
		return Admin{}, "", storeError(err)
	}
	if err := s.auth.ResetLimit(ctx, key); err != nil {
		slog.Warn("could not reset the attempts of the setup code", "err", err)
	}
	s.signin.mu.Lock()
	s.signin.setupCode = ""
	s.signin.mu.Unlock()
	secret, _, err := s.auth.SignIn(ctx, au, c.meta())
	if err != nil {
		return Admin{}, "", authError(err)
	}
	s.record(ctx, Actor{Name: a.Email}, "setup", a.Email, "first admin created")
	// Where this build cannot send reports the setup screen does not ask;
	// a choice sent anyway is left out rather than failing the setup.
	if on := choices.ErrorReports; on != nil && (!*on || s.errorReportsAvailable() && !s.opts.ErrorReportsOff) {
		s.settingsWrite.Lock()
		_, err := s.saveErrorReports(ctx, Actor{Name: a.Email}, *on)
		s.settingsWrite.Unlock()
		if err != nil {
			slog.Error("could not save the choice of error reports", "err", err)
		}
	}
	return adminView(a), secret, nil
}

// SignIn checks an admin's address and password and starts a session.
// With two-factor sign-in on it returns a *TwoFactorRequired instead, and
// SignInTwoFactor finishes the sign-in with a code.
func (s *Service) SignIn(ctx context.Context, c Credentials) (Admin, string, error) {
	release, ok := s.passwordCheck()
	if !ok {
		return Admin{}, "", errThrottled
	}
	defer release()
	au, secret, err := s.signIn(ctx, c)
	if err != nil {
		return Admin{}, "", err
	}
	return s.finishSignIn(ctx, au.ID, secret, "")
}

// SessionActor returns the actor of a session cookie value. Using a session
// keeps it alive, up to its full lifetime.
func (s *Service) SessionActor(ctx context.Context, secret string) (Actor, error) {
	ended := coded(Unauthenticated, "session_ended", "your session has ended; please sign in again")
	sess, au, err := s.auth.Session(ctx, secret)
	if errors.Is(err, sesam.ErrUnauthenticated) {
		return Actor{}, ended
	}
	if err != nil {
		return Actor{}, newError(Internal, err)
	}
	a, err := s.store.AdminByAuthUserID(ctx, au.ID)
	if errors.Is(err, store.ErrNotFound) {
		return Actor{}, ended
	}
	if err != nil {
		return Actor{}, storeError(err)
	}
	actor, err := s.adminActor(ctx, a, ViaSession)
	if err != nil {
		return Actor{}, err
	}
	actor.sessionID = sess.ID
	return actor, nil
}

// Me returns the signed-in admin.
func (s *Service) Me(ctx context.Context, a Actor) (Admin, error) {
	if err := needAuth(a); err != nil {
		return Admin{}, err
	}
	ad, err := s.store.Admin(ctx, a.UserID)
	if err != nil {
		return Admin{}, storeError(err)
	}
	v, err := s.adminViews(ctx, ad)
	if err != nil {
		return Admin{}, err
	}
	return v[0], nil
}

// SetNotices turns the mails about problems on or off for the signed-in
// admin, and returns them.
func (s *Service) SetNotices(ctx context.Context, a Actor, on bool) (Admin, error) {
	if err := needSession(a, "turning mails about problems on or off"); err != nil {
		return Admin{}, err
	}
	if _, err := s.store.SetAdminNoNotices(ctx, a.UserID, !on); err != nil {
		return Admin{}, storeError(err)
	}
	detail := "off"
	if on {
		detail = "on"
	}
	s.record(ctx, a, "admin.notices", a.Name, detail)
	return s.Me(ctx, a)
}

// SetLanguage sets the language of the mails to the signed-in admin (the
// one they chose in the web interface), and returns them.
func (s *Service) SetLanguage(ctx context.Context, a Actor, language string) (Admin, error) {
	if err := needSession(a, "choosing the language"); err != nil {
		return Admin{}, err
	}
	if !lang.Valid(language) {
		return Admin{}, coded(Invalid, "language_unknown", `"{language}" is not a language OwnMail speaks; choose en or de`, "language", language)
	}
	if _, err := s.store.SetAdminLanguage(ctx, a.UserID, language); err != nil {
		return Admin{}, storeError(err)
	}
	return s.Me(ctx, a)
}

// SignOut ends the session with the cookie value secret.
func (s *Service) SignOut(ctx context.Context, secret string) error {
	if err := s.auth.SignOut(ctx, secret); err != nil {
		return newError(Internal, err)
	}
	return nil
}

// endSession ends a session that was started but must not be used.
func (s *Service) endSession(ctx context.Context, secret string) {
	if err := s.auth.SignOut(ctx, secret); err != nil {
		slog.Warn("could not end a session", "err", err)
	}
}

// ChangePassword replaces the signed-in admin's password; their other
// sessions end.
func (s *Service) ChangePassword(ctx context.Context, a Actor, current, next string) error {
	if err := needSession(a, "changing the password"); err != nil {
		return err
	}
	ad, err := s.store.Admin(ctx, a.UserID)
	if err != nil {
		return storeError(err)
	}
	au, err := authUserOf(ad)
	if err != nil {
		return err
	}
	key := "ownmail:change:" + ad.ID
	if err := s.auth.Limit(ctx, key, loginMaxPerName, loginWindow); err != nil {
		return authError(err)
	}
	if err := validatePassword(next); err != nil {
		return err
	}
	release, ok := s.passwordCheck()
	if !ok {
		return errThrottled
	}
	err = s.pw.ChangePassword(ctx, au, current, next, a.sessionID)
	release()
	if err != nil {
		return authError(err)
	}
	if err := s.auth.ResetLimit(ctx, key); err != nil {
		slog.Warn("could not reset the attempts of a password change", "err", err)
	}
	if err := s.store.SetAdminPasswordAt(ctx, ad.ID); err != nil {
		return storeError(err)
	}
	s.record(ctx, a, "admin.password", ad.Email, "")
	return nil
}

// Admins lists the admins.
func (s *Service) Admins(ctx context.Context, a Actor) ([]Admin, error) {
	if err := needAdminRead(a); err != nil {
		return nil, err
	}
	list, err := s.store.Admins(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	return s.adminViews(ctx, list...)
}

// needAdminsManager: adding, changing and removing admins, which only an
// admin of the whole server signed in with a password does.
func needAdminsManager(a Actor, what string) error {
	if err := needSession(a, what); err != nil {
		return err
	}
	if !a.Admin {
		return errWholeServer
	}
	return nil
}

// CreateAdmin adds an admin with a password the creating admin passes on,
// who manages what access says.
func (s *Service) CreateAdmin(ctx context.Context, a Actor, email, password string, access AdminAccess) (Admin, error) {
	if err := needAdminsManager(a, "adding admins"); err != nil {
		return Admin{}, err
	}
	domains, err := s.adminDomains(ctx, access)
	if err != nil {
		return Admin{}, err
	}
	e, err := validAdminEmail(email)
	if err != nil {
		return Admin{}, err
	}
	if err := validatePassword(password); err != nil {
		return Admin{}, err
	}
	taken := coded(Conflict, "admin_address_taken", "there is an admin with the address {address} already", "address", e)
	if _, err := s.store.AdminByEmail(ctx, e); err == nil {
		return Admin{}, taken
	}
	release, ok := s.passwordCheck()
	if !ok {
		return Admin{}, errThrottled
	}
	au, err := s.pw.CreateUser(ctx, sesam.NewUser{Email: e}, password)
	release()
	if errors.Is(err, sesam.ErrEmailTaken) {
		return Admin{}, taken
	}
	if err != nil {
		return Admin{}, authError(err)
	}
	var ad store.Admin
	if domains == nil {
		ad, err = s.store.CreateAdmin(ctx, e, au.ID, false)
	} else {
		ad, err = s.store.CreateDomainAdmin(ctx, e, au.ID, domains)
	}
	if err != nil {
		s.dropAuthUser(ctx, au.ID)
		return Admin{}, storeError(err)
	}
	s.record(ctx, a, "admin.create", ad.Email, accessDetail(domains))
	v, err := s.adminViews(ctx, ad)
	if err != nil {
		return Admin{}, err
	}
	return v[0], nil
}

// SetAdminAccess changes what another admin manages: the whole server or
// only some domains. It takes effect with their next request, also for
// their access tokens. The last admin of the whole server stays one.
func (s *Service) SetAdminAccess(ctx context.Context, a Actor, id string, access AdminAccess) (Admin, error) {
	if err := needAdminsManager(a, "changing what admins manage"); err != nil {
		return Admin{}, err
	}
	if id == a.UserID {
		return Admin{}, coded(Conflict, "own_scope", "you cannot change what you manage yourself; ask another administrator")
	}
	cur, err := s.store.Admin(ctx, id)
	if err != nil {
		return Admin{}, storeError(err)
	}
	domains, err := s.adminDomains(ctx, access)
	if err != nil {
		return Admin{}, err
	}
	ad, err := s.store.SetAdminDomains(ctx, cur.ID, domains)
	if err != nil {
		return Admin{}, storeError(err)
	}
	s.record(ctx, a, "admin.access", ad.Email, accessDetail(domains))
	v, err := s.adminViews(ctx, ad)
	if err != nil {
		return Admin{}, err
	}
	return v[0], nil
}

// DeleteAdmin removes an admin; the last one who manages the whole server
// stays.
func (s *Service) DeleteAdmin(ctx context.Context, a Actor, id string) error {
	if err := needAdminsManager(a, "removing admins"); err != nil {
		return err
	}
	ad, err := s.store.Admin(ctx, id)
	if err != nil {
		return storeError(err)
	}
	if err := s.store.DeleteAdmin(ctx, ad.ID); err != nil {
		return storeError(err)
	}
	// The admin is gone, so their sessions sign in nowhere any more; the
	// sign-in user goes with them.
	if ad.AuthUserID != "" {
		s.dropAuthUser(ctx, ad.AuthUserID)
	}
	s.record(ctx, a, "admin.delete", ad.Email, "")
	return nil
}

// ResetAdminPassword sets a new password for the admin with the address,
// turns their two-factor sign-in off and ends all their sessions: local
// recovery on the server's command line (ownmail admin reset-password),
// never reachable over the network. Whoever lost their password may well
// have lost their phone too.
func (s *Service) ResetAdminPassword(ctx context.Context, email, password string) error {
	ad, err := s.store.AdminByEmail(ctx, email)
	if err != nil {
		return storeError(err)
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	au, err := authUserOf(ad)
	if err != nil {
		return err
	}
	on, err := s.twoFactorOn(ctx, au)
	if err != nil {
		return err
	}
	if on {
		if err := s.tf.Reset(ctx, au); err != nil {
			return newError(Internal, err)
		}
	}
	if err := s.pw.SetPassword(ctx, au, password); err != nil {
		return authError(err)
	}
	if err := s.store.SetAdminPasswordAt(ctx, ad.ID); err != nil {
		return storeError(err)
	}
	detail := "on the command line"
	if on {
		detail += "; two-factor sign-in turned off"
	}
	s.record(ctx, System, "admin.password-reset", ad.Email, detail)
	return nil
}

// NewPassword makes a random password that meets the rules, for the
// command line reset.
func NewPassword() string { return randomString(18) }

// runSessionCleanup removes ended sessions and old attempt counters now
// and then.
func (s *Service) runSessionCleanup(ctx context.Context) {
	for {
		if err := s.auth.DeleteExpired(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("could not remove ended sessions", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(sessionCleanupEvery):
		}
	}
}

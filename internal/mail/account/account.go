// Package account is the self-service API of the mail service: a mailbox
// signs in with its address and main password at https://<mail host>/ and
// manages its own account (docs/Groupware.md, G1). Caddy
// passes /account/api/… to the mail service's web socket (package web),
// which hands it to this handler.
//
// Security rules:
//
//   - Only the main password signs in here, also when the mailbox lets mail
//     programs in with app passwords only; app passwords never do
//     (signin.Checker.CheckMain on a Checker and hashing slots of its own).
//     With two-factor sign-in on, a code from an authenticator app or a
//     backup code is needed next (twofactor.go); mail programs never need
//     one.
//   - Sessions are sesam's (github.com/ownlabs-dev/sesam), in its auth_*
//     tables of mail.db: the mailbox signs in as the sesam user whose
//     username is its storage id. Only a hash of the 256-bit token is
//     stored; the token is only in the cookie __Host-ownmail_mailbox
//     (Secure, HttpOnly, SameSite=Strict), which this package sets itself.
//     Sessions end after IdleTimeout without a request, after MaxAge in any
//     case, on sign-out, and as soon as the mailbox is gone or its address
//     or password is another one than at sign-in (checked on every request
//     against the directory, so a reset by an admin ends them at once).
//     sesam lives here, in the mail service, and not in the control plane:
//     the mail service keeps its own data in mail.db and gets mailboxes
//     only through the pushed configuration.
//   - Every request that changes something needs the header
//     X-Ownmail-Request: 1, and is refused when the browser says it comes
//     from another site (Origin, Sec-Fetch-Site).
//   - Changes go through server.ApplyAccountChange, which reports them to
//     the panel with hashes and MACs only. A new app password is returned
//     once and never stored, logged or reported.
package account

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ownlabs-dev/panzerschrank"
	"github.com/ownlabs-dev/sesam/v2"
	"github.com/ownlabs-dev/sesam/v2/plugins/twofactor"

	"github.com/ownlabs-dev/ownmail/internal/lang"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/oauth"
	"github.com/ownlabs-dev/ownmail/internal/mail/server"
	"github.com/ownlabs-dev/ownmail/internal/mail/signin"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
	"github.com/ownlabs-dev/ownmail/internal/mail/web"
	"github.com/ownlabs-dev/ownmail/internal/mailsetup"
	"github.com/ownlabs-dev/ownmail/internal/passwd"
	"github.com/ownlabs-dev/ownmail/internal/textcode"
)

// Names and limits.
const (
	CookieName = "__Host-ownmail_mailbox"
	// CSRFHeader must be "1" on every request that changes something; the
	// administration API uses the same header (internal/api.CSRFHeader).
	CSRFHeader = "X-Ownmail-Request"

	IdleTimeout = 30 * time.Minute
	MaxAge      = 12 * time.Hour

	// HashSlots is how many passwords the self-service area hashes at the
	// same time, apart from the slots of mail programs.
	HashSlots = 1
	// MaxBodyBytes bounds a request body.
	MaxBodyBytes = 16 << 10
	// WriteLimit changes per session per WriteWindow.
	WriteLimit  = 30
	WriteWindow = 15 * time.Minute

	// MaxSessions bounds the sessions of one mailbox; signing in once more
	// ends the oldest.
	MaxSessions = 20

	// pruneEvery: how often ended sessions are deleted.
	pruneEvery = 10 * time.Minute
	// maxWriteWindows bounds the table of write limits.
	maxWriteWindows = 100_000
)

// Backend is what the handler needs of the mail service (*server.Server).
type Backend interface {
	Directory() *directory.Directory
	// ProfileSigner is the certificate the setup profile for Apple
	// devices is signed with; nil delivers it unsigned.
	ProfileSigner() *tls.Certificate
	Store() *storage.Store
	ApplyAccountChange(ctx context.Context, storageID string, ch config.AccountChange) (config.AccountChange, error)
	RecordEvent(config.Event)
	// ReleaseHeld lets a message waiting for moderators through to its
	// group (#154).
	ReleaseHeld(ctx context.Context, id string) error
	// SyncGroupShares gives the members of groups that calendars and
	// address books are shared with their shares (#155).
	SyncGroupShares(ctx context.Context) error
}

// Options configure a Handler.
type Options struct {
	Backend Backend
	Logger  *slog.Logger
	// Slots bound concurrent hashing; nil means passwd.NewSlots(HashSlots).
	Slots passwd.Slots
	// Now is the clock (tests); nil means time.Now.
	Now func() time.Time
	// OAuth is the authorization server of programs connected by address
	// (consent page, connected programs); nil offers none.
	OAuth *oauth.Server
	// TwoFactorKey seals the secrets of authenticator apps for two-factor
	// sign-in (twofactor.go): the mail service's own key,
	// <mail data>/secret.key. nil offers no two-factor sign-in.
	TwoFactorKey *panzerschrank.Box
}

// Handler serves /account/api/… (everything but health, which package web
// answers).
type Handler struct {
	opts   Options
	log    *slog.Logger
	signIn *signin.Checker
	// auth keeps the sessions (sesam, without a password plugin: the
	// password is checked by signIn against the directory).
	auth *sesam.Auth
	// tf is sesam's two-factor sign-in; nil without Options.TwoFactorKey.
	tf  *twofactor.Plugin
	mux *http.ServeMux

	wmu    sync.Mutex
	writes map[[32]byte]*writeWindow
}

type writeWindow struct {
	start time.Time
	n     int
}

// New returns the handler.
func New(opts Options) *Handler {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Slots == nil {
		opts.Slots = passwd.NewSlots(HashSlots)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	var tf *twofactor.Plugin
	var plugins []sesam.Plugin
	if opts.TwoFactorKey != nil {
		tf = twofactor.New(twofactor.Options{Box: opts.TwoFactorKey, Issuer: TwoFactorIssuer})
		plugins = append(plugins, tf)
	}
	auth, err := sesam.New(sesam.Config{
		Plugins: plugins,
		Store:   opts.Backend.Store().SignInStore(),
		// sesam's HTTP handler, cookie and request checks are not used:
		// this package sets its own cookie and checks requests itself.
		BaseURL: "https://localhost",
		Session: sesam.SessionConfig{IdleTimeout: IdleTimeout, MaxLifetime: MaxAge},
		Now:     opts.Now,
		Logger:  opts.Logger,
	})
	if err != nil {
		// The configuration is fixed and the tables are declared by
		// storage.Open: this is a programming error.
		panic("account: " + err.Error())
	}
	h := &Handler{
		opts:   opts,
		log:    opts.Logger,
		signIn: signin.New(signin.Options{Slots: opts.Slots, Event: opts.Backend.RecordEvent, Now: opts.Now}),
		auth:   auth,
		tf:     tf,
		writes: map[[32]byte]*writeWindow{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /account/api/session", h.createSession)
	mux.HandleFunc("DELETE /account/api/session", h.deleteSession)
	mux.HandleFunc("GET /account/api/me", h.authed(h.me))
	mux.HandleFunc("PUT /account/api/password", h.authed(h.changePassword))
	mux.HandleFunc("PUT /account/api/display-name", h.authed(h.setDisplayName))
	mux.HandleFunc("PUT /account/api/app-passwords-only", h.authed(h.setAppPasswordsOnly))
	mux.HandleFunc("POST /account/api/app-passwords", h.authed(h.createAppPassword))
	mux.HandleFunc("DELETE /account/api/app-passwords/{id}", h.authed(h.revokeAppPassword))
	mux.HandleFunc("GET /account/api/apple-setup", h.authed(h.appleSetup))
	mux.HandleFunc("PUT /account/api/delegations", h.authed(h.setDelegations))
	mux.HandleFunc("PUT /account/api/free-busy", h.authed(h.setFreeBusy))
	mux.HandleFunc("PUT /account/api/invitation-mail", h.authed(h.setInvitationMail))
	mux.HandleFunc("PUT /account/api/language", h.authed(h.setLanguage))
	mux.HandleFunc("PUT /account/api/signature", h.authed(h.setSignature))
	mux.HandleFunc("GET /account/api/moderation", h.authed(h.moderation))
	mux.HandleFunc("GET /account/api/moderation/{id}", h.authed(h.heldMessage))
	mux.HandleFunc("POST /account/api/moderation/{id}/release", h.authed(h.releaseHeld))
	mux.HandleFunc("DELETE /account/api/moderation/{id}", h.authed(h.discardHeld))
	mux.HandleFunc("GET /account/api/collections", h.authed(h.collections))
	mux.HandleFunc("GET /account/api/collections/{kind}/{name}/export", h.authed(h.exportCollection))
	mux.HandleFunc("POST /account/api/collections/{kind}/{name}/import", h.authed(h.importCollection))
	mux.HandleFunc("GET /account/api/collections/{kind}/{name}/shares", h.authed(h.collectionShares))
	mux.HandleFunc("PUT /account/api/collections/{kind}/{name}/shares", h.authed(h.setCollectionShares))
	mux.HandleFunc("GET /account/api/collections/received", h.authed(h.receivedCollections))
	mux.HandleFunc("GET /account/api/collections/people", h.authed(h.sharePeople))
	mux.HandleFunc("DELETE /account/api/collections/received/{id}", h.authed(h.removeReceived))
	mux.HandleFunc("GET /account/api/calendar", h.authed(h.calendar))
	mux.HandleFunc("GET /account/api/tasks", h.authed(h.tasks))
	mux.HandleFunc("GET /account/api/calendar/busy", h.authed(h.calendarBusy))
	mux.HandleFunc("GET /account/api/calendar/rooms", h.authed(h.calendarRooms))
	mux.HandleFunc("POST /account/api/calendar/invitation", h.authed(h.calendarInvitation))
	mux.HandleFunc("GET /account/api/contacts", h.authed(h.contacts))
	mux.HandleFunc("PUT /account/api/contacts/{book}/{id}", h.authed(h.putContact))
	mux.HandleFunc("DELETE /account/api/contacts/{book}/{id}", h.authed(h.deleteContact))
	h.twoFactorRoutes(mux)
	h.filterRoutes(mux)
	h.connectRoutes(mux)
	mux.HandleFunc("/account/api/", func(w http.ResponseWriter, r *http.Request) {
		writeCoded(w, http.StatusNotFound, "not_found", "Not found.")
	})
	h.mux = mux
	return h
}

var _ Backend = (*server.Server)(nil)

// Run deletes ended sessions now and then until ctx ends.
func (h *Handler) Run(ctx context.Context) {
	t := time.NewTicker(pruneEvery)
	defer t.Stop()
	for {
		h.Prune(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Prune deletes the sessions that have ended: idle, too old, or of a
// mailbox that is gone or has another address or password now.
func (h *Handler) Prune(ctx context.Context) {
	if err := h.prune(ctx); err != nil && ctx.Err() == nil {
		h.log.Error("mail: prune self-service sessions", "err", err)
	}
	now := h.opts.Now()
	h.wmu.Lock()
	for k, w := range h.writes {
		if now.Sub(w.start) >= WriteWindow {
			delete(h.writes, k)
		}
	}
	h.wmu.Unlock()
}

func (h *Handler) prune(ctx context.Context) error {
	st := h.opts.Backend.Store()
	if err := h.auth.DeleteExpired(ctx); err != nil {
		return err
	}
	if err := st.ClearOldAccountSessions(ctx); err != nil {
		return err
	}
	dir := h.opts.Backend.Directory()
	if dir.Hostname() == "" {
		// No configuration yet (right after a start): every mailbox would
		// look gone. The area answers nothing until there is one anyway.
		return nil
	}
	for offset := 0; ; {
		list, err := h.auth.Users(ctx, sesam.ListOptions{Limit: 100, Offset: offset})
		if err != nil {
			return err
		}
		for _, u := range list {
			if _, ok := dir.MailboxByStorageID(u.Username); !ok {
				if err := h.auth.DeleteUser(ctx, u.ID); err != nil && !errors.Is(err, sesam.ErrNotFound) {
					return err
				}
				if err := st.DeleteAccountSignIn(ctx, u.Username); err != nil {
					return err
				}
				continue
			}
			offset++
			if _, ok, err := h.current(ctx, u.Username); err != nil {
				return err
			} else if !ok {
				if _, err := h.auth.RevokeUserSessions(ctx, u.ID, ""); err != nil {
					return err
				}
			}
		}
		if len(list) < 100 {
			return nil
		}
	}
}

// ServeHTTP checks the host and, for changing requests, the CSRF rules.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	host := h.opts.Backend.Directory().Hostname()
	if host == "" || !strings.EqualFold(hostOnly(r.Host), host) {
		writeCoded(w, http.StatusNotFound, "not_found", "Not found.")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if msg := crossSite(r); msg != "" {
			writeError(w, http.StatusForbidden, msg)
			return
		}
	}
	h.mux.ServeHTTP(w, r)
}

// crossSite tells why a changing request is refused, or "".
func crossSite(r *http.Request) string {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return "Requests from other web sites are not allowed."
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, r.Host) {
			return "Requests from other web sites are not allowed."
		}
	}
	if r.Header.Get(CSRFHeader) != "1" {
		return "This request is missing the " + CSRFHeader + " header."
	}
	return ""
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		hostport = h
	}
	return strings.TrimSuffix(hostport, ".")
}

// ---- sessions ----

// session is a signed-in request.
type session struct {
	id      string         // sesam's id of the session (a hash of its token)
	userID  string         // the mailbox's sesam user
	mailbox config.Mailbox // a copy, as the directory has it now
}

// fingerprint ties the sessions of a mailbox to the password hash they
// were opened with.
func fingerprint(passwordHash string) string {
	// The label is stored data (in every session): never change it.
	s := sha256.Sum256([]byte("ownpanel self-service session\x00" + passwordHash))
	return hex.EncodeToString(s[:])
}

// current returns the mailbox with the storage id if its sessions are still
// valid for it: same address, same password as at sign-in.
func (h *Handler) current(ctx context.Context, storageID string) (*config.Mailbox, bool, error) {
	m, ok := h.opts.Backend.Directory().MailboxByStorageID(storageID)
	// A mailbox made shared has no password: its sessions end.
	if !ok || m.NoSignIn() {
		return nil, false, nil
	}
	a, ok, err := h.opts.Backend.Store().AccountSignIn(ctx, storageID)
	if err != nil || !ok || m.Address != a.Address || fingerprint(m.PasswordHash) != a.Credential {
		return nil, false, err
	}
	return m, true, nil
}

func (h *Handler) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieName, Value: value, Path: "/", MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func (h *Handler) clearCookie(w http.ResponseWriter) { h.setCookie(w, "", -1) }

// sessionToken reads the cookie; "" if there is none.
func sessionToken(r *http.Request) string {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

const errEnded = "Your session has ended. Sign in again."

// authed runs fn for a valid session; otherwise it answers 401 and ends
// what is left of the session. Changes are limited per session.
func (h *Handler) authed(fn func(http.ResponseWriter, *http.Request, *session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ended := func() {
			h.clearCookie(w)
			writeCoded(w, http.StatusUnauthorized, "session_ended", errEnded)
		}
		token := sessionToken(r)
		sess, u, err := h.auth.Session(r.Context(), token)
		if errors.Is(err, sesam.ErrUnauthenticated) {
			ended()
			return
		}
		if err != nil {
			h.fail(w, err)
			return
		}
		m, ok, err := h.current(r.Context(), u.Username)
		if err != nil {
			h.fail(w, err)
			return
		}
		if !ok {
			if err := h.auth.SignOut(r.Context(), token); err != nil {
				h.fail(w, err)
				return
			}
			ended()
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !h.allowWrite(sess.ID, h.opts.Now()) {
			writeCoded(w, http.StatusTooManyRequests, "too_many_changes", "Too many changes in a short time. Wait a few minutes and try again.")
			return
		}
		fn(w, r, &session{id: sess.ID, userID: u.ID, mailbox: *m})
	}
}

// allowWrite counts a change of the session; false when over WriteLimit.
func (h *Handler) allowWrite(sessionID string, now time.Time) bool {
	k := sha256.Sum256([]byte(sessionID))
	h.wmu.Lock()
	defer h.wmu.Unlock()
	wnd := h.writes[k]
	if wnd == nil || now.Sub(wnd.start) >= WriteWindow {
		if wnd == nil && len(h.writes) >= maxWriteWindows {
			return false
		}
		wnd = &writeWindow{start: now}
		h.writes[k] = wnd
	}
	if wnd.n >= WriteLimit {
		return false
	}
	wnd.n++
	return true
}

func clientIP(r *http.Request) netip.Addr {
	// Unknown clients share one bucket of the throttle: never trusted,
	// never unlimited.
	ip, _ := web.ClientIP(r)
	return ip
}

// createSession signs a mailbox in.
func (h *Handler) createSession(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Address  string `json:"address"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Address) == "" || in.Password == "" {
		writeCoded(w, http.StatusBadRequest, "credentials_needed", "Enter your address and password.")
		return
	}
	dir := h.opts.Backend.Directory()
	ip := clientIP(r)
	g, err := h.signIn.CheckMain(dir, ip, in.Address, in.Password)
	switch {
	case errors.Is(err, signin.ErrThrottled):
		writeCoded(w, http.StatusTooManyRequests, "too_many_sign_ins", "Too many failed sign-ins. Try again in 15 minutes.")
		return
	case err != nil:
		writeCoded(w, http.StatusUnauthorized, "wrong_credentials", "Wrong address or password.")
		return
	}
	token, sess, u, err := h.startSession(r.Context(), &g.Mailbox, sesam.SessionMeta{IP: ip.String(), UserAgent: r.UserAgent()})
	// The password was right; a code is needed next (twofactor.go). The
	// waiting sign-in is kept in a short-lived cookie the page can't read.
	var step *sesam.StepRequiredError
	if errors.As(err, &step) {
		h.setPendingCookie(w, step.Token, step.TTL)
		writeCoded(w, http.StatusAccepted, codeTwoFactorRequired, msgCodeNeeded)
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	h.setCookie(w, token, int(MaxAge/time.Second))
	h.writeMe(w, r, http.StatusOK, &session{id: sess.ID, userID: u.ID, mailbox: g.Mailbox})
}

// startSession opens a session for a mailbox whose password was just
// checked. Sessions opened with another address or password end, and so
// do the oldest beyond MaxSessions. With two-factor sign-in on it returns
// a *sesam.StepRequiredError instead (twofactor.go).
func (h *Handler) startSession(ctx context.Context, m *config.Mailbox, meta sesam.SessionMeta) (string, sesam.Session, sesam.User, error) {
	fail := func(err error) (string, sesam.Session, sesam.User, error) {
		return "", sesam.Session{}, sesam.User{}, err
	}
	storageID, address, passwordHash := m.StorageID, m.Address, m.PasswordHash
	u, err := h.auth.UserByUsername(ctx, storageID)
	if errors.Is(err, sesam.ErrNotFound) {
		u, err = h.auth.CreateUser(ctx, sesam.NewUser{Username: storageID})
		if errors.Is(err, sesam.ErrUsernameTaken) { // signed in at the same moment
			u, err = h.auth.UserByUsername(ctx, storageID)
		}
	}
	if err != nil {
		return fail(err)
	}
	st := h.opts.Backend.Store()
	cred := fingerprint(passwordHash)
	if a, ok, err := st.AccountSignIn(ctx, storageID); err != nil {
		return fail(err)
	} else if !ok || a.Address != address || a.Credential != cred {
		if _, err := h.auth.RevokeUserSessions(ctx, u.ID, ""); err != nil {
			return fail(err)
		}
		if err := st.SetAccountSignIn(ctx, storage.AccountSignIn{StorageID: storageID, Address: address, Credential: cred}); err != nil {
			return fail(err)
		}
	}
	if err := h.applyTwoFactorOff(ctx, m, u.ID); err != nil {
		return fail(err)
	}
	token, sess, err := h.auth.SignIn(ctx, u, meta)
	if err != nil {
		return fail(err)
	}
	if err := h.keepSessions(ctx, u.ID, sess.ID); err != nil {
		return fail(err)
	}
	return token, sess, u, nil
}

// keepSessions keeps the new session and the newest others of the user up
// to MaxSessions.
func (h *Handler) keepSessions(ctx context.Context, userID, newID string) error {
	list, err := h.auth.Sessions(ctx, userID)
	if err != nil {
		return err
	}
	kept := 0
	for _, o := range list {
		if o.ID == newID {
			continue
		}
		if kept++; kept < MaxSessions {
			continue
		}
		if err := h.auth.RevokeSession(ctx, userID, o.ID); err != nil && !errors.Is(err, sesam.ErrNotFound) {
			return err
		}
	}
	return nil
}

// deleteSession signs out; it succeeds also without a valid session.
func (h *Handler) deleteSession(w http.ResponseWriter, r *http.Request) {
	if err := h.auth.SignOut(r.Context(), sessionToken(r)); err != nil {
		h.fail(w, err)
		return
	}
	h.clearCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// ---- the account ----

type appPasswordView struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	CreatedAt       time.Time  `json:"created_at"`
	LastUsedAt      *time.Time `json:"last_used_at"`
	LastUsedNetwork string     `json:"last_used_network"`
	// SendOnly: a sending key (sends only, never reads mail).
	SendOnly bool `json:"send_only"`
}

type meView struct {
	Address          string            `json:"address"`
	DisplayName      string            `json:"display_name"`
	UsedBytes        int64             `json:"used_bytes"`
	Messages         int               `json:"messages"`
	QuotaBytes       int64             `json:"quota_bytes"`
	NearlyFull       bool              `json:"nearly_full"` // config.NearlyFull: from 90 % of the quota
	AppPasswords     []appPasswordView `json:"app_passwords"`
	AppPasswordsOnly bool              `json:"app_passwords_only"`
	// AppPasswordsAvailable is false while the panel has not set up app
	// passwords on this server.
	AppPasswordsAvailable bool `json:"app_passwords_available"`
	// UsesKnownDays is how far back the last use of app passwords is known.
	UsesKnownDays int                      `json:"uses_known_days"`
	Client        mailsetup.ClientSettings `json:"client"`
	// Warning is set only on the answer to a password change whose
	// password was changed but not everything that came with it.
	Warning string `json:"warning,omitempty"`
	// SharedWith are the mailboxes this one is shared with
	// (self-delegation); Access the mailboxes it may use.
	SharedWith []delegateView `json:"shared_with"`
	Access     []accessView   `json:"access"`
	// AIPrograms is how programs set up by hand reach the mailbox (its MCP
	// endpoint, G7).
	AIPrograms aiProgramsView `json:"ai_programs"`
	// FreeBusyShown: others in the organisation can see when the person
	// is busy (G5a; user data, not administered by the panel). Shared
	// mailboxes have no such setting.
	FreeBusyShown bool `json:"free_busy_shown"`
	// NotifyInvitations: the person gets a mail when an invitation, a
	// change or a cancellation from inside the organisation reaches their
	// calendar (G5b-1b; user data, on by default).
	NotifyInvitations bool `json:"notify_invitations"`
	// Language is the language of the mails the mail service writes to the
	// person ("en", "de"), as chosen in the mailbox area; "" before that.
	Language string `json:"language"`
	// Signature is the text the person signs their mail with ("" none).
	Signature string `json:"signature"`
	// Moderates are the groups whose waiting mail the person decides on.
	Moderates []string `json:"moderates"`
}

// aiProgramsView: Allowed is false when the domain owner kept the mailbox
// or its domain from AI programs; URL is the endpoint's address.
type aiProgramsView struct {
	Allowed bool   `json:"allowed"`
	URL     string `json:"url"`
}

// delegateView is a mailbox the signed-in one is shared with.
type delegateView struct {
	Address     string   `json:"address"`
	DisplayName string   `json:"display_name"`
	Rights      []string `json:"rights"`
}

// accessView is a mailbox the signed-in one may use.
type accessView struct {
	Address     string `json:"address"`
	DisplayName string `json:"display_name"`
	// Shared: a shared mailbox (else a person's mailbox delegated).
	Shared bool     `json:"shared"`
	Rights []string `json:"rights"`
	// Folder is where mail programs show its folders.
	Folder string `json:"folder"`
}

func (h *Handler) view(ctx context.Context, m *config.Mailbox) (meView, error) {
	dir := h.opts.Backend.Directory()
	st := h.opts.Backend.Store()
	u, err := st.Usage(ctx, m.StorageID)
	if err != nil {
		return meView{}, err
	}
	uses, err := st.AppPasswordUses(ctx, m.StorageID)
	if err != nil {
		return meView{}, err
	}
	v := meView{
		Address: m.Address, DisplayName: m.DisplayName, UsedBytes: u.Bytes, Messages: u.Messages, QuotaBytes: m.QuotaBytes,
		NearlyFull:   config.NearlyFull(u.Bytes, m.QuotaBytes),
		AppPasswords: []appPasswordView{}, AppPasswordsOnly: m.AppPasswordsOnly,
		AppPasswordsAvailable: dir.Config().AppPasswordKey != "",
		UsesKnownDays:         int(storage.EventRetention / (24 * time.Hour)),
		Client:                dir.ClientSettings(m.Address),
		AIPrograms:            aiProgramsView{Allowed: dir.MayUseAI(m), URL: "https://" + dir.Hostname() + "/mcp"},
	}
	hidden, err := st.FreeBusyHidden(ctx, m.StorageID)
	if err != nil {
		return meView{}, err
	}
	v.FreeBusyShown = !hidden
	if v.NotifyInvitations, err = st.InvitationMail(ctx, m.StorageID); err != nil {
		return meView{}, err
	}
	if v.Signature, err = st.Signature(ctx, m.StorageID); err != nil {
		return v, err
	}
	if v.Language, err = st.Language(ctx, m.StorageID); err != nil {
		return meView{}, err
	}
	v.Moderates = dir.Moderates(m.StorageID)
	if v.Moderates == nil {
		v.Moderates = []string{}
	}
	v.SharedWith, v.Access = []delegateView{}, []accessView{}
	for _, g := range dir.Grantees(m.StorageID) {
		v.SharedWith = append(v.SharedWith, delegateView{Address: g.Mailbox.Address, DisplayName: g.Mailbox.DisplayName, Rights: g.Rights.Names()})
	}
	for _, a := range dir.Access(m.StorageID) {
		v.Access = append(v.Access, accessView{Address: a.Mailbox.Address, DisplayName: a.Mailbox.DisplayName,
			Shared: a.Mailbox.Shared(), Rights: a.Rights.Names(), Folder: "Shared/" + a.Mailbox.Address})
	}
	for _, ap := range m.AppPasswords {
		pv := appPasswordView{ID: ap.ID, Name: ap.Name, CreatedAt: ap.Created.UTC(), SendOnly: ap.SendOnly}
		if u, ok := uses[ap.ID]; ok {
			at := u.At
			pv.LastUsedAt, pv.LastUsedNetwork = &at, u.Network
		}
		v.AppPasswords = append(v.AppPasswords, pv)
	}
	return v, nil
}

func (h *Handler) writeMe(w http.ResponseWriter, r *http.Request, status int, s *session) {
	v, err := h.view(r.Context(), &s.mailbox)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, status, v)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request, s *session) {
	h.writeMe(w, r, http.StatusOK, s)
}

// apply makes a change and answers with the account as it is afterwards.
func (h *Handler) apply(w http.ResponseWriter, r *http.Request, s *session, ch config.AccountChange) bool {
	if _, err := h.opts.Backend.ApplyAccountChange(r.Context(), s.mailbox.StorageID, ch); err != nil {
		h.changeFailed(w, err)
		return false
	}
	return true
}

// refreshed is the session's mailbox as the directory has it now.
func (h *Handler) refreshed(w http.ResponseWriter, r *http.Request, s *session) {
	m, ok := h.opts.Backend.Directory().MailboxByStorageID(s.mailbox.StorageID)
	if !ok {
		h.clearCookie(w)
		writeCoded(w, http.StatusUnauthorized, "session_ended", errEnded)
		return
	}
	s.mailbox = *m
	h.writeMe(w, r, http.StatusOK, s)
}

func (h *Handler) changeFailed(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, server.ErrUnknownMailbox):
		h.clearCookie(w)
		writeCoded(w, http.StatusUnauthorized, "session_ended", errEnded)
	case errors.Is(err, server.ErrTooManyAppPasswords):
		writeCoded(w, http.StatusConflict, "app_passwords_max", "You have as many app passwords as there can be ({max}). Revoke one you no longer use first.", "max", strconv.Itoa(config.MaxAppPasswords))
	case errors.Is(err, server.ErrNoAppPasswordKey):
		writeCoded(w, http.StatusConflict, "app_passwords_unavailable", "App passwords can't be created on this server yet. Ask the people who manage it.")
	case errors.Is(err, server.ErrInvalidChange):
		writeCoded(w, http.StatusBadRequest, "change_impossible", "That change isn't possible.")
	default:
		h.fail(w, err)
	}
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		CurrentPassword    string `json:"current_password"`
		NewPassword        string `json:"new_password"`
		RevokeAppPasswords bool   `json:"revoke_app_passwords"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.CurrentPassword == "" {
		writeCoded(w, http.StatusBadRequest, "current_password_needed", "Enter your current password.")
		return
	}
	switch err := config.CheckNewPassword(in.NewPassword); {
	case errors.Is(err, passwd.ErrLength):
		writeCoded(w, http.StatusBadRequest, "password_length", "The password must be between {min} and {max} characters long.",
			"min", strconv.Itoa(passwd.MinLength), "max", strconv.Itoa(passwd.MaxLength))
		return
	case errors.Is(err, config.ErrLooksLikeAppPassword):
		writeCoded(w, http.StatusBadRequest, "password_like_app_password", "This looks like an app password; choose another password.")
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, sentence(err.Error()))
		return
	}
	dir := h.opts.Backend.Directory()
	g, err := h.signIn.CheckMain(dir, clientIP(r), s.mailbox.Address, in.CurrentPassword)
	switch {
	case errors.Is(err, signin.ErrThrottled):
		writeCoded(w, http.StatusTooManyRequests, "too_many_wrong_passwords", "Too many wrong passwords. Try again in 15 minutes.")
		return
	case err != nil || g.StorageID != s.mailbox.StorageID:
		writeCoded(w, http.StatusBadRequest, "current_password_wrong", "Your current password isn't right.")
		return
	}
	hash, err := h.opts.Slots.Hash(in.NewPassword)
	if err != nil {
		h.fail(w, err)
		return
	}
	st := h.opts.Backend.Store()
	// This session stays signed in: the mailbox's sessions get the new
	// password's fingerprint first (and the old one back if the change
	// fails), every other session of the mailbox ends with the change.
	signIn := storage.AccountSignIn{StorageID: s.mailbox.StorageID, Address: s.mailbox.Address, Credential: fingerprint(hash)}
	if err := st.SetAccountSignIn(r.Context(), signIn); err != nil {
		h.fail(w, err)
		return
	}
	if _, err := h.opts.Backend.ApplyAccountChange(r.Context(), s.mailbox.StorageID, config.AccountChange{PasswordHash: hash}); err != nil {
		signIn.Credential = fingerprint(s.mailbox.PasswordHash)
		if rerr := st.SetAccountSignIn(context.WithoutCancel(r.Context()), signIn); rerr != nil {
			h.log.Error("mail: restore self-service sessions", "err", rerr)
		}
		h.changeFailed(w, err)
		return
	}
	if _, err := h.auth.RevokeUserSessions(r.Context(), s.userID, s.id); err != nil {
		h.log.Error("mail: end other self-service sessions", "err", err)
	}
	// The password is changed now: whatever happens to the app passwords,
	// the answer says so, and which are left.
	notRevoked := 0
	if in.RevokeAppPasswords {
		m, _ := h.opts.Backend.Directory().MailboxByStorageID(s.mailbox.StorageID)
		if m != nil {
			for _, ap := range m.AppPasswords {
				_, err := h.opts.Backend.ApplyAccountChange(r.Context(), s.mailbox.StorageID, config.AccountChange{AppPasswordID: ap.ID})
				if err != nil && !errors.Is(err, server.ErrInvalidChange) { // already revoked meanwhile
					h.log.Error("mail: revoke app password after a password change", "err", err)
					notRevoked++
				}
			}
		}
	}
	m, ok := h.opts.Backend.Directory().MailboxByStorageID(s.mailbox.StorageID)
	if !ok {
		h.clearCookie(w)
		writeCoded(w, http.StatusUnauthorized, "session_ended", errEnded)
		return
	}
	s.mailbox = *m
	v, err := h.view(r.Context(), &s.mailbox)
	if err != nil {
		h.fail(w, err)
		return
	}
	if notRevoked > 0 {
		v.Warning = notRevokedWarning(notRevoked)
	}
	writeJSON(w, http.StatusOK, v)
}

// notRevokedWarning says that the password was changed but n app
// passwords are still there.
func notRevokedWarning(n int) string {
	if n == 1 {
		return "Your password was changed, but 1 app password could not be deleted. Delete it below."
	}
	return "Your password was changed, but " + strconv.Itoa(n) + " app passwords could not be deleted. Delete them below."
}

func (h *Handler) setDisplayName(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		DisplayName string `json:"display_name"`
	}
	if !decode(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.DisplayName)
	if !config.ValidDisplayName(name) {
		writeCoded(w, http.StatusBadRequest, "name_invalid", `Use one line of at most {max} characters, without < > and ".`, "max", strconv.Itoa(config.MaxDisplayName))
		return
	}
	if name != s.mailbox.DisplayName && !h.apply(w, r, s, config.AccountChange{DisplayName: &name}) {
		return
	}
	h.refreshed(w, r, s)
}

// setDelegations replaces who the mailbox is shared with: personal
// mailboxes of the same organisation, each with its rights.
func (h *Handler) setDelegations(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		Grants []struct {
			Address string   `json:"address"`
			Rights  []string `json:"rights"`
		} `json:"grants"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.Grants) > config.MaxGrants {
		writeCoded(w, http.StatusBadRequest, "shares_max", "Your mailbox can be shared with at most {max} people.", "max", strconv.Itoa(config.MaxGrants))
		return
	}
	dir := h.opts.Backend.Directory()
	_, ownDomain, _ := config.SplitAddress(s.mailbox.Address)
	ownOrg, _ := dir.Organisation(ownDomain)
	grants := []config.Grant{}
	for _, g := range in.Grants {
		addr := directory.Normalize(g.Address)
		other, ok := dir.Mailbox(addr)
		_, d, _ := config.SplitAddress(addr)
		org, _ := dir.Organisation(d)
		switch {
		case addr == s.mailbox.Address:
			writeCoded(w, http.StatusBadRequest, "share_with_self", "You can't share your mailbox with yourself.")
			return
		case !ok || org != ownOrg:
			writeCoded(w, http.StatusBadRequest, "mailbox_unknown", "There is no mailbox {address} in your organisation.", "address", addr)
			return
		case other.NoSignIn():
			writeCoded(w, http.StatusBadRequest, "share_with_shared", "{address} is a shared mailbox; share with the people who use it instead.", "address", addr)
			return
		}
		r, err := config.ParseRights(g.Rights)
		if err != nil {
			writeCoded(w, http.StatusBadRequest, "rights_needed", "Choose what {address} may do.", "address", addr)
			return
		}
		if slices.ContainsFunc(grants, func(x config.Grant) bool { return x.StorageID == other.StorageID }) {
			writeCoded(w, http.StatusBadRequest, "listed_twice", "{address} is listed twice.", "address", addr)
			return
		}
		grants = append(grants, config.Grant{StorageID: other.StorageID, Rights: r.Names()})
	}
	if !sameGrants(grants, s.mailbox.Grants) && !h.apply(w, r, s, config.AccountChange{Grants: &grants}) {
		return
	}
	h.refreshed(w, r, s)
}

// sameGrants tells whether two lists give the same rights to the same
// mailboxes.
func sameGrants(a, b []config.Grant) bool {
	if len(a) != len(b) {
		return false
	}
	for _, x := range a {
		i := slices.IndexFunc(b, func(y config.Grant) bool { return y.StorageID == x.StorageID })
		if i < 0 {
			return false
		}
		rx, _ := config.ParseRights(x.Rights)
		ry, _ := config.ParseRights(b[i].Rights)
		if rx != ry {
			return false
		}
	}
	return true
}

func (h *Handler) setAppPasswordsOnly(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		AppPasswordsOnly *bool `json:"app_passwords_only"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.AppPasswordsOnly == nil {
		writeCoded(w, http.StatusBadRequest, "say_app_passwords_only", "Say whether only app passwords may be used.")
		return
	}
	on := *in.AppPasswordsOnly
	if on != s.mailbox.AppPasswordsOnly && !h.apply(w, r, s, config.AccountChange{AppPasswordsOnly: &on}) {
		return
	}
	h.refreshed(w, r, s)
}

// setFreeBusy turns showing others in the organisation when the person is
// busy on or off (G5a). It is user data in mail.db: nothing goes to the
// panel.
func (h *Handler) setFreeBusy(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		Shown *bool `json:"shown"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Shown == nil {
		writeCoded(w, http.StatusBadRequest, "say_free_busy", "Say whether others may see when you're busy.")
		return
	}
	if err := h.opts.Backend.Store().SetFreeBusyHidden(r.Context(), s.mailbox.StorageID, !*in.Shown); err != nil {
		h.fail(w, err)
		return
	}
	h.refreshed(w, r, s)
}

// setLanguage sets the language of the mails the mail service writes to
// the person: {"language": "de"}, as chosen in the mailbox area. It is
// user data in mail.db.
func (h *Handler) setLanguage(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		Language string `json:"language"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !lang.Valid(in.Language) {
		writeCoded(w, http.StatusBadRequest, "language_unknown", "Choose English (en) or German (de).")
		return
	}
	if err := h.opts.Backend.Store().SetLanguage(r.Context(), s.mailbox.StorageID, in.Language); err != nil {
		h.fail(w, err)
		return
	}
	h.refreshed(w, r, s)
}

// setSignature sets the text the person signs their mail with: plain
// text, line ends as they come, at most storage.MaxSignature characters.
func (h *Handler) setSignature(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		Signature *string `json:"signature"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Signature == nil {
		writeCoded(w, http.StatusBadRequest, "say_signature", "Give the signature, or an empty one for none.")
		return
	}
	sig := strings.TrimRight(strings.ReplaceAll(*in.Signature, "\r\n", "\n"), " \n\t")
	if !utf8.ValidString(sig) || utf8.RuneCountInString(sig) > storage.MaxSignature {
		writeCoded(w, http.StatusBadRequest, "signature_long", "A signature has at most 4000 characters.")
		return
	}
	if err := h.opts.Backend.Store().SetSignature(r.Context(), s.mailbox.StorageID, sig); err != nil {
		h.fail(w, err)
		return
	}
	h.refreshed(w, r, s)
}

// setInvitationMail turns the mail about invitations, changes and
// cancellations from inside the organisation on or off (G5b-1b). It is
// user data in mail.db: nothing goes to the panel.
func (h *Handler) setInvitationMail(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		On *bool `json:"on"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.On == nil {
		writeCoded(w, http.StatusBadRequest, "say_notify_invitations", "Say whether you want a message about invitations.")
		return
	}
	if err := h.opts.Backend.Store().SetInvitationMail(r.Context(), s.mailbox.StorageID, *in.On); err != nil {
		h.fail(w, err)
		return
	}
	h.refreshed(w, r, s)
}

func (h *Handler) createAppPassword(w http.ResponseWriter, r *http.Request, s *session) {
	var in struct {
		Name     string `json:"name"`
		SendOnly bool   `json:"send_only"`
	}
	if !decode(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeCoded(w, http.StatusBadRequest, "app_password_name_needed", `Enter the device or program, for example "Phone".`)
		return
	}
	if !config.ValidDisplayName(name) {
		writeCoded(w, http.StatusBadRequest, "name_invalid", `Use one line of at most {max} characters, without < > and ".`, "max", strconv.Itoa(config.MaxDisplayName))
		return
	}
	key := h.opts.Backend.Directory().Config().AppPasswordKey
	if key == "" {
		h.changeFailed(w, server.ErrNoAppPasswordKey)
		return
	}
	id, secret, token := config.NewAppPassword()
	ap := config.AppPassword{
		ID: id, Name: name, MAC: config.AppPasswordMAC(key, s.mailbox.StorageID, id, secret, in.SendOnly),
		Created: h.opts.Now().UTC().Truncate(time.Second), SendOnly: in.SendOnly,
	}
	if !h.apply(w, r, s, config.AccountChange{AppPassword: &ap}) {
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		AppPassword appPasswordView `json:"app_password"`
		Password    string          `json:"password"`
	}{appPasswordView{ID: ap.ID, Name: ap.Name, CreatedAt: ap.Created, SendOnly: ap.SendOnly}, token})
}

func (h *Handler) revokeAppPassword(w http.ResponseWriter, r *http.Request, s *session) {
	id := r.PathValue("id")
	found := false
	for _, ap := range s.mailbox.AppPasswords {
		found = found || ap.ID == id
	}
	if !config.ValidAppPasswordID(id) || !found {
		writeCoded(w, http.StatusNotFound, "app_password_gone", "That app password doesn't exist (anymore).")
		return
	}
	if !h.apply(w, r, s, config.AccountChange{AppPasswordID: id}) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) appleSetup(w http.ResponseWriter, r *http.Request, s *session) {
	body, err := mailsetup.SignedProfile(mailsetup.AppleProfile(s.mailbox.Address, h.opts.Backend.Directory().ClientSettings(s.mailbox.Address)),
		h.opts.Backend.ProfileSigner(), h.opts.Now())
	if err != nil {
		h.log.Warn("setup profile for Apple devices not signed", "err", err)
	}
	hd := w.Header()
	hd.Set("Content-Type", mailsetup.ProfileContentType)
	hd.Set("Content-Disposition", `attachment; filename="`+mailsetup.ProfileFileName(s.mailbox.Address)+`"`)
	hd.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// ---- helpers ----

// decode reads a JSON body of at most MaxBodyBytes into v; on failure it
// has answered.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "application/json") {
		writeCoded(w, http.StatusUnsupportedMediaType, "request_not_json", "Send the request as JSON.")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeCoded(w, http.StatusRequestEntityTooLarge, "request_too_large", "The request is too large.")
		} else {
			writeCoded(w, http.StatusBadRequest, "request_invalid", "The request isn't valid.")
		}
		return false
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		writeCoded(w, http.StatusBadRequest, "request_invalid", "The request isn't valid.")
		return false
	}
	return true
}

// sentence starts msg with a capital letter and ends it with a full stop.
func sentence(msg string) string {
	r, n := utf8.DecodeRuneInString(msg)
	msg = string(unicode.ToUpper(r)) + msg[n:]
	if !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	return msg
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// errorBody is an error answer: the message in English, and for most a
// "code" with the message's named values in "params", so the page can word
// it in the person's language.
type errorBody struct {
	Error  string            `json:"error"`
	Code   string            `json:"code,omitempty"`
	Params map[string]string `json:"params,omitempty"`
}

// writeCoded is writeError with a code: text is the English message with
// values as {name}, params the names and values (name, value, …). The test
// TestServerTexts writes the texts to the page's list
// (web/src/shared/servertexts/account.json).
func writeCoded(w http.ResponseWriter, status int, code, text string, params ...string) {
	msg, m := textcode.Fill(text, params...)
	writeJSON(w, status, errorBody{Error: msg, Code: code, Params: m})
}

// fail answers 500; the error goes to the log (store errors carry no
// secrets).
func (h *Handler) fail(w http.ResponseWriter, err error) {
	h.log.Error("mail: self-service request failed", "err", err)
	writeCoded(w, http.StatusInternalServerError, "server_failed", "Something went wrong on the server. Try again in a moment.")
}

// Grant tells whether r carries a valid session of the mailbox area, for
// the mail program in the browser (package jmap, Options.Authenticate):
// the same checks as the area's own requests, including the rules for
// requests that change something. ok is false without a session or when a
// rule is broken; the request is then not signed in.
func (h *Handler) Grant(r *http.Request) (signin.Grant, bool) {
	host := h.opts.Backend.Directory().Hostname()
	if host == "" || !strings.EqualFold(hostOnly(r.Host), host) {
		return signin.Grant{}, false
	}
	token := sessionToken(r)
	if token == "" {
		return signin.Grant{}, false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && crossSite(r) != "" {
		return signin.Grant{}, false
	}
	_, u, err := h.auth.Session(r.Context(), token)
	if err != nil {
		return signin.Grant{}, false
	}
	m, ok, err := h.current(r.Context(), u.Username)
	if err != nil || !ok {
		return signin.Grant{}, false
	}
	return signin.Grant{Mailbox: *m}, true
}

package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

func (s *Server) sessionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/setup", s.setupState)
	mux.HandleFunc("POST /api/setup", s.setup)
	mux.HandleFunc("GET /api/session", s.session)
	mux.HandleFunc("POST /api/session", s.signIn)
	mux.HandleFunc("POST /api/session/two-factor", s.signInTwoFactor)
	mux.HandleFunc("DELETE /api/session", s.signOut)
	mux.HandleFunc("PUT /api/session/password", s.changePassword)
	mux.HandleFunc("PUT /api/session/notices", s.setNotices)
	mux.HandleFunc("PUT /api/session/language", s.setLanguage)
	mux.HandleFunc("GET /api/session/two-factor", s.twoFactorStatus)
	mux.HandleFunc("POST /api/session/two-factor/setup", s.startTwoFactor)
	mux.HandleFunc("POST /api/session/two-factor/enable", s.enableTwoFactor)
	mux.HandleFunc("POST /api/session/two-factor/disable", s.disableTwoFactor)
	mux.HandleFunc("POST /api/session/two-factor/backup-codes", s.newBackupCodes)
	mux.HandleFunc("GET /api/admins", s.listAdmins)
	mux.HandleFunc("POST /api/admins", s.createAdmin)
	mux.HandleFunc("PUT /api/admins/{id}/access", s.setAdminAccess)
	mux.HandleFunc("DELETE /api/admins/{id}", s.deleteAdmin)
	mux.HandleFunc("GET /api/activity", s.activity)
}

func (s *Server) credentials(r *http.Request, email, password string) control.Credentials {
	return control.Credentials{Email: email, Password: password, ClientIP: s.ClientIP(r), UserAgent: r.UserAgent()}
}

// setupState tells whether the first-run setup is needed.
func (s *Server) setupState(w http.ResponseWriter, r *http.Request) {
	needed, err := s.Control.SetupRequired(r.Context())
	answer(w, http.StatusOK, map[string]bool{"setup_required": needed, "error_reports_offered": needed && s.Control.ErrorReportsOffered()}, err)
}

// setup creates the first admin with the setup code from the log and
// signs them in.
func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code     string `json:"code"`
		Email    string `json:"email"`
		Password string `json:"password"`
		// error_reports: send anonymous error reports (true) or not
		// (false); missing leaves the choice for the settings.
		ErrorReports *bool `json:"error_reports"`
	}
	if !decodeJSON(w, r, &body, `{"code": "…", "email": "…", "password": "…", "error_reports": false}`) {
		return
	}
	a, secret, err := s.Control.SetupWith(r.Context(), body.Code, s.credentials(r, body.Email, body.Password),
		control.SetupChoices{ErrorReports: body.ErrorReports})
	if err != nil {
		writeFailure(w, err)
		return
	}
	s.setSessionCookie(w, r, secret)
	writeJSON(w, http.StatusCreated, a)
}

// session tells whether setup is needed and who is signed in (admin null:
// nobody).
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	needed, err := s.Control.SetupRequired(r.Context())
	if err != nil {
		writeFailure(w, err)
		return
	}
	body := struct {
		SetupRequired bool `json:"setup_required"`
		// ErrorReportsOffered: the setup screen asks about error reports.
		ErrorReportsOffered bool `json:"error_reports_offered"`
		// SecureCookie: the browser keeps a sign-in only on an https://
		// page; the sign-in screen says so when it was opened without.
		SecureCookie bool           `json:"secure_cookie"`
		Admin        *control.Admin `json:"admin"`
	}{SetupRequired: needed, ErrorReportsOffered: needed && s.Control.ErrorReportsOffered(), SecureCookie: s.secureCookie(r)}
	if a := actorOf(r); a.Via != "" {
		me, err := s.Control.Me(r.Context(), a)
		if err != nil {
			writeFailure(w, err)
			return
		}
		body.Admin = &me
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body, `{"email": "…", "password": "…"}`) {
		return
	}
	a, secret, err := s.Control.SignIn(r.Context(), s.credentials(r, body.Email, body.Password))
	var step *control.TwoFactorRequired
	if errors.As(err, &step) {
		// No session yet: the waiting sign-in is kept in a short-lived
		// cookie the page cannot read, for POST /api/session/two-factor.
		s.setPendingCookie(w, r, step.Pending, step.TTL)
		writeErrorCode(w, http.StatusAccepted, step.Error(), control.CodeTwoFactorRequired)
		return
	}
	if err != nil {
		writeFailure(w, err)
		return
	}
	s.setSessionCookie(w, r, secret)
	writeJSON(w, http.StatusOK, a)
}

// signInTwoFactor finishes a sign-in that answered 202
// two_factor_required with a code from the authenticator app or a backup
// code.
func (s *Server) signInTwoFactor(w http.ResponseWriter, r *http.Request) {
	code, ok := twoFactorCode(w, r)
	if !ok {
		return
	}
	pending := ""
	if c, err := r.Cookie(s.pendingCookieName(r)); err == nil {
		pending = c.Value
	}
	a, secret, err := s.Control.SignInTwoFactor(r.Context(), pending, code, s.credentials(r, "", ""))
	if err != nil {
		if control.CodeOf(err) == control.CodeSignInExpired {
			s.clearPendingCookie(w, r)
		}
		writeFailure(w, err)
		return
	}
	s.clearPendingCookie(w, r)
	s.setSessionCookie(w, r, secret)
	writeJSON(w, http.StatusOK, a)
}

// pendingCookieName is the cookie of a sign-in that waits for a code,
// named like the session cookie (with __Host- where that is secure).
func (s *Server) pendingCookieName(r *http.Request) string {
	return s.sessionCookieName(r) + "_pending"
}

func (s *Server) setPendingCookie(w http.ResponseWriter, r *http.Request, token string, ttl time.Duration) {
	s.warnPlainHTTP(r)
	writeSessionCookie(w, s.pendingCookieName(r), token, max(int(ttl/time.Second), 1), s.secureCookie(r))
}

func (s *Server) clearPendingCookie(w http.ResponseWriter, r *http.Request) {
	writeSessionCookie(w, s.pendingCookieName(r), "", -1, s.secureCookie(r))
}

func (s *Server) twoFactorStatus(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.TwoFactorStatus(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) startTwoFactor(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.StartTwoFactor(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

// twoFactorCode reads {"code"} for the two-factor routes that need one.
func twoFactorCode(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body struct {
		Code string `json:"code"`
	}
	ok := decodeJSON(w, r, &body, `{"code": "123456"}`)
	return body.Code, ok
}

func (s *Server) enableTwoFactor(w http.ResponseWriter, r *http.Request) {
	code, ok := twoFactorCode(w, r)
	if !ok {
		return
	}
	v, err := s.Control.EnableTwoFactor(r.Context(), actorOf(r), code)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) disableTwoFactor(w http.ResponseWriter, r *http.Request) {
	code, ok := twoFactorCode(w, r)
	if !ok {
		return
	}
	if err := s.Control.DisableTwoFactor(r.Context(), actorOf(r), code); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) newBackupCodes(w http.ResponseWriter, r *http.Request) {
	code, ok := twoFactorCode(w, r)
	if !ok {
		return
	}
	v, err := s.Control.NewBackupCodes(r.Context(), actorOf(r), code)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.sessionCookieName(r)); err == nil {
		if err := s.Control.SignOut(r.Context(), c.Value); err != nil {
			writeFailure(w, err)
			return
		}
	}
	s.clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decodeJSON(w, r, &body, `{"current": "…", "new": "…"}`) {
		return
	}
	if err := s.Control.ChangePassword(r.Context(), actorOf(r), body.Current, body.New); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setNotices turns the mails about problems on or off for the signed-in
// admin: {"on": true}.
func (s *Server) setNotices(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On *bool `json:"on"`
	}
	if !decodeJSON(w, r, &body, `{"on": true}`) {
		return
	}
	if body.On == nil {
		writeError(w, http.StatusBadRequest, `say whether the mails about problems are on: {"on": true}`)
		return
	}
	v, err := s.Control.SetNotices(r.Context(), actorOf(r), *body.On)
	answer(w, http.StatusOK, v, err)
}

// setLanguage sets the language of the mails to the signed-in admin:
// {"language": "de"}.
func (s *Server) setLanguage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Language string `json:"language"`
	}
	if !decodeJSON(w, r, &body, `{"language": "de"}`) {
		return
	}
	v, err := s.Control.SetLanguage(r.Context(), actorOf(r), body.Language)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) listAdmins(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.Admins(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

// adminAccess is what an admin manages: the whole server (all_domains,
// the default when neither is given) or only the domains.
type adminAccess struct {
	AllDomains *bool    `json:"all_domains"`
	Domains    []string `json:"domains"`
}

func (b adminAccess) access() control.AdminAccess {
	all := b.Domains == nil
	if b.AllDomains != nil {
		all = *b.AllDomains
	}
	return control.AdminAccess{AllDomains: all, Domains: b.Domains}
}

func (s *Server) createAdmin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		adminAccess
	}
	if !decodeJSON(w, r, &body, `{"email": "…", "password": "…", "all_domains": true, "domains": ["…"]}`) {
		return
	}
	v, err := s.Control.CreateAdmin(r.Context(), actorOf(r), body.Email, body.Password, body.access())
	answer(w, http.StatusCreated, v, err)
}

// setAdminAccess changes what another admin manages.
func (s *Server) setAdminAccess(w http.ResponseWriter, r *http.Request) {
	var body adminAccess
	if !decodeJSON(w, r, &body, `{"all_domains": false, "domains": ["…"]}`) {
		return
	}
	v, err := s.Control.SetAdminAccess(r.Context(), actorOf(r), r.PathValue("id"), body.access())
	answer(w, http.StatusOK, v, err)
}

func (s *Server) deleteAdmin(w http.ResponseWriter, r *http.Request) {
	if err := s.Control.DeleteAdmin(r.Context(), actorOf(r), r.PathValue("id")); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// activity lists the newest entries of the activity log (?limit=, at most
// 500).
func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	v, err := s.Control.Activities(r.Context(), actorOf(r), limit)
	answer(w, http.StatusOK, v, err)
}

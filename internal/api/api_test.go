package api

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ownlabs-dev/panzerschrank"

	"github.com/ownlabs-dev/ownmail/internal/control"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// newPassword makes a password for a test, so no password-like literal is
// in the sources.
func newPassword() string {
	b := make([]byte, 15)
	rand.Read(b)
	return "pw-" + base64.RawURLEncoding.EncodeToString(b)
}

// wrong is a password that is never right.
var wrong = newPassword()

// jsonOf encodes key-value pairs as a JSON object.
func jsonOf(kv ...any) string {
	m := map[string]any{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b)
}

type env struct {
	t        *testing.T
	h        http.Handler
	srv      *Server
	svc      *control.Service
	st       *store.Store
	email    string
	password string
	cookie   string
}

// newEnv: OwnMail with the mail service mail (nil: none), not set up yet.
func newEnv(t *testing.T, mail control.MailService) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ownmail.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := panzerschrank.OpenKeyFile(filepath.Join(dir, panzerschrank.KeyFile))
	if err != nil {
		t.Fatal(err)
	}
	cfg := control.Config{
		Store:      st,
		Secrets:    box,
		MXResolver: mxHere{},
		Resolver:   noRecords{},
		Interfaces: func() ([]netip.Addr, error) { return nil, nil },
	}
	if mail != nil {
		cfg.Mail = mail
	}
	svc, err := control.New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Control: svc}
	return &env{t: t, h: srv.Handler(), srv: srv, svc: svc, st: st}
}

// setUp creates the first admin and keeps their session.
func (e *env) setUp() {
	e.t.Helper()
	e.email, e.password = "admin@example.org", newPassword()
	body, _ := json.Marshal(map[string]string{"code": e.svc.SetupCode(), "email": e.email, "password": e.password})
	rec := e.do(req{method: "POST", path: "/api/setup", body: string(body)})
	if rec.Code != 201 {
		e.t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
	e.cookie = sessionCookie(e.t, rec)
}

type req struct {
	method, path, body string
	cookie             string
	csrf               bool
	headers            map[string]string
	remote             string
	tls                bool
	host               string // Host header; "" means localhost
}

func (e *env) do(r req) *httptest.ResponseRecorder {
	e.t.Helper()
	hr := httptest.NewRequest(r.method, r.path, strings.NewReader(r.body))
	if r.host == "" {
		r.host = "localhost"
	}
	if r.cookie != "" {
		name := SessionCookie
		if r.tls || r.headers["X-Forwarded-Proto"] == "https" || !localHost(r.host) {
			name = SecureSessionCookie
		}
		hr.AddCookie(&http.Cookie{Name: name, Value: r.cookie})
	}
	if r.csrf {
		hr.Header.Set(CSRFHeader, "1")
	}
	for k, v := range r.headers {
		hr.Header.Set(k, v)
	}
	if r.remote != "" {
		hr.RemoteAddr = r.remote
	}
	if r.host != "" {
		hr.Host = r.host
	}
	if r.tls {
		hr.TLS = &tls.ConnectionState{}
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, hr)
	return rec
}

// as sends a request as the signed-in admin.
func (e *env) as(method, path, body string) *httptest.ResponseRecorder {
	return e.do(req{method: method, path: path, body: body, cookie: e.cookie, csrf: true})
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return v
}

func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if (c.Name == SessionCookie || c.Name == SecureSessionCookie) && c.Value != "" {
			return c.Value
		}
	}
	t.Fatal("no session cookie set")
	return ""
}

func keysOf(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func wantKeys(t *testing.T, raw json.RawMessage, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := keysOf(t, raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys %v, want %v in %s", got, want, raw)
	}
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, status int, msg string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d: %s", rec.Code, status, rec.Body)
	}
	if msg != "" {
		e := decode[struct {
			Error string `json:"error"`
		}](t, rec)
		if !strings.Contains(e.Error, msg) {
			t.Fatalf("error %q does not contain %q", e.Error, msg)
		}
	}
}

func TestSetupAndSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	rec := e.do(req{method: "GET", path: "/api/setup"})
	wantStatus(t, rec, 200, "")
	if !decode[map[string]bool](t, rec)["setup_required"] {
		t.Fatalf("setup %s", rec.Body)
	}
	rec = e.do(req{method: "GET", path: "/api/session"})
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "setup_required", "error_reports_offered", "secure_cookie", "admin")
	if !strings.Contains(rec.Body.String(), `"admin":null`) {
		t.Fatalf("session %s", rec.Body)
	}
	// Nothing but setup works before it.
	wantStatus(t, e.do(req{method: "GET", path: "/api/mail/domains"}), 401, "sign in")
	pw := newPassword()
	wantStatus(t, e.do(req{method: "POST", path: "/api/setup", body: jsonOf("code", "WRONG", "email", "a@example.org", "password", pw)}), 400, "setup code")
	wantStatus(t, e.do(req{method: "POST", path: "/api/setup", body: `{"code":5}`}), 400, "JSON")
	code := e.svc.SetupCode()
	if len(code) < 20 {
		t.Fatalf("setup code %q", code)
	}
	rec = e.do(req{method: "POST", path: "/api/setup", body: jsonOf("code", code, "email", "not an address", "password", pw)})
	wantStatus(t, rec, 400, "valid e-mail")
	// Besides the English text, the code and its values, which the web words in the person's language.
	coded := decode[struct {
		Error  string            `json:"error"`
		Code   string            `json:"code"`
		Params map[string]string `json:"params"`
	}](t, rec)
	if coded.Error != `"not an address" is not a valid e-mail address` || coded.Code != "address_invalid" || coded.Params["address"] != "not an address" {
		t.Fatalf("error answer %+v", coded)
	}

	e.setUp()
	rec = e.do(req{method: "GET", path: "/api/session", cookie: e.cookie})
	wantStatus(t, rec, 200, "")
	var s struct {
		SetupRequired bool           `json:"setup_required"`
		Admin         *control.Admin `json:"admin"`
	}
	json.Unmarshal(rec.Body.Bytes(), &s)
	if s.SetupRequired || s.Admin == nil || s.Admin.Email != "admin@example.org" {
		t.Fatalf("session %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "argon2") {
		t.Fatal("hash in the answer")
	}
	// Setup is done: the code no longer works, nor does a second setup.
	wantStatus(t, e.do(req{method: "POST", path: "/api/setup", body: jsonOf("code", code, "email", "b@example.org", "password", pw)}), 409, "set up already")

	// Sign in and out.
	wantStatus(t, e.do(req{method: "POST", path: "/api/session", body: jsonOf("email", "admin@example.org", "password", wrong)}), 401, "wrong")
	rec = e.do(req{method: "POST", path: "/api/session", body: jsonOf("email", "Admin@Example.org", "password", e.password)})
	wantStatus(t, rec, 200, "")
	second := sessionCookie(t, rec)
	c := rec.Result().Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Secure || c.Name != SessionCookie {
		t.Fatalf("cookie %+v", c)
	}
	// Changing requests need the CSRF header and the same origin.
	wantStatus(t, e.do(req{method: "PUT", path: "/api/settings", body: `{}`, cookie: second}), 403, CSRFHeader)
	wantStatus(t, e.do(req{method: "PUT", path: "/api/settings", body: `{}`, cookie: second, csrf: true,
		headers: map[string]string{"Origin": "https://evil.example"}}), 403, "other web sites")
	wantStatus(t, e.do(req{method: "PUT", path: "/api/settings", body: `{}`, cookie: second, csrf: true}), 200, "")
	wantStatus(t, e.do(req{method: "DELETE", path: "/api/session", cookie: second, csrf: true}), 204, "")
	wantStatus(t, e.do(req{method: "GET", path: "/api/settings", cookie: second}), 401, "")
	wantStatus(t, e.do(req{method: "GET", path: "/api/settings", cookie: e.cookie}), 200, "")

	// A new password ends the other sessions.
	rec = e.do(req{method: "POST", path: "/api/session", body: jsonOf("email", "admin@example.org", "password", e.password)})
	other := sessionCookie(t, rec)
	next := newPassword()
	wantStatus(t, e.as("PUT", "/api/session/password", jsonOf("current", wrong, "new", next)), 400, "current password")
	wantStatus(t, e.as("PUT", "/api/session/password", jsonOf("current", e.password, "new", next)), 204, "")
	wantStatus(t, e.do(req{method: "GET", path: "/api/settings", cookie: other}), 401, "")
	wantStatus(t, e.as("GET", "/api/settings", ""), 200, "")

	// Mails about problems: on by default; the admin turns them off and on,
	// never with an access token.
	if me := decode[struct{ Admin control.Admin }](t, e.as("GET", "/api/session", "")); !me.Admin.Notices {
		t.Fatalf("mails off by default: %+v", me.Admin)
	}
	wantStatus(t, e.as("PUT", "/api/session/notices", `{}`), 400, "Say whether")
	rec = e.as("PUT", "/api/session/notices", jsonOf("on", false))
	wantStatus(t, rec, 200, "")
	if decode[control.Admin](t, rec).Notices {
		t.Fatal("mails still on")
	}
	self, err := e.svc.SessionActor(context.Background(), e.cookie)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := e.svc.CreateToken(context.Background(), self, "writer", "write", 0)
	if err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.do(req{method: "PUT", path: "/api/session/notices", body: jsonOf("on", true),
		headers: map[string]string{"Authorization": "Bearer " + tok.Secret}}), 403, "signed in with a password")
	wantStatus(t, e.as("PUT", "/api/session/notices", jsonOf("on", true)), 200, "")

	// The language of the mails: none chosen at first, then what the web says.
	if me := decode[struct{ Admin control.Admin }](t, e.as("GET", "/api/session", "")); me.Admin.Language != "" {
		t.Fatalf("a language before choosing one: %+v", me.Admin)
	}
	wantStatus(t, e.as("PUT", "/api/session/language", jsonOf("language", "fr")), 400, "not a language")
	rec = e.as("PUT", "/api/session/language", jsonOf("language", "de"))
	wantStatus(t, rec, 200, "")
	if decode[control.Admin](t, rec).Language != "de" {
		t.Fatal("language not kept")
	}
	wantStatus(t, e.do(req{method: "PUT", path: "/api/session/language", body: jsonOf("language", "en"),
		headers: map[string]string{"Authorization": "Bearer " + tok.Secret}}), 403, "signed in with a password")

	// More admins.
	rec = e.as("POST", "/api/admins", jsonOf("email", "second@example.org", "password", newPassword()))
	wantStatus(t, rec, 201, "")
	wantKeys(t, rec.Body.Bytes(), "id", "email", "created_at", "all_domains", "domains", "two_factor", "notices", "language")
	added := decode[control.Admin](t, rec)
	id := added.ID
	if !added.AllDomains {
		t.Fatalf("without a choice an admin manages the whole server: %+v", added)
	}
	// Admins of some domains: the domains must be there.
	wantStatus(t, e.as("POST", "/api/admins", `{"email": "third@example.org", "password": "`+newPassword()+`", "all_domains": false}`), 400, "at least one domain")
	wantStatus(t, e.as("POST", "/api/admins", `{"email": "third@example.org", "password": "`+newPassword()+`", "domains": ["nope.example"]}`), 400, "not enabled")
	wantStatus(t, e.as("PUT", "/api/admins/"+id+"/access", `{"all_domains": false, "domains": ["nope.example"]}`), 400, "not enabled")
	wantStatus(t, e.as("PUT", "/api/admins/missing/access", `{"all_domains": true}`), 404, "")
	rec = e.as("PUT", "/api/admins/"+id+"/access", `{"all_domains": true}`)
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "id", "email", "created_at", "all_domains", "domains", "two_factor", "notices", "language")
	if list := decode[[]control.Admin](t, e.as("GET", "/api/admins", "")); len(list) != 2 {
		t.Fatalf("admins %v", list)
	}
	wantStatus(t, e.as("DELETE", "/api/admins/"+id, ""), 204, "")
	me := decode[[]control.Admin](t, e.as("GET", "/api/admins", ""))[0].ID
	wantStatus(t, e.as("DELETE", "/api/admins/"+me, ""), 409, "last admin")
	rec = e.as("GET", "/api/activity?limit=5", "")
	wantStatus(t, rec, 200, "")
	if list := decode[[]control.Activity](t, rec); len(list) == 0 || len(list) > 5 {
		t.Fatalf("activity %s", rec.Body)
	}
	wantStatus(t, e.as("GET", "/api/nothing", ""), 404, "No such API endpoint")
}

func TestSignInThrottled(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	e.setUp()
	for range 5 {
		wantStatus(t, e.do(req{method: "POST", path: "/api/session", body: jsonOf("email", "admin@example.org", "password", wrong)}), 401, "")
	}
	wantStatus(t, e.do(req{method: "POST", path: "/api/session", body: jsonOf("email", "admin@example.org", "password", e.password)}), 429, "Too many")
}

func TestTrustedProxies(t *testing.T) {
	t.Parallel()
	trusted, err := ParseTrustedProxies("10.0.0.0/8, 192.168.1.5")
	if err != nil || len(trusted) != 2 {
		t.Fatalf("%v %v", trusted, err)
	}
	if _, err := ParseTrustedProxies("not-an-address"); err == nil {
		t.Fatal("bad proxy accepted")
	}
	s := &Server{TrustedProxies: trusted}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.9:4000"
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	r.Header.Set("X-Forwarded-Proto", "https")
	if ip := s.ClientIP(r); ip != "203.0.113.9" || s.IsHTTPS(r) {
		t.Fatalf("untrusted peer believed: %s %v", ip, s.IsHTTPS(r))
	}
	r.RemoteAddr = "10.1.2.3:4000"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 198.51.100.1, 192.168.1.5")
	if ip := s.ClientIP(r); ip != "198.51.100.1" || !s.IsHTTPS(r) {
		t.Fatalf("trusted proxy: %s %v", ip, s.IsHTTPS(r))
	}
	r.Header.Set("X-Forwarded-For", "garbage")
	if ip := s.ClientIP(r); ip != "10.1.2.3" {
		t.Fatalf("garbage: %s", ip)
	}
	// Over HTTPS the cookie has the __Host- prefix.
	e := newEnv(t, nil)
	e.srv.TrustedProxies = trusted
	body, _ := json.Marshal(map[string]string{"code": e.svc.SetupCode(), "email": "a@example.org", "password": newPassword()})
	rec := e.do(req{method: "POST", path: "/api/setup", body: string(body), remote: "10.0.0.1:1", headers: map[string]string{"X-Forwarded-Proto": "https"}})
	wantStatus(t, rec, 201, "")
	c := rec.Result().Cookies()[0]
	if c.Name != SecureSessionCookie || !c.Secure {
		t.Fatalf("cookie %+v", c)
	}
}

func TestSettingsRoutes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, &fakeMailService{})
	e.setUp()
	rec := e.as("GET", "/api/settings", "")
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "mail_host", "mail_host_locked", "postmaster_address", "server_ips", "server_ips_locked", "detected_ips",
		"acme_email", "acme_email_locked", "tls_mode", "mail_blocklists", "mail_blocklists_default", "mail_junk_score", "mail_greylisting", "mail_relay", "mail_incoming_relays", "mail_check_service", "mail_check_service_default",
		"mail_malware_lists", "mail_malware_spamhaus_key", "reach_check_url", "reach_check_off")
	rec = e.as("PUT", "/api/settings", `{"mail_host":"Mail.Example.net","server_ips":["203.0.113.5"],"mail_greylisting":true}`)
	wantStatus(t, rec, 200, "")
	s := decode[control.Settings](t, rec)
	if s.MailHost != "mail.example.net" || !slices.Equal(s.ServerIPs, []string{"203.0.113.5"}) || !s.MailGreylisting || s.TLSMode != "internal" {
		t.Fatalf("settings %s", rec.Body)
	}
	// The relay: saved with its password, which never comes back.
	rec = e.as("PUT", "/api/settings", `{"mail_relay":{"host":"smtp.relay.example","port":587,"username":"me","password":"relay-secret"}}`)
	wantStatus(t, rec, 200, "")
	if s := decode[control.Settings](t, rec); s.MailRelay == nil || !s.MailRelay.PasswordSet || strings.Contains(rec.Body.String(), "relay-secret") {
		t.Fatalf("relay %s", rec.Body)
	}
	wantStatus(t, e.as("PUT", "/api/settings", `{"mail_relay":{"host":"other.example","port":587,"username":"me"}}`), 400, "password")
	rec = e.as("PUT", "/api/settings", `{"mail_relay":{"host":""}}`)
	if s := decode[control.Settings](t, rec); rec.Code != 200 || s.MailRelay != nil {
		t.Fatalf("relay removed %s", rec.Body)
	}
	wantStatus(t, e.as("PUT", "/api/settings", `{"server_ips":"x"}`), 400, "server addresses")
	wantStatus(t, e.as("PUT", "/api/settings", `{"mail_host":"203.0.113.5"}`), 400, "not an IP address")
	wantStatus(t, e.do(req{method: "GET", path: "/api/settings"}), 401, "")
}

var _ control.MailService = (*fakeMailService)(nil)
var _ = config.Config{}

// TestCookieBehindProxy: plain HTTP to a real name means a reverse proxy
// terminates HTTPS in front, trusted or not: the cookie is secure anyway.
// Only localhost, loopback addresses or -insecure-http get a plain one.
func TestCookieBehindProxy(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	pw := newPassword()
	body := jsonOf("code", e.svc.SetupCode(), "email", "a@example.org", "password", pw)
	// The proxy is not trusted: its X-Forwarded-Proto is not believed, but
	// the cookie is secure all the same.
	rec := e.do(req{method: "POST", path: "/api/setup", body: body, host: "mail.example.com", remote: "10.0.0.1:1",
		headers: map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-For": "198.51.100.1"}})
	wantStatus(t, rec, 201, "")
	c := rec.Result().Cookies()[0]
	if c.Name != SecureSessionCookie || !c.Secure || !c.HttpOnly {
		t.Fatalf("cookie %+v", c)
	}
	cookie := c.Value
	wantStatus(t, e.do(req{method: "GET", path: "/api/settings", cookie: cookie, host: "mail.example.com"}), 200, "")
	// The same cookie under the plain name is not taken on that host.
	hr := httptest.NewRequest("GET", "/api/settings", nil)
	hr.Host = "mail.example.com"
	hr.AddCookie(&http.Cookie{Name: SessionCookie, Value: cookie})
	plain := httptest.NewRecorder()
	e.h.ServeHTTP(plain, hr)
	wantStatus(t, plain, 401, "")

	for _, c := range []struct {
		host     string
		insecure bool
		secure   bool
	}{
		{"localhost:8080", false, false},
		{"127.0.0.1:8080", false, false},
		{"[::1]:8080", false, false},
		{"mail.localhost", false, false},
		{"mail.example.com", false, true},
		{"mail.example.com", true, false},
		{"192.0.2.10:8080", false, true},
	} {
		e.srv.InsecureHTTP = c.insecure
		rec := e.do(req{method: "POST", path: "/api/session", body: jsonOf("email", "a@example.org", "password", pw), host: c.host})
		wantStatus(t, rec, 200, "")
		got := rec.Result().Cookies()[0]
		if got.Secure != c.secure || (got.Name == SecureSessionCookie) != c.secure {
			t.Errorf("%s insecure=%v: %+v", c.host, c.insecure, got)
		}
	}
}

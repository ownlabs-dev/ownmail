package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/control"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// The routes for rooms and equipment, sharing, a mailbox's filters and
// two-factor sign-in, MTA-STS, new backup codes and testing a relay: each
// is wired with its method, decodes its body, answers in its shape and
// refuses whoever may not use it. The rules themselves are tested in
// internal/control; here only that the routes pass them on.

// fullMail is a mail service that knows rooms and equipment, keeps the
// filters of each mailbox and tests relays (without the network).
type fullMail struct {
	*fakeMailService
	mu      sync.Mutex
	rules   map[string]config.MailRules
	relays  []config.Relay
	relayOK bool
}

func newFullMail() *fullMail {
	return &fullMail{fakeMailService: &fakeMailService{}, rules: map[string]config.MailRules{}, relayOK: true}
}

func (f *fullMail) Status(ctx context.Context) (config.Status, error) {
	st, err := f.fakeMailService.Status(ctx)
	st.Kinds = []string{config.KindPersonal, config.KindShared, config.KindResource}
	return st, err
}

func (f *fullMail) MailRules(_ context.Context, id string) (config.MailRules, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rules[id]
	if !ok {
		r = config.MailRules{Managed: true}
	}
	return r, nil
}

func (f *fullMail) SetOutOfOffice(_ context.Context, id string, ch config.OutOfOfficeChange) (config.MailRules, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.rules[id]
	if !r.Managed && r.ActiveScript != "" && !ch.Replace {
		return r, &config.Error{Status: 409, Msg: "hand-written"}
	}
	r.Managed, r.OutOfOffice = true, ch.OutOfOffice
	r.OutOfOffice.SetAt = time.Now()
	f.rules[id] = r
	return r, nil
}

func (f *fullMail) SetForwarding(_ context.Context, id string, ch config.ForwardingChange) (config.MailRules, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.rules[id]
	r.Managed, r.Forwarding = true, ch.Forwarding
	r.Forwarding.SetAt = time.Now()
	f.rules[id] = r
	return r, nil
}

func (f *fullMail) CheckRelay(_ context.Context, r config.Relay) (config.RelayCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.relays = append(f.relays, r)
	if !f.relayOK {
		return config.RelayCheck{}, errors.New("cannot reach the mail service")
	}
	if r.Password != "right" {
		return config.RelayCheck{OK: false, Error: "535 authentication failed"}, nil
	}
	return config.RelayCheck{OK: true}, nil
}

// routesEnv: example.com with info@ (personal), team@ (shared) and room@
// (a room); other.example with a mailbox, managed by an admin of only
// that domain (other); a read-only token of the admin of everything.
type routesEnv struct {
	*env
	mail             *fullMail
	info, team, room string // mailbox ids on example.com
	otherBox         string
	other            string // session cookie of the admin of other.example
	reader, writer   string // Authorization headers: tokens of the admin
	otherReader      string // a read token of the domain admin
}

func newRoutesEnv(t *testing.T) *routesEnv {
	t.Helper()
	mail := newFullMail()
	e := &routesEnv{env: newMailEnvWith(t, mail), mail: mail}
	wantStatus(t, e.as("PUT", "/api/settings", `{"mail_host":"mail.example.net"}`), 200, "")
	for _, d := range []string{"example.com", "other.example"} {
		wantStatus(t, e.as("POST", "/api/mail/domains", jsonOf("domain", d)), 201, "")
	}
	mk := func(domain string, kv ...any) string {
		t.Helper()
		rec := e.as("POST", "/api/mail/domains/"+domain+"/mailboxes", jsonOf(kv...))
		wantStatus(t, rec, 201, "")
		return decode[control.Mailbox](t, rec).ID
	}
	e.info = mk("example.com", "local_part", "info", "password", newPassword())
	e.team = mk("example.com", "local_part", "team", "kind", "shared")
	e.room = mk("example.com", "local_part", "room", "kind", "resource")
	e.otherBox = mk("other.example", "local_part", "me", "password", newPassword())

	pw := newPassword()
	wantStatus(t, e.as("POST", "/api/admins", jsonOf("email", "dom@example.org", "password", pw, "domains", []string{"other.example"})), 201, "")
	rec := e.do(req{method: "POST", path: "/api/session", body: jsonOf("email", "dom@example.org", "password", pw), csrf: true})
	wantStatus(t, rec, 200, "")
	e.other = sessionCookie(t, rec)

	token := func(cookie, access string) string {
		t.Helper()
		rec := e.do(req{method: "POST", path: "/api/tokens", body: jsonOf("name", "t-"+access, "access", access), cookie: cookie, csrf: true})
		wantStatus(t, rec, 201, "")
		var tok struct{ Token string }
		json.Unmarshal(rec.Body.Bytes(), &tok)
		return "Bearer " + tok.Token
	}
	e.reader, e.writer = token(e.cookie, "read"), token(e.cookie, "write")
	e.otherReader = token(e.other, "read")
	return e
}

func (e *routesEnv) bearer(auth, method, path, body string) *httptest.ResponseRecorder {
	return e.do(req{method: method, path: path, body: body, headers: map[string]string{"Authorization": auth}})
}

func (e *routesEnv) asOther(method, path, body string) *httptest.ResponseRecorder {
	return e.do(req{method: method, path: path, body: body, cookie: e.other, csrf: true})
}

var (
	bookingKeys = []string{"type", "auto", "bookers", "window_days", "max_minutes", "max_booked_minutes", "capacity"}
	rulesKeys   = []string{"out_of_office", "forwarding", "hand_written", "may_forward"}
)

// TestMailboxRoutes: each route as the admin (success and its answer),
// with a body it cannot read, and refused to a request without
// credentials, a session without the CSRF header, a read-only token
// (writes) and the admin of another domain (not found).
func TestMailboxRoutes(t *testing.T) {
	t.Parallel()
	e := newRoutesEnv(t)
	box := func(id string) string { return "/api/mail/mailboxes/" + id }
	mailbox := func(check func(t *testing.T, m control.Mailbox)) func(t *testing.T, rec *httptest.ResponseRecorder) {
		return func(t *testing.T, rec *httptest.ResponseRecorder) {
			wantKeys(t, rec.Body.Bytes(), mailboxKeys...)
			check(t, decode[control.Mailbox](t, rec))
		}
	}
	rules := func(check func(t *testing.T, r control.MailboxRules)) func(t *testing.T, rec *httptest.ResponseRecorder) {
		return func(t *testing.T, rec *httptest.ResponseRecorder) {
			wantKeys(t, rec.Body.Bytes(), rulesKeys...)
			check(t, decode[control.MailboxRules](t, rec))
		}
	}
	for _, c := range []struct {
		name, method, path, body string
		status                   int
		check                    func(t *testing.T, rec *httptest.ResponseRecorder)
		// badBody is a body the route cannot decode ("" when it reads none).
		badBody string
		// write: refused to a read-only token; otherPath: the same on
		// another domain's mailbox ("" when the route names none).
		write     bool
		otherPath string
	}{
		{name: "mailbox kinds", method: "GET", path: "/api/mail/mailbox-kinds", status: 200,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				wantKeys(t, rec.Body.Bytes(), "kinds")
				if k := decode[map[string][]string](t, rec)["kinds"]; !slices.Equal(k, []string{"personal", "shared", "resource"}) {
					t.Fatalf("kinds %v", k)
				}
			}},
		{name: "keep sent copy", method: "PUT", path: box(e.team) + "/keep-sent-copy", body: `{"keep_sent_copy":true}`, status: 200,
			check: mailbox(func(t *testing.T, m control.Mailbox) {
				if !m.KeepSentCopy || m.Kind != config.KindShared {
					t.Fatalf("mailbox %+v", m)
				}
			}), badBody: `{"keep_sent_copy":"yes"}`, write: true, otherPath: box(e.otherBox) + "/keep-sent-copy"},
		{name: "keep sent copy, value missing", method: "PUT", path: box(e.team) + "/keep-sent-copy", body: `{}`, status: 400},
		{name: "keep sent copy of a personal mailbox", method: "PUT", path: box(e.info) + "/keep-sent-copy", body: `{"keep_sent_copy":true}`, status: 400},
		{name: "booking", method: "PUT", path: box(e.room) + "/booking",
			body:   `{"type":"equipment","auto":"manual","bookers":["info@example.com"],"window_days":30,"max_minutes":120,"max_booked_minutes":600,"capacity":4}`,
			status: 200,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				var raw struct {
					Booking json.RawMessage `json:"booking"`
				}
				json.Unmarshal(rec.Body.Bytes(), &raw)
				wantKeys(t, raw.Booking, bookingKeys...)
				m := decode[control.Mailbox](t, rec)
				b := m.Booking
				if b == nil || b.Type != "equipment" || b.Auto != "manual" || b.WindowDays != 30 || b.MaxMinutes != 120 ||
					b.MaxBookedMinutes != 600 || b.Capacity != 4 || len(b.Bookers) != 1 || b.Bookers[0].Address != "info@example.com" ||
					b.Bookers[0].MailboxID != e.info {
					t.Fatalf("booking %s", rec.Body)
				}
			}, badBody: `{"type":"room","window_days":"soon"}`, write: true, otherPath: box(e.otherBox) + "/booking"},
		{name: "booking of a personal mailbox", method: "PUT", path: box(e.info) + "/booking", body: `{"type":"room"}`, status: 400},
		{name: "booking with an unknown type", method: "PUT", path: box(e.room) + "/booking", body: `{"type":"car"}`, status: 400},
		{name: "grant", method: "PUT", path: box(e.team) + "/grants", body: `{"address":"info@example.com","rights":["read","send-as"]}`, status: 200,
			check: mailbox(func(t *testing.T, m control.Mailbox) {
				if len(m.SharedWith) != 1 || m.SharedWith[0].MailboxID != e.info || !slices.Equal(m.SharedWith[0].Rights, []string{"read", "send-as"}) {
					t.Fatalf("grants %+v", m.SharedWith)
				}
			}), badBody: `{"address":"info@example.com","rights":"read"}`, write: true, otherPath: box(e.otherBox) + "/grants"},
		{name: "grant to a mailbox outside", method: "PUT", path: box(e.team) + "/grants", body: `{"address":"me@other.example","rights":["read"]}`, status: 400},
		{name: "remove grant", method: "DELETE", path: box(e.team) + "/grants/" + e.info, status: 200,
			check: mailbox(func(t *testing.T, m control.Mailbox) {
				if len(m.SharedWith) != 0 {
					t.Fatalf("grants %+v", m.SharedWith)
				}
			}), write: true, otherPath: box(e.otherBox) + "/grants/" + e.info},
		{name: "remove a grant that is not there", method: "DELETE", path: box(e.team) + "/grants/" + e.info, status: 404},
		{name: "turn off two-factor", method: "POST", path: box(e.info) + "/two-factor/off", status: 200,
			check: mailbox(func(t *testing.T, m control.Mailbox) {
				if m.ID != e.info {
					t.Fatalf("mailbox %+v", m)
				}
			}), write: true, otherPath: box(e.otherBox) + "/two-factor/off"},
		{name: "turn off two-factor of a shared mailbox", method: "POST", path: box(e.team) + "/two-factor/off", status: 409},
		{name: "rules", method: "GET", path: box(e.info) + "/rules", status: 200,
			check: rules(func(t *testing.T, r control.MailboxRules) {
				if r.OutOfOffice.Enabled || r.Forwarding.Enabled || r.HandWritten || !r.MayForward {
					t.Fatalf("rules %+v", r)
				}
			}), otherPath: box(e.otherBox) + "/rules"},
		{name: "out of office", method: "PUT", path: box(e.info) + "/out-of-office",
			body:   `{"enabled":true,"subject":"Away","text":"Back soon.","start":"2026-12-01","end":"2026-12-24","zone":"+0100","days":3}`,
			status: 200,
			check: rules(func(t *testing.T, r control.MailboxRules) {
				o := r.OutOfOffice
				if !o.Enabled || o.Start != "2026-12-01" || o.End != "2026-12-24" || o.Subject != "Away" || o.SetBy != "admin" || o.SetAt == nil {
					t.Fatalf("out of office %+v", o)
				}
			}), badBody: `{"enabled":"yes"}`, write: true, otherPath: box(e.otherBox) + "/out-of-office"},
		{name: "out of office with a bad zone", method: "PUT", path: box(e.info) + "/out-of-office", body: `{"enabled":true,"text":"x","zone":"CET","days":1}`, status: 400},
		{name: "forwarding", method: "PUT", path: box(e.info) + "/forwarding", body: `{"enabled":true,"to":"boss@example.org","keep_copy":true}`, status: 200,
			check: rules(func(t *testing.T, r control.MailboxRules) {
				f := r.Forwarding
				if !f.Enabled || f.To != "boss@example.org" || !f.KeepCopy || f.SetBy != "admin" {
					t.Fatalf("forwarding %+v", f)
				}
			}), badBody: `{"enabled":true,"to":5}`, write: true, otherPath: box(e.otherBox) + "/forwarding"},
		{name: "forwarding to itself", method: "PUT", path: box(e.info) + "/forwarding", body: `{"enabled":true,"to":"info@example.com"}`, status: 400},
		{name: "may not forward", method: "PUT", path: box(e.info) + "/may-forward", body: `{"allowed":false}`, status: 204,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				if rec.Body.Len() != 0 {
					t.Fatalf("body %s", rec.Body)
				}
				if r := decode[control.MailboxRules](t, e.as("GET", box(e.info)+"/rules", "")); r.MayForward {
					t.Fatal("may forward not kept")
				}
			}, badBody: `{"allowed":"no"}`, write: true, otherPath: box(e.otherBox) + "/may-forward"},
		{name: "forwarding while it may not", method: "PUT", path: box(e.info) + "/forwarding", body: `{"enabled":true,"to":"boss@example.org"}`, status: 409},
		{name: "MTA-STS", method: "PUT", path: "/api/mail/domains/example.com/mta-sts", body: `{"mode":"testing"}`, status: 200,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				wantKeys(t, rec.Body.Bytes(), mailDomainKeys...)
				if d := decode[control.MailDomain](t, rec); d.MTASTS != "testing" || d.Domain != "example.com" {
					t.Fatalf("domain %s", rec.Body)
				}
			}, badBody: `{"mode":1}`, write: true, otherPath: "/api/mail/domains/example.com/mta-sts"},
		// The server here has only its own certificate.
		{name: "MTA-STS enforced without a trusted certificate", method: "PUT", path: "/api/mail/domains/example.com/mta-sts", body: `{"mode":"enforce"}`, status: 409},
		{name: "MTA-STS with an unknown mode", method: "PUT", path: "/api/mail/domains/example.com/mta-sts", body: `{"mode":"strict"}`, status: 400},
		{name: "MTA-STS of a missing domain", method: "PUT", path: "/api/mail/domains/missing.example/mta-sts", body: `{"mode":"testing"}`, status: 404},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := e.as(c.method, c.path, c.body)
			wantStatus(t, rec, c.status, "")
			if c.check != nil {
				c.check(t, rec)
			}
			if c.badBody != "" {
				wantStatus(t, e.as(c.method, c.path, c.badBody), 400, "JSON")
			}
			if c.status >= 300 {
				return // the refusals below are for requests that work
			}
			// Without credentials, and with a session but without the
			// CSRF header on a change.
			wantStatus(t, e.do(req{method: c.method, path: c.path, body: c.body}), 401, "")
			if c.method != "GET" {
				wantStatus(t, e.do(req{method: c.method, path: c.path, body: c.body, cookie: e.cookie}), 403, CSRFHeader)
			}
			if c.write {
				wantStatus(t, e.bearer(e.reader, c.method, c.path, c.body), 403, "")
			}
			if c.otherPath != "" {
				// The admin of other.example: example.com's mailboxes and
				// the domain itself do not exist for them, even when the
				// body is right.
				wantStatus(t, e.asOther(c.method, c.path, c.body), 404, "")
				if c.write {
					wantStatus(t, e.bearer(e.otherReader, c.method, c.path, c.body), 404, "")
				}
			}
		})
	}

	// What reading needs: the kinds and the rules with a read-only token.
	wantStatus(t, e.bearer(e.reader, "GET", "/api/mail/mailbox-kinds", ""), 200, "")
	wantStatus(t, e.bearer(e.reader, "GET", box(e.info)+"/rules", ""), 200, "")
	wantStatus(t, e.bearer(e.otherReader, "GET", box(e.otherBox)+"/rules", ""), 200, "")
	// A write token may change things; turning off a mailbox's two-factor
	// sign-in needs a password session.
	wantStatus(t, e.bearer(e.writer, "PUT", box(e.room)+"/booking", `{"type":"room"}`), 200, "")
	wantStatus(t, e.bearer(e.writer, "POST", box(e.info)+"/two-factor/off", ""), 403, "")
	// The domain admin manages their own domain's mailboxes the same way.
	wantStatus(t, e.asOther("PUT", box(e.otherBox)+"/may-forward", `{"allowed":true}`), 204, "")
	wantStatus(t, e.asOther("PUT", "/api/mail/domains/other.example/mta-sts", `{"mode":"testing"}`), 200, "")
	// Routes with the wrong method are not there (the API answers 404).
	for _, r := range []struct{ method, path string }{
		{"POST", "/api/mail/mailbox-kinds"},
		{"GET", box(e.room) + "/booking"},
		{"POST", box(e.team) + "/grants"},
		{"GET", box(e.info) + "/two-factor/off"},
		{"POST", box(e.info) + "/rules"},
		{"GET", "/api/mail/domains/example.com/mta-sts"},
	} {
		if rec := e.as(r.method, r.path, "{}"); rec.Code != 404 && rec.Code != 405 {
			t.Fatalf("%s %s: %d", r.method, r.path, rec.Code)
		}
	}
}

// TestNewBackupCodesRoute: new backup codes need the password session and
// a current code; the old codes stop working.
func TestNewBackupCodesRoute(t *testing.T) {
	t.Parallel()
	e := newEnv(t, nil)
	e.setUp()
	const path = "/api/session/two-factor/backup-codes"
	// Before two-factor sign-in is on there is nothing to renew.
	if rec := e.as("POST", path, jsonOf("code", "123456")); rec.Code < 400 || rec.Code >= 500 {
		t.Fatalf("without two-factor: %d %s", rec.Code, rec.Body)
	}
	setup := decode[control.TwoFactorSetup](t, e.as("POST", "/api/session/two-factor/setup", ""))
	rec := e.as("POST", "/api/session/two-factor/enable", jsonOf("code", appCode(t, setup.Secret, time.Now())))
	wantStatus(t, rec, 200, "")
	old := decode[control.BackupCodes](t, rec).Codes

	wantStatus(t, e.as("POST", path, `{"code":5}`), 400, "JSON")
	wantStatus(t, e.as("POST", path, jsonOf("code", "")), 400, "code")
	wantStatus(t, e.as("POST", path, jsonOf("code", "000000")), 401, "wrong")
	wantStatus(t, e.do(req{method: "POST", path: path, body: jsonOf("code", old[0])}), 401, "")
	wantStatus(t, e.do(req{method: "POST", path: path, body: jsonOf("code", old[0]), cookie: e.cookie}), 403, CSRFHeader)
	tok := e.as("POST", "/api/tokens", jsonOf("name", "assistant"))
	var w struct{ Token string }
	json.Unmarshal(tok.Body.Bytes(), &w)
	wantStatus(t, e.do(req{method: "POST", path: path, body: jsonOf("code", old[0]), headers: map[string]string{"Authorization": "Bearer " + w.Token}}), 403, "password")

	rec = e.as("POST", path, jsonOf("code", old[0]))
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "backup_codes")
	codes := decode[control.BackupCodes](t, rec).Codes
	if len(codes) != 10 || slices.Contains(codes, old[1]) {
		t.Fatalf("codes %v", codes)
	}
	// The old codes are gone; a new one works.
	wantStatus(t, e.as("POST", path, jsonOf("code", old[1])), 401, "")
	wantStatus(t, e.as("POST", path, jsonOf("code", codes[0])), 200, "")
}

// TestTestMailRelayRoute: the relay is tested by the mail service with the
// password given; nothing is saved; only an admin of everything with a
// password may.
func TestTestMailRelayRoute(t *testing.T) {
	t.Parallel()
	e := newRoutesEnv(t)
	const path = "/api/settings/relay/test"
	rec := e.as("POST", path, `{"host":"smtp.relay.example","port":587,"username":"me","password":"right"}`)
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "ok")
	if !decode[config.RelayCheck](t, rec).OK {
		t.Fatalf("check %s", rec.Body)
	}
	if n := len(e.mail.relays); n != 1 || e.mail.relays[0] != (config.Relay{Host: "smtp.relay.example", Port: 587, Username: "me", Password: "right"}) {
		t.Fatalf("relays asked about: %+v", e.mail.relays)
	}
	// The relay answers that signing in failed: 200 with the reason.
	rec = e.as("POST", path, `{"host":"smtp.relay.example","port":587,"username":"me","password":"wrong"}`)
	wantStatus(t, rec, 200, "")
	if got := decode[config.RelayCheck](t, rec); got.OK || got.Error == "" || strings.Contains(rec.Body.String(), "wrong") {
		t.Fatalf("check %s", rec.Body)
	}
	if s := decode[control.Settings](t, e.as("GET", "/api/settings", "")); s.MailRelay != nil {
		t.Fatalf("testing saved the relay: %+v", s.MailRelay)
	}

	asked := len(e.mail.relays)
	wantStatus(t, e.as("POST", path, `{"host":5}`), 400, "JSON")
	wantStatus(t, e.as("POST", path, `{"host":"","port":587}`), 400, "")
	wantStatus(t, e.as("POST", path, `{"host":"smtp.relay.example","port":587,"username":"me"}`), 400, "password")
	wantStatus(t, e.do(req{method: "POST", path: path, body: `{"host":"smtp.relay.example"}`}), 401, "")
	wantStatus(t, e.do(req{method: "POST", path: path, body: `{"host":"smtp.relay.example"}`, cookie: e.cookie}), 403, CSRFHeader)
	wantStatus(t, e.bearer(e.writer, "POST", path, `{"host":"smtp.relay.example","password":"right"}`), 403, "")
	wantStatus(t, e.bearer(e.reader, "POST", path, `{"host":"smtp.relay.example","password":"right"}`), 403, "")
	wantStatus(t, e.asOther("POST", path, `{"host":"smtp.relay.example","password":"right"}`), 403, "")
	if len(e.mail.relays) != asked {
		t.Fatalf("refused tests reached the mail service: %+v", e.mail.relays[asked:])
	}
	if rec := e.as("GET", path, ""); rec.Code != 404 && rec.Code != 405 {
		t.Fatalf("GET: %d", rec.Code)
	}

	// The mail service cannot be reached.
	e.mail.mu.Lock()
	e.mail.relayOK = false
	e.mail.mu.Unlock()
	wantStatus(t, e.as("POST", path, `{"host":"smtp.relay.example","username":"me","password":"right"}`), 502, "could not test")

	// Without a mail service that tests relays.
	plain, _ := newMailEnv(t)
	wantStatus(t, plain.as("POST", path, `{"host":"smtp.relay.example","username":"me","password":"right"}`), 502, "not running")
}

// TestMailDomainRelayRoutes (#179): a domain's relay is set by the admins
// of that domain (also one who manages only some domains), its password
// never comes back, it is tested with the saved password for the same
// relay and user, and access tokens may not set or test it.
func TestMailDomainRelayRoutes(t *testing.T) {
	t.Parallel()
	e := newRoutesEnv(t)
	const path = "/api/mail/domains/other.example/relay"
	rec := e.asOther("PUT", path, `{"host":"smtp.provider.example","port":587,"username":"me","password":"right"}`)
	wantStatus(t, rec, 200, "")
	d := decode[control.MailDomain](t, rec)
	if d.Relay == nil || d.Relay.Host != "smtp.provider.example" || !d.Relay.PasswordSet || strings.Contains(rec.Body.String(), "right") {
		t.Fatalf("set: %s", rec.Body)
	}
	wantKeys(t, mustJSON(t, d.Relay), "host", "port", "username", "password_set")
	rec = e.asOther("GET", "/api/mail/domains/other.example", "")
	if strings.Contains(rec.Body.String(), "right") || !strings.Contains(rec.Body.String(), `"password_set":true`) {
		t.Fatalf("read back: %s", rec.Body)
	}

	// Tested with the saved password.
	asked := len(e.mail.relays)
	rec = e.asOther("POST", path+"/test", `{"host":"smtp.provider.example","port":587,"username":"me"}`)
	wantStatus(t, rec, 200, "")
	if !decode[config.RelayCheck](t, rec).OK || len(e.mail.relays) != asked+1 || e.mail.relays[asked].Password != "right" {
		t.Fatalf("test: %s %+v", rec.Body, e.mail.relays)
	}
	wantStatus(t, e.asOther("POST", path+"/test", `{"host":"elsewhere.example","port":587,"username":"me"}`), 400, "password")

	// Not for another domain, not with tokens.
	wantStatus(t, e.asOther("PUT", "/api/mail/domains/example.com/relay", `{"host":"smtp.provider.example","username":"me","password":"right"}`), 404, "")
	wantStatus(t, e.asOther("POST", "/api/mail/domains/example.com/relay/test", `{"host":"smtp.provider.example","username":"me","password":"right"}`), 404, "")
	for _, tok := range []string{e.writer, e.reader} {
		wantStatus(t, e.bearer(tok, "PUT", path, `{"host":"smtp.provider.example","username":"me","password":"right"}`), 403, "")
		wantStatus(t, e.bearer(tok, "POST", path+"/test", `{"host":"smtp.provider.example","username":"me","password":"right"}`), 403, "")
	}
	wantStatus(t, e.do(req{method: "PUT", path: path, body: `{"host":""}`}), 401, "")
	wantStatus(t, e.as("PUT", path, `{"host":"not a host"}`), 400, "")

	// Removed.
	rec = e.asOther("PUT", path, `{"host":""}`)
	wantStatus(t, rec, 200, "")
	if decode[control.MailDomain](t, rec).Relay != nil {
		t.Fatalf("removed: %s", rec.Body)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

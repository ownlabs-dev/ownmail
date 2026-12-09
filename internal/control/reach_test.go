package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ownlabs-dev/ablage/memstore"

	"github.com/ownlabs-dev/ownmail/internal/probe"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

const reachHost = "mail.example.com"

// waitReach waits for the running check to end.
func (s *Service) waitReach() {
	s.reach.mu.Lock()
	done := s.reach.done
	s.reach.mu.Unlock()
	if done != nil {
		<-done
	}
}

func newReachService(t *testing.T, off bool) *Service {
	t.Helper()
	st, err := store.New(memstore.New())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(context.Background(), Config{Store: st, Resolver: noAddrs{}, MailHost: reachHost, ReachCheckOff: off,
		Interfaces: func() ([]netip.Addr, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// tokenStatus asks svc's token handler for path, as the checking service
// would.
func tokenStatus(svc *Service, path string) (int, string) {
	rec := httptest.NewRecorder()
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	svc.ReachTokenHandler(next).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

// fakeProbe is a checking service: it fetches the token from svc, then
// answers with answer (or status and code).
type fakeProbe struct {
	srv    *httptest.Server
	asked  atomic.Int32
	status int
	code   string
	answer func(req probe.Request) probe.Result
	// fetched is what the token handler answered while the check ran.
	fetched, other atomic.Int32
}

func newFakeProbe(t *testing.T, svc *Service) *fakeProbe {
	fp := &fakeProbe{status: http.StatusOK}
	fp.answer = func(req probe.Request) probe.Result {
		return probe.Result{Host: req.Host, Checks: []probe.PortCheck{
			{Port: 25, Family: probe.IPv4, State: probe.Open, Certificate: probe.CertFits},
			{Port: 25, Family: probe.IPv6, State: probe.Filtered},
			{Port: 993, Family: probe.IPv4, State: probe.Mismatch, Problem: probe.ProblemCertificate, Certificate: probe.CertWrong},
		}}
	}
	fp.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fp.asked.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != probe.Path {
			http.NotFound(w, r)
			return
		}
		var req probe.Request
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			t.Errorf("request: %v", err)
		}
		if code, body := tokenStatus(svc, probe.TokenPath+req.Token); code == http.StatusOK && body == req.Token {
			fp.fetched.Add(1)
		}
		if code, _ := tokenStatus(svc, probe.TokenPath+"ffffffffffffffffffffffffffffffff"); code == http.StatusOK {
			fp.other.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		if fp.status != http.StatusOK {
			w.WriteHeader(fp.status)
			json.NewEncoder(w).Encode(probe.ErrorAnswer{Error: fp.code})
			return
		}
		json.NewEncoder(w).Encode(fp.answer(req))
	}))
	t.Cleanup(fp.srv.Close)
	return fp
}

func setReachURL(t *testing.T, svc *Service, v string) {
	t.Helper()
	if _, err := svc.UpdateSettings(context.Background(), admin, SettingsUpdate{ReachCheckURL: &v}); err != nil {
		t.Fatal(err)
	}
}

func TestReachCheck(t *testing.T) {
	ctx := context.Background()
	svc := newReachService(t, false)
	fp := newFakeProbe(t, svc)

	// Not set up: nothing is offered, nothing is sent.
	v, err := svc.ReachCheck(ctx, admin)
	if err != nil || !v.Available || v.Configured || v.Running || v.Result != nil {
		t.Fatalf("before: %+v %v", v, err)
	}
	if _, err := svc.StartReachCheck(ctx, admin); KindOf(err) != Conflict {
		t.Fatalf("without a checking service: %v", err)
	}
	setReachURL(t, svc, fp.srv.URL+"/")
	if s, _ := svc.Settings(ctx, admin); s.ReachCheckURL != fp.srv.URL {
		t.Errorf("stored as %q", s.ReachCheckURL)
	}

	// The token is not served before a check runs.
	if code, _ := tokenStatus(svc, probe.TokenPath+"0123456789abcdef0123456789abcdef"); code != http.StatusNotFound {
		t.Errorf("token path without a check: %d", code)
	}
	// Other paths go on.
	if code, _ := tokenStatus(svc, "/admin/"); code != http.StatusTeapot {
		t.Errorf("other path: %d", code)
	}

	// Only admins signed in with a password run it; access tokens read.
	reader := Actor{UserID: admin.UserID, Name: admin.Name, Admin: true, ReadOnly: true, Via: ViaToken}
	writer := Actor{UserID: admin.UserID, Name: admin.Name, Admin: true, Via: ViaToken}
	program := Actor{UserID: admin.UserID, Name: admin.Name, Admin: true, Via: ViaOAuth}
	domainAdmin := Actor{UserID: "3", Name: "dom@example.org", Via: ViaSession, domains: []string{"example.com"}}
	for name, a := range map[string]Actor{"read-only token": reader, "token": writer, "program": program, "domain admin": domainAdmin, "nobody": nobody} {
		if _, err := svc.StartReachCheck(ctx, a); err == nil {
			t.Errorf("%s may run the check", name)
		}
	}
	if fp.asked.Load() != 0 {
		t.Fatal("the checking service was asked")
	}

	v, err = svc.StartReachCheck(ctx, admin)
	if err != nil || !v.Running || v.Service != "127.0.0.1" {
		t.Fatalf("start: %+v %v", v, err)
	}
	if _, err := svc.StartReachCheck(ctx, admin); KindOf(err) != Conflict {
		t.Errorf("a second check right away: %v", err)
	}
	svc.waitReach()
	if fp.asked.Load() != 1 || fp.fetched.Load() != 1 || fp.other.Load() != 0 {
		t.Errorf("asked %d, token fetched %d, other token served %d", fp.asked.Load(), fp.fetched.Load(), fp.other.Load())
	}

	// Done: the token is gone, the result is kept and readable with a token.
	v, err = svc.ReachCheck(ctx, reader)
	if err != nil || v.Running || v.Result == nil {
		t.Fatalf("after: %+v %v", v, err)
	}
	r := v.Result
	if r.Host != reachHost || r.Error != "" || len(r.Checks) != 3 || r.Checks[2].Certificate != probe.CertWrong || r.Finished.IsZero() {
		t.Errorf("result: %+v", r)
	}
	if _, err := svc.ReachCheck(ctx, domainAdmin); KindOf(err) != Forbidden {
		t.Errorf("domain admin reads: %v", err)
	}

	// Kept across a restart: a new Service on the same store.
	svc2, err := New(ctx, Config{Store: svc.store, Resolver: noAddrs{}, MailHost: reachHost, Interfaces: func() ([]netip.Addr, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := svc2.ReachCheck(ctx, admin); v.Result == nil || len(v.Result.Checks) != 3 || !v.Configured {
		t.Errorf("after a restart: %+v", v)
	}

	// Activity names the check, not the token.
	acts, _ := svc.Activities(ctx, admin, 10)
	found := false
	for _, a := range acts {
		if a.Action == "mail.reach.check" {
			found = true
		}
	}
	if !found {
		t.Error("no activity entry")
	}
}

func TestReachCheckAnswers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		code   string
		answer func(probe.Request) probe.Result
		want   string
	}{
		{name: "token refused", status: http.StatusForbidden, code: probe.ErrToken, want: probe.ErrToken},
		{name: "too many", status: http.StatusTooManyRequests, code: probe.ErrTooMany, want: probe.ErrTooMany},
		{name: "unknown error", status: http.StatusInternalServerError, code: "<script>", want: ReachUnreachable},
		{name: "unknown state", answer: func(r probe.Request) probe.Result {
			return probe.Result{Host: r.Host, Checks: []probe.PortCheck{{Port: 25, Family: probe.IPv4, State: "<b>open</b>"}}}
		}, want: ReachBadAnswer},
		{name: "another port", answer: func(r probe.Request) probe.Result {
			return probe.Result{Host: r.Host, Checks: []probe.PortCheck{{Port: 22, Family: probe.IPv4, State: probe.Open}}}
		}, want: ReachBadAnswer},
		{name: "twice", answer: func(r probe.Request) probe.Result {
			c := probe.PortCheck{Port: 25, Family: probe.IPv4, State: probe.Open}
			return probe.Result{Host: r.Host, Checks: []probe.PortCheck{c, c}}
		}, want: ReachBadAnswer},
		{name: "another host", answer: func(probe.Request) probe.Result {
			return probe.Result{Host: "other.example.com", Checks: []probe.PortCheck{{Port: 25, Family: probe.IPv4, State: probe.Open}}}
		}, want: ReachBadAnswer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newReachService(t, false)
			fp := newFakeProbe(t, svc)
			if tc.status != 0 {
				fp.status, fp.code = tc.status, tc.code
			}
			if tc.answer != nil {
				fp.answer = tc.answer
			}
			setReachURL(t, svc, fp.srv.URL)
			if _, err := svc.StartReachCheck(context.Background(), admin); err != nil {
				t.Fatal(err)
			}
			svc.waitReach()
			v, _ := svc.ReachCheck(context.Background(), admin)
			if v.Result == nil || v.Result.Error != tc.want || len(v.Result.Checks) != 0 {
				t.Errorf("result %+v, want error %q", v.Result, tc.want)
			}
		})
	}
	t.Run("not reachable", func(t *testing.T) {
		svc := newReachService(t, false)
		setReachURL(t, svc, "http://127.0.0.1:1")
		if _, err := svc.StartReachCheck(context.Background(), admin); err != nil {
			t.Fatal(err)
		}
		svc.waitReach()
		if v, _ := svc.ReachCheck(context.Background(), admin); v.Result == nil || v.Result.Error != ReachUnreachable {
			t.Errorf("result %+v", v.Result)
		}
	})
}

func TestReachCheckOff(t *testing.T) {
	ctx := context.Background()
	svc := newReachService(t, true)
	fp := newFakeProbe(t, svc)
	v := fp.srv.URL
	if _, err := svc.UpdateSettings(ctx, admin, SettingsUpdate{ReachCheckURL: &v}); KindOf(err) != Conflict {
		t.Errorf("setting a checking service while off: %v", err)
	}
	// Even with one stored from before.
	if err := svc.store.PutSettings(ctx, map[string]string{keyReachURL: fp.srv.URL}); err != nil {
		t.Fatal(err)
	}
	if err := svc.loadSettings(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := svc.ReachCheck(ctx, admin)
	if err != nil || got.Available || got.Configured {
		t.Errorf("view: %+v %v", got, err)
	}
	if s, _ := svc.Settings(ctx, admin); !s.ReachCheckOff {
		t.Error("settings do not say it is off")
	}
	if _, err := svc.StartReachCheck(ctx, admin); KindOf(err) != Conflict {
		t.Errorf("start while off: %v", err)
	}
	time.Sleep(10 * time.Millisecond)
	if fp.asked.Load() != 0 {
		t.Error("something was sent while the check is off")
	}
}

func TestReachURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://probe.example.org":         "https://probe.example.org",
		"https://probe.example.org/":        "https://probe.example.org",
		"https://probe.example.org/x/":      "https://probe.example.org/x",
		" https://probe.example.org:8443":   "https://probe.example.org:8443",
		"http://127.0.0.1:8081":             "http://127.0.0.1:8081",
		"http://localhost:8081":             "http://localhost:8081",
		"http://[::1]:8081":                 "http://[::1]:8081",
		"http://probe.example.org":          "",
		"ftp://probe.example.org":           "",
		"https://user:pw@probe.example.org": "",
		"https://probe.example.org/?a=1":    "",
		"https://probe.example.org/#x":      "",
		"probe.example.org":                 "",
		"https://":                          "",
		"javascript:alert(1)":               "",
	} {
		got, ok := reachURL(in)
		if got != want || ok != (want != "") {
			t.Errorf("reachURL(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	svc := newReachService(t, false)
	bad := "http://probe.example.org"
	if _, err := svc.UpdateSettings(context.Background(), admin, SettingsUpdate{ReachCheckURL: &bad}); KindOf(err) != Invalid {
		t.Errorf("plain HTTP elsewhere: %v", err)
	}
	none := ""
	setReachURL(t, svc, "https://probe.example.org")
	if _, err := svc.UpdateSettings(context.Background(), admin, SettingsUpdate{ReachCheckURL: &none}); err != nil {
		t.Fatal(err)
	}
	if v, _ := svc.ReachCheck(context.Background(), admin); v.Configured {
		t.Error("still set up after clearing")
	}
}

// TestReachRelay: with an incoming relay that is the MX, a closed or
// filtered port 25 is not needed; with only backup MX relays or none, the
// result is as before. A kept result follows the current setting.
func TestReachRelay(t *testing.T) {
	ctx := context.Background()
	svc := newReachService(t, false)
	fp := newFakeProbe(t, svc)
	fp.answer = func(req probe.Request) probe.Result {
		return probe.Result{Host: req.Host, Checks: []probe.PortCheck{
			{Port: 25, Family: probe.IPv4, State: probe.Closed},
			{Port: 25, Family: probe.IPv6, State: probe.Filtered},
			{Port: 993, Family: probe.IPv4, State: probe.Closed},
			{Port: 993, Family: probe.IPv6, State: probe.Filtered},
		}}
	}
	setReachURL(t, svc, fp.srv.URL)
	// Checked before any relay is set.
	if _, err := svc.StartReachCheck(ctx, admin); err != nil {
		t.Fatal(err)
	}
	svc.waitReach()
	if raw, _ := svc.store.Settings(ctx); strings.Contains(raw[keyReachLast], "not_needed") {
		t.Errorf("stored with the relay state: %s", raw[keyReachLast])
	}

	setRelays := func(list []IncomingRelay) {
		t.Helper()
		if _, err := svc.UpdateSettings(ctx, admin, SettingsUpdate{MailIncomingRelays: &list}); err != nil {
			t.Fatal(err)
		}
	}
	notNeeded := func() []bool {
		t.Helper()
		v, err := svc.ReachCheck(ctx, admin)
		if err != nil || v.Result == nil || len(v.Result.Checks) != 4 {
			t.Fatalf("view %+v %v", v, err)
		}
		var out []bool
		for _, c := range v.Result.Checks {
			out = append(out, c.NotNeeded)
		}
		return out
	}
	view := func() ReachCheck {
		v, _ := svc.ReachCheck(ctx, admin)
		return v
	}

	// No relay: as before.
	if got := notNeeded(); slices.Contains(got, true) || view().IncomingRelay != nil {
		t.Errorf("without a relay: %v %+v", got, view().IncomingRelay)
	}

	// Relay only: port 25 is not needed, other ports still count.
	setRelays([]IncomingRelay{
		{Name: "Inbound", Networks: []string{"192.0.2.0/24"}, MXHosts: []string{"mx.relay.example"}},
		{Name: "Forwarder", Networks: []string{"198.51.100.7"}},
	})
	if got := notNeeded(); !slices.Equal(got, []bool{true, true, false, false}) {
		t.Errorf("relay only: %v", got)
	}
	if r := view().IncomingRelay; r == nil || r.Backup || !slices.Equal(r.Names, []string{"Inbound"}) {
		t.Errorf("relay only: %+v", r)
	}
	// Open or mismatched port 25 is never marked.
	if !reachPort25Open(svc) {
		t.Error("an open port 25 is marked as not needed")
	}

	// Only backup MX: port 25 is still needed.
	setRelays([]IncomingRelay{{Name: "Backup", Networks: []string{"192.0.2.0/24"}, MXHosts: []string{"mx2.relay.example"}, Backup: true}})
	if got := notNeeded(); slices.Contains(got, true) {
		t.Errorf("backup MX: %v", got)
	}
	if r := view().IncomingRelay; r == nil || !r.Backup || !slices.Equal(r.Names, []string{"Backup"}) {
		t.Errorf("backup MX: %+v", r)
	}

	// A relay that is no MX: mail still comes to port 25 here.
	setRelays([]IncomingRelay{{Name: "Forwarder", Networks: []string{"198.51.100.7"}}})
	if got := notNeeded(); slices.Contains(got, true) || view().IncomingRelay != nil {
		t.Errorf("forwarder only: %v %+v", got, view().IncomingRelay)
	}

	// Relays removed again: as before.
	setRelays([]IncomingRelay{})
	if got := notNeeded(); slices.Contains(got, true) || view().IncomingRelay != nil {
		t.Errorf("after removing: %v", got)
	}
}

// reachPort25Open stores a result with port 25 open and mismatched and
// tells whether neither is marked as not needed.
func reachPort25Open(svc *Service) bool {
	ctx := context.Background()
	r := ReachResult{Host: reachHost, Finished: time.Now(), Checks: []ReachPort{
		{PortCheck: probe.PortCheck{Port: 25, Family: probe.IPv4, State: probe.Open}},
		{PortCheck: probe.PortCheck{Port: 25, Family: probe.IPv6, State: probe.Mismatch, Problem: probe.ProblemOther}},
	}}
	old, _ := svc.store.Settings(ctx)
	raw, _ := json.Marshal(r)
	svc.store.PutSettings(ctx, map[string]string{keyReachLast: string(raw)})
	defer svc.store.PutSettings(ctx, map[string]string{keyReachLast: old[keyReachLast]})
	v, _ := svc.ReachCheck(ctx, admin)
	return v.Result != nil && !v.Result.Checks[0].NotNeeded && !v.Result.Checks[1].NotNeeded
}

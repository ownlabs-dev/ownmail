package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/control"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

type fakeMailService struct {
	mu        sync.Mutex
	hash      string
	loads     int
	unblocked []string
	sent      []config.OutgoingMail
}

func (f *fakeMailService) Load(_ context.Context, cfg *config.Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads++
	f.hash = cfg.Hash()
	return nil
}

func (f *fakeMailService) Status(context.Context) (config.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return config.Status{ConfigHash: f.hash}, nil
}

func (f *fakeMailService) Events(context.Context, int64) ([]config.Event, error) { return nil, nil }

func (f *fakeMailService) Unblock(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unblocked = append(f.unblocked, id)
	return nil
}

func (f *fakeMailService) DeleteMailbox(context.Context, string) error { return nil }

func (f *fakeMailService) Traffic(context.Context) ([]config.TrafficHour, error) {
	now := time.Now().UTC().Truncate(time.Hour)
	return []config.TrafficHour{
		{At: now.Add(-48 * time.Hour), Received: 100, Sent: 100},
		{At: now.Add(-2 * time.Hour), Received: 3, Junk: 1, Rejected: 2, Greylisted: 4},
		{At: now, Received: 1, Sent: 2, Bounced: 1, Submitted: 2},
	}, nil
}

func (f *fakeMailService) TLSReports(_ context.Context, since time.Time) ([]config.TLSReport, error) {
	return []config.TLSReport{{ID: "1", Received: time.Now(), Org: "Google", ReportID: "r", Domain: "example.com", PolicyType: "sts",
		Success: 9, Failure: 1, Failures: []config.TLSReportFailure{{Result: "certificate-expired", MX: "mail.example.net", Count: 1}}}}, nil
}

func (f *fakeMailService) Send(_ context.Context, m config.OutgoingMail) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	return nil
}

// CheckReplies answers every test message sent.
func (f *fakeMailService) CheckReplies(_ context.Context, domain string) ([]config.CheckReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []config.CheckReply
	for _, m := range f.sent {
		local, d, _ := config.SplitAddress(m.From)
		if tok := config.CheckToken(local); tok != "" && d == domain {
			out = append(out, config.CheckReply{Token: tok, Domain: d, Received: time.Now(), From: m.To,
				Checks: []config.CheckResult{{Name: "spf", Result: "pass"}, {Name: "dkim", Result: "fail"}}, Text: "SPF check: pass"})
		}
	}
	return out, nil
}

func (f *fakeMailService) CheckListed(_ context.Context, addrs []string) ([]config.ListedResult, error) {
	return []config.ListedResult{{Address: addrs[0], Zone: "zen.spamhaus.org", State: config.ListedNo}}, nil
}

func (f *fakeMailService) CheckOutbound(context.Context) (config.OutboundCheck, error) {
	return config.OutboundCheck{OK: true}, nil
}

// mxHere: every domain's MX points to mail.example.net.
type mxHere struct{}

func (mxHere) LookupMX(context.Context, string) ([]*net.MX, error) {
	return []*net.MX{{Host: "mail.example.net.", Pref: 10}}, nil
}

// noRecords answers every address, TXT, SRV and reverse lookup with "no
// such record", so nothing goes to the network.
type noRecords struct{}

func notFound(name string) error {
	return &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (noRecords) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	return nil, notFound(host)
}
func (noRecords) LookupTXT(_ context.Context, name string) ([]string, error) {
	return nil, notFound(name)
}
func (noRecords) LookupSRV(_ context.Context, _, _, name string) (string, []*net.SRV, error) {
	return "", nil, notFound(name)
}
func (noRecords) LookupAddr(_ context.Context, addr string) ([]string, error) {
	return nil, notFound(addr)
}

func newMailEnv(t *testing.T) (*env, *fakeMailService) {
	t.Helper()
	mail := &fakeMailService{}
	return newMailEnvWith(t, mail), mail
}

// newMailEnvWith: OwnMail with the mail service mail, set up.
func newMailEnvWith(t *testing.T, mail control.MailService) *env {
	t.Helper()
	e := newEnv(t, mail)
	e.setUp()
	return e
}

var (
	mailDomainKeys = []string{"domain", "active", "activated_at", "checked_at", "problem", "mailboxes", "aliases", "dkim_selector", "dkim_record", "mta_sts", "dkim_change", "created_at", "organisation", "may_use_ai", "client_host", "archive", "add_signature", "plus_addressing", "relay"}
	mailboxKeys    = []string{"id", "address", "domain", "local_part", "quota_bytes", "send_per_hour", "send_per_day", "created_at", "usage", "display_name", "app_passwords_only", "kind", "keep_sent_copy", "booking", "shared_with", "access_to", "shared_with_groups", "backup_excluded", "backup_exclusion_offered", "may_use_ai"}
	aliasKeys      = []string{"id", "address", "domain", "local_part", "catch_all", "targets", "created_at", "sender_policy", "senders", "hide_from_directory", "moderators"}
)

func TestMailRoutes(t *testing.T) {
	t.Parallel()
	e, mail := newMailEnv(t)

	// Status before the mail host is set.
	rec := e.as("GET", "/api/mail/status", "")
	wantStatus(t, rec, 200, "")
	if st := decode[control.MailStatus](t, rec); !st.ServiceSetUp || st.MailHost != "" || !strings.Contains(st.Problem, "not set yet") {
		t.Fatalf("status %s", rec.Body)
	}
	rec = e.as("PUT", "/api/settings", `{"mail_host":"Mail.Example.net","postmaster_address":"admin@example.org"}`)
	wantStatus(t, rec, 200, "")
	if s := decode[control.Settings](t, rec); s.MailHost != "mail.example.net" || s.MailHostLocked || s.PostmasterAddress != "admin@example.org" {
		t.Fatalf("settings %s", rec.Body)
	}

	rec = e.as("POST", "/api/mail/domains", `{"domain":"Example.com"}`)
	wantStatus(t, rec, 201, "")
	wantKeys(t, rec.Body.Bytes(), mailDomainKeys...)
	if d := decode[control.MailDomain](t, rec); d.Domain != "example.com" || !d.Active {
		t.Fatalf("enabled %s", rec.Body)
	}
	wantStatus(t, e.as("POST", "/api/mail/domains", `{"domain":"example.com"}`), 409, "already enabled")
	// Changing the DKIM key: a new key waits; once; it can be dropped once.
	rec = e.as("POST", "/api/mail/domains/example.com/dkim-change", "")
	wantStatus(t, rec, 200, "")
	if d := decode[control.MailDomain](t, rec); d.DKIMChange == nil || d.DKIMChange.Selector == d.DKIMSelector {
		t.Fatalf("change %s", rec.Body)
	}
	wantStatus(t, e.as("POST", "/api/mail/domains/example.com/dkim-change", ""), 409, "waits")
	rec = e.as("DELETE", "/api/mail/domains/example.com/dkim-change", "")
	wantStatus(t, rec, 200, "")
	if d := decode[control.MailDomain](t, rec); d.DKIMChange != nil {
		t.Fatalf("cancel %s", rec.Body)
	}
	wantStatus(t, e.as("DELETE", "/api/mail/domains/example.com/dkim-change", ""), 404, "")
	wantStatus(t, e.as("POST", "/api/mail/domains", `{"domain":5}`), 400, "JSON")
	rec = e.as("GET", "/api/mail/domains", "")
	if list := decode[[]json.RawMessage](t, rec); rec.Code != 200 || len(list) != 1 {
		t.Fatalf("list %s", rec.Body)
	}
	wantStatus(t, e.as("GET", "/api/mail/domains/example.com", ""), 200, "")
	wantStatus(t, e.as("POST", "/api/mail/domains/example.com/check", ""), 200, "")
	wantStatus(t, e.as("GET", "/api/mail/domains/nope.example", ""), 404, "")

	// Mailboxes.
	mpw := newPassword()
	rec = e.as("POST", "/api/mail/domains/example.com/mailboxes", jsonOf("local_part", "Info", "password", mpw, "send_per_day", 300))
	wantStatus(t, rec, 201, "")
	wantKeys(t, rec.Body.Bytes(), mailboxKeys...)
	box := decode[control.Mailbox](t, rec)
	if box.Address != "info@example.com" || box.SendPerDay != 300 || box.QuotaBytes != control.DefaultQuotaBytes {
		t.Fatalf("mailbox %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "argon2") || strings.Contains(rec.Body.String(), mpw) || strings.Contains(rec.Body.String(), "\"password\"") {
		t.Fatalf("mailbox answer contains a secret: %s", rec.Body)
	}
	wantStatus(t, e.as("POST", "/api/mail/domains/example.com/mailboxes", `{"local_part":"x","password":"short"}`), 400, "password")
	for _, path := range []string{"/api/mail/mailboxes", "/api/mail/domains/example.com/mailboxes"} {
		rec = e.as("GET", path, "")
		list := decode[[]json.RawMessage](t, rec)
		if rec.Code != 200 || len(list) != 1 {
			t.Fatalf("%s: %s", path, rec.Body)
		}
		wantKeys(t, list[0], mailboxKeys...)
	}
	id := fmt.Sprint(box.ID)
	wantStatus(t, e.as("GET", "/api/mail/mailboxes/"+id, ""), 200, "")
	rec = e.as("PATCH", "/api/mail/mailboxes/"+id, `{"send_per_hour":20}`)
	wantStatus(t, rec, 200, "")
	if m := decode[control.Mailbox](t, rec); m.SendPerHour != 20 || m.SendPerDay != 300 {
		t.Fatalf("limits %s", rec.Body)
	}
	wantStatus(t, e.as("POST", "/api/mail/mailboxes/"+id+"/password", jsonOf("password", newPassword())), 204, "")
	wantStatus(t, e.as("POST", "/api/mail/mailboxes/"+id+"/unblock", ""), 204, "")
	if len(mail.unblocked) != 1 {
		t.Fatal("unblock not sent to the mail service")
	}
	wantStatus(t, e.as("GET", "/api/mail/mailboxes/x", ""), 404, "")
	// May be used from AI programs: per mailbox and per domain.
	rec = e.as("PUT", "/api/mail/mailboxes/"+id+"/may-use-ai", `{"allowed":false}`)
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), mailboxKeys...)
	if m := decode[control.Mailbox](t, rec); m.MayUseAI || m.ID != box.ID {
		t.Fatalf("may use AI %s", rec.Body)
	}
	wantStatus(t, e.as("PUT", "/api/mail/mailboxes/"+id+"/may-use-ai", `{}`), 400, "allowed")
	wantStatus(t, e.as("PUT", "/api/mail/mailboxes/x/may-use-ai", `{"allowed":true}`), 404, "")
	rec = e.as("PUT", "/api/mail/domains/example.com/may-use-ai", `{"allowed":false}`)
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), mailDomainKeys...)
	if d := decode[control.MailDomain](t, rec); d.MayUseAI || d.Domain != "example.com" {
		t.Fatalf("domain may use AI %s", rec.Body)
	}
	if d := decode[control.MailDomain](t, e.as("GET", "/api/mail/domains/example.com", "")); d.MayUseAI {
		t.Fatal("domain switch not kept")
	}
	wantStatus(t, e.as("PUT", "/api/mail/domains/example.com/may-use-ai", `{"allowed":true}`), 200, "")
	wantStatus(t, e.as("PUT", "/api/mail/domains/example.com/may-use-ai", `{}`), 400, "allowed")
	wantStatus(t, e.as("PUT", "/api/mail/domains/missing.example/may-use-ai", `{"allowed":true}`), 404, "")
	// Tagged addresses (#178): on by default, turned off and on again.
	rec = e.as("PUT", "/api/mail/domains/example.com/plus-addressing", `{"on":false}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"plus_addressing":false`) {
		t.Fatalf("plus addressing off: %d %s", rec.Code, rec.Body)
	}
	rec = e.as("PUT", "/api/mail/domains/example.com/plus-addressing", `{"on":true}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"plus_addressing":true`) {
		t.Fatalf("plus addressing on: %d %s", rec.Code, rec.Body)
	}
	wantStatus(t, e.as("PUT", "/api/mail/domains/example.com/plus-addressing", `{}`), 400, "tagged")
	wantStatus(t, e.as("PUT", "/api/mail/domains/missing.example/plus-addressing", `{"on":true}`), 404, "")

	// Aliases.
	rec = e.as("POST", "/api/mail/domains/example.com/aliases", `{"local_part":"sales","targets":["info@example.com"]}`)
	wantStatus(t, rec, 201, "")
	wantKeys(t, rec.Body.Bytes(), aliasKeys...)
	al := decode[control.MailAlias](t, rec)
	wantStatus(t, e.as("POST", "/api/mail/domains/example.com/aliases", `{"local_part":"info","targets":["a@example.org"]}`), 409, "mailbox")
	rec = e.as("PUT", fmt.Sprintf("/api/mail/aliases/%s", al.ID), `{"local_part":"*","targets":["info@example.com","boss@example.org"]}`)
	wantStatus(t, rec, 200, "")
	if a := decode[control.MailAlias](t, rec); !a.CatchAll || len(a.Targets) != 2 {
		t.Fatalf("alias %s", rec.Body)
	}
	for _, path := range []string{"/api/mail/aliases", "/api/mail/domains/example.com/aliases", fmt.Sprintf("/api/mail/aliases/%s", al.ID)} {
		wantStatus(t, e.as("GET", path, ""), 200, "")
	}
	wantStatus(t, e.as("DELETE", fmt.Sprintf("/api/mail/aliases/%s", al.ID), ""), 204, "")

	// Deleting.
	wantStatus(t, e.as("DELETE", "/api/mail/mailboxes/"+id, ""), 204, "")
	wantStatus(t, e.as("DELETE", "/api/mail/domains/example.com", `{"confirm":"wrong"}`), 400, "repeat the domain")
	wantStatus(t, e.as("DELETE", "/api/mail/domains/example.com", `{"confirm":"example.com"}`), 204, "")
	wantStatus(t, e.as("GET", "/api/mail/domains/example.com", ""), 404, "")
	if mail.loads == 0 {
		t.Fatal("nothing pushed")
	}
	rec = e.as("POST", "/api/mail/checks/outbound", "")
	wantStatus(t, rec, 200, "")
}

func TestMailRecordsAndHealthRoutes(t *testing.T) {
	t.Parallel()
	e, _ := newMailEnv(t)
	wantStatus(t, e.as("GET", "/api/mail/domains/example.com/records", ""), 404, "")
	wantStatus(t, e.as("PUT", "/api/settings", `{"mail_host":"mail.example.net"}`), 200, "")
	wantStatus(t, e.as("POST", "/api/mail/domains", `{"domain":"example.com"}`), 201, "")

	rec := e.as("GET", "/api/mail/domains/example.com/records", "")
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "domain", "mail_host", "records", "ptr", "can_apply", "apply_note", "zone_file", "agent_instructions")
	r := decode[control.MailRecords](t, rec)
	if r.Domain != "example.com" || r.MailHost != "mail.example.net" || r.CanApply || r.ApplyNote == "" {
		t.Fatalf("records %s", rec.Body)
	}
	var raw struct {
		Records []json.RawMessage `json:"records"`
		PTR     json.RawMessage   `json:"ptr"`
	}
	json.Unmarshal(rec.Body.Bytes(), &raw)
	wantKeys(t, raw.Records[0], "kind", "type", "name", "fqdn", "want", "ttl", "found", "status", "note", "optional")
	wantKeys(t, raw.PTR, "id", "state", "found", "expected", "detail", "detail_words", "can_apply")
	if r.Records[0].Kind != "mx" || r.Records[0].Status != "ok" || r.Records[0].TTL != 3600 || r.Records[1].Kind != "spf" || r.Records[1].Status != "missing" {
		t.Fatalf("records %s", rec.Body)
	}
	// A note comes with its code too, for the web to word it in the person's language.
	if w := r.Records[1].NoteWords; len(w) != 1 || w[0].Code != "spf_missing" || r.Records[1].Note == "" {
		t.Fatalf("note words %+v", r.Records[1])
	}
	kinds := map[string]bool{}
	for _, x := range r.Records {
		kinds[x.Kind] = true
		if x.Status != "ok" && x.Status != "missing" && x.Status != "different" && x.Status != "unknown" {
			t.Fatalf("status %q in %s", x.Status, rec.Body)
		}
	}
	for _, k := range []string{"mx", "spf", "dkim", "dmarc", "srv-submissions", "srv-imaps", "autoconfig", "autodiscover", "mail-host-a", "mail-host-spf"} {
		if !kinds[k] {
			t.Fatalf("no %s record in %s", k, rec.Body)
		}
	}
	// Nothing is ever written: the route to apply records does not exist.
	wantStatus(t, e.as("POST", "/api/mail/domains/example.com/records", `{"confirm":true}`), 404, "")
	wantStatus(t, e.as("GET", "/api/mail/domains/nope.example/records", ""), 404, "")
	wantStatus(t, e.do(req{method: "GET", path: "/api/mail/domains/example.com/records"}), 401, "")

	rec = e.as("GET", "/api/mail/health", "")
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "mail_host", "checks")
	h := decode[control.MailHealth](t, rec)
	if len(h.Checks) != 11 || h.Checks[0].ID != "service" || h.Checks[0].State != "warning" && h.Checks[0].State != "ok" {
		t.Fatalf("health %s", rec.Body)
	}
	var rawH struct {
		Checks []json.RawMessage `json:"checks"`
	}
	json.Unmarshal(rec.Body.Bytes(), &rawH)
	wantKeys(t, rawH.Checks[0], "id", "state", "found", "expected", "detail", "detail_words", "can_apply")

	// The checks for a name that isn't saved yet, as the first-run setup shows them.
	rec = e.as("GET", "/api/mail/readiness?host=mail.other.example", "")
	wantStatus(t, rec, 200, "")
	ready := decode[control.MailHealth](t, rec)
	if ready.MailHost != "mail.other.example" || len(ready.Checks) != 2 || ready.Checks[0].ID != "ptr" || ready.Checks[1].ID != "outbound_port" {
		t.Fatalf("readiness %s", rec.Body)
	}
	wantStatus(t, e.as("GET", "/api/mail/readiness?host=203.0.113.5", ""), 400, "not an IP address")
	wantStatus(t, e.do(req{method: "GET", path: "/api/mail/readiness"}), 401, "")
}

func TestMailTLSReports(t *testing.T) {
	t.Parallel()
	e, _ := newMailEnv(t)
	wantStatus(t, e.as("POST", "/api/mail/domains", `{"domain":"example.com"}`), 201, "")
	rec := e.as("GET", "/api/mail/domains/example.com/tls-reports", "")
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "days", "reports", "orgs", "success", "failure", "failures", "last")
	got := decode[control.MailTLSReports](t, rec)
	if got.Reports != 1 || got.Failure != 1 || len(got.Failures) != 1 || got.Failures[0].Result != "certificate-expired" {
		t.Fatalf("reports %s", rec.Body)
	}
	wantStatus(t, e.as("GET", "/api/mail/domains/unknown.example/tls-reports", ""), 404, "")
	wantStatus(t, e.do(req{method: "GET", path: "/api/mail/domains/example.com/tls-reports"}), 401, "")
}

func TestMailDeliverability(t *testing.T) {
	t.Parallel()
	e, mail := newMailEnv(t)
	wantStatus(t, e.as("POST", "/api/mail/domains", `{"domain":"example.com"}`), 201, "")
	wantStatus(t, e.as("POST", "/api/mail/domains/example.com/deliverability", ""), 409, "activate it first")
	wantStatus(t, e.as("POST", "/api/mail/domains/example.com/activate", ""), 200, "")
	rec := e.as("GET", "/api/mail/domains/example.com/deliverability", "")
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "domain", "service", "state", "results")
	rec = e.as("POST", "/api/mail/domains/example.com/deliverability", "")
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "domain", "service", "state", "sender", "sent_to", "started", "answered", "results", "text")
	got := decode[control.MailDeliverability](t, rec)
	if got.State != control.CheckAnswered || len(got.Results) != 2 || got.Results[1].State != control.HealthError || len(mail.sent) != 1 {
		t.Fatalf("check %s", rec.Body)
	}
	wantStatus(t, e.as("POST", "/api/mail/domains/example.com/deliverability", ""), 409, "a moment ago")
	wantStatus(t, e.as("GET", "/api/mail/domains/unknown.example/deliverability", ""), 404, "")
	wantStatus(t, e.do(req{method: "POST", path: "/api/mail/domains/example.com/deliverability"}), 401, "")
	rec = e.as("PUT", "/api/settings", `{"mail_check_service":"check@verifier.example"}`)
	wantStatus(t, rec, 200, "")
	if s := decode[control.Settings](t, rec); s.MailCheckService != "check@verifier.example" || s.MailCheckServiceDefault {
		t.Fatalf("settings %s", rec.Body)
	}
}

func TestMailTraffic(t *testing.T) {
	t.Parallel()
	e, _ := newMailEnv(t)
	rec := e.as("GET", "/api/mail/traffic", "")
	wantStatus(t, rec, 200, "")
	wantKeys(t, rec.Body.Bytes(), "range", "step", "totals", "series")
	tr := decode[control.MailTraffic](t, rec)
	if tr.Range != "24h" || tr.Step != "1h" || len(tr.Series) != 24 {
		t.Fatalf("24h: %s", rec.Body)
	}
	want := control.MailTrafficCounts{Received: 4, Sent: 2, Rejected: 2, Junk: 1, Bounced: 1, Greylisted: 4, Submitted: 2}
	if tr.Totals != want || tr.Series[23].Received != 1 || tr.Series[21].Rejected != 2 {
		t.Fatalf("24h totals: %s", rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"series":[{"at":`) || !strings.Contains(rec.Body.String(), `"received":`) {
		t.Fatalf("points are flat objects: %s", rec.Body)
	}
	rec = e.as("GET", "/api/mail/traffic?range=7d", "")
	tr = decode[control.MailTraffic](t, rec)
	if rec.Code != 200 || len(tr.Series) != 168 || tr.Totals.Received != 104 {
		t.Fatalf("7d: %s", rec.Body)
	}
	wantStatus(t, e.as("GET", "/api/mail/traffic?range=1y", ""), 400, "24h or 7d")
	wantStatus(t, e.do(req{method: "GET", path: "/api/mail/traffic"}), 401, "")

	// Readable with an access token with access "read".
	ctx := context.Background()
	admin, err := e.svc.SessionActor(ctx, e.cookie)
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.svc.CreateToken(ctx, admin, "reader", "read", 0)
	if err != nil {
		t.Fatal(err)
	}
	rec = e.do(req{method: "GET", path: "/api/mail/traffic?range=7d", headers: map[string]string{"Authorization": "Bearer " + r.Secret}})
	wantStatus(t, rec, 200, "")

	// The counts are the whole server's: an admin of some domains, and
	// their tokens, may not read them.
	wantStatus(t, e.as("POST", "/api/mail/domains", `{"domain":"example.com"}`), 201, "")
	pw := newPassword()
	wantStatus(t, e.as("POST", "/api/admins", jsonOf("email", "dom@example.org", "password", pw, "domains", []string{"example.com"})), 201, "")
	rec = e.do(req{method: "POST", path: "/api/session", body: jsonOf("email", "dom@example.org", "password", pw), csrf: true})
	wantStatus(t, rec, 200, "")
	dom := sessionCookie(t, rec)
	wantStatus(t, e.do(req{method: "GET", path: "/api/mail/traffic", cookie: dom, csrf: true}), 403, "whole server")
	domActor, err := e.svc.SessionActor(ctx, dom)
	if err != nil {
		t.Fatal(err)
	}
	dr, err := e.svc.CreateToken(ctx, domActor, "reader", "read", 0)
	if err != nil {
		t.Fatal(err)
	}
	rec = e.do(req{method: "GET", path: "/api/mail/traffic", headers: map[string]string{"Authorization": "Bearer " + dr.Secret}})
	wantStatus(t, rec, 403, "whole server")
}

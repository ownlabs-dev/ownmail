package control

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
	"github.com/ownlabs-dev/panzerschrank"
)

func init() {
	// One DKIM key for every test: making RSA keys is slow.
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	newRSAKey = func() (*rsa.PrivateKey, error) { return k, nil }
}

// testHash is a real argon2id hash, made once (the configuration is
// validated, which checks the hash's form).
var testHash = sync.OnceValue(func() string {
	h, err := hashPassword("mailbox-password-1")
	if err != nil {
		panic(err)
	}
	return h
})

// fakeMail is the mail service's admin socket.
type fakeMail struct {
	mu        sync.Mutex
	hash      string
	loads     []*config.Config
	statusErr error
	loadErr   error
	deleteErr error
	deleted   []string
	unblocked []string
	events    []config.Event
	usage     []config.MailboxStatus
	web       *config.Listener
	sent      []config.OutgoingMail
	sendErr   error
	kinds     []string
	// relayChecks are the relays CheckRelay was asked about (relay_test.go).
	relayChecks []config.Relay
	// certExpires and diskFree are reported by Status.
	certExpires time.Time
	diskFree    *int64
	// rulesByID is the mail service's state of filters, per storage id.
	rulesByID map[string]*config.MailRules
	// tlsReports are the TLS reports received.
	tlsReports []config.TLSReport
	// queue is what waits to be sent; retries and removes what was asked
	// for (mailqueue_test.go).
	queue     []config.QueuedMessage
	queueBusy bool
	retries   []config.QueueRetry
	removes   []config.QueueRemove
	// outbound and outboundErr answer CheckOutbound (nil: port 25 works).
	outbound    *config.OutboundCheck
	outboundErr error
	// relayErr fails CheckRelay as if the mail service could not be asked.
	relayErr error
	// listeners, queueLength and queueOldest are reported by Status
	// (listeners nil: smtp listens on :25).
	listeners   []config.Listener
	queueLength int
	queueOldest time.Time
}

func (f *fakeMail) TLSReports(_ context.Context, since time.Time) ([]config.TLSReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	var out []config.TLSReport
	for _, r := range f.tlsReports {
		if !r.Received.Before(since) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeMail) Send(_ context.Context, m config.OutgoingMail) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sendErr != nil {
		return f.sendErr
	}
	f.sent = append(f.sent, m)
	return nil
}

func (f *fakeMail) Load(_ context.Context, cfg *config.Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loadErr != nil {
		return f.loadErr
	}
	if err := cfg.Validate(); err != nil {
		return &config.Error{Status: 400, Msg: err.Error()}
	}
	f.loads = append(f.loads, cfg)
	f.hash = cfg.Hash()
	return nil
}

func (f *fakeMail) Status(context.Context) (config.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusErr != nil {
		return config.Status{}, f.statusErr
	}
	listeners := f.listeners
	if listeners == nil {
		listeners = []config.Listener{{Name: "smtp", Address: ":25", Listening: true}}
	}
	st := config.Status{ConfigHash: f.hash, Mailboxes: f.usage, Listeners: listeners, Web: f.web, Kinds: f.kinds,
		CertificateExpires: f.certExpires, DiskFreeBytes: f.diskFree, QueueLength: f.queueLength, QueueOldest: f.queueOldest}
	if f.diskFree != nil {
		st.DiskMinFreeBytes = 1 << 30
	}
	return st, nil
}

func (f *fakeMail) Events(_ context.Context, after int64) ([]config.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	var out []config.Event
	for _, e := range f.events {
		if e.ID > after {
			out = append(out, e)
		}
	}
	return out, nil
}

func (f *fakeMail) Unblock(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusErr != nil {
		return f.statusErr
	}
	f.unblocked = append(f.unblocked, id)
	return nil
}

func (f *fakeMail) DeleteMailbox(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	// Like the service: a mailbox still in the loaded configuration keeps
	// its data, so the panel must push the configuration first.
	if n := len(f.loads); n > 0 && slices.ContainsFunc(f.loads[n-1].Mailboxes, func(m config.Mailbox) bool { return m.StorageID == id }) {
		return &config.Error{Status: 409, Msg: "the mailbox is still configured"}
	}
	f.deleted = append(f.deleted, id)
	return nil
}

func (f *fakeMail) CheckOutbound(context.Context) (config.OutboundCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outboundErr != nil {
		return config.OutboundCheck{}, f.outboundErr
	}
	if f.outbound != nil {
		return *f.outbound, nil
	}
	return config.OutboundCheck{OK: true, Target: "example.net:25"}, nil
}

func (f *fakeMail) set(fn func(f *fakeMail)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeMail) loadCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.loads)
}

func (f *fakeMail) last() *config.Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.loads) == 0 {
		return nil
	}
	return f.loads[len(f.loads)-1]
}

// fakeMX answers MX lookups from a map; other names have no MX record.
type fakeMX struct {
	mu    sync.Mutex
	hosts map[string][]string
	errs  map[string]error
	calls int
}

func (f *fakeMX) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if err := f.errs[name]; err != nil {
		return nil, err
	}
	hosts, ok := f.hosts[name]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	var out []*net.MX
	for i, h := range hosts {
		out = append(out, &net.MX{Host: h + ".", Pref: uint16(10 * (i + 1))})
	}
	return out, nil
}

func (f *fakeMX) point(domain string, hosts ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hosts[domain] = hosts
}

func (f *fakeMX) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

const testMailHost = "mail.host.test"

func strp(s string) *string { return &s }

type mailWorld struct {
	world
	mail     *fakeMail
	mx       *fakeMX
	now      time.Time
	bobBox   string // info@bobsite.example.com
	rootBox  string // root@rootsite.example.com
	bobAlias string // sales@bobsite.example.com
}

// newMailWorld: the permission world with mail. bob has the active mail
// domain bobsite.example.com with a mailbox and an alias; root has
// rootsite.example.com with a mailbox.
func newMailWorld(t *testing.T) *mailWorld {
	t.Helper()
	w := &mailWorld{world: newWorld(t), mail: &fakeMail{}, mx: &fakeMX{hosts: map[string][]string{}, errs: map[string]error{}},
		now: time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)}
	svc := w.svc
	key := make([]byte, panzerschrank.KeySize)
	rand.Read(key)
	box, err := panzerschrank.New(key)
	if err != nil {
		t.Fatal(err)
	}
	svc.secrets, svc.mail, svc.mx = box, w.mail, w.mx
	svc.now = func() time.Time { return w.now }
	svc.store.Now = func() time.Time { return w.now }
	ctx := context.Background()
	if _, err := svc.UpdateSettings(ctx, admin, SettingsUpdate{MailHost: strp(testMailHost), PostmasterAddress: strp("Hostmaster@Example.org")}); err != nil {
		t.Fatal(err)
	}
	w.mx.point("bobsite.example.com", testMailHost)
	w.mx.point("rootsite.example.com", testMailHost)
	for _, c := range []struct {
		a Actor
		d string
	}{{bob, "bobsite.example.com"}, {admin, "rootsite.example.com"}} {
		if d, err := svc.EnableMailDomain(ctx, c.a, c.d); err != nil || !d.Active {
			t.Fatalf("enable %s: %+v %v", c.d, d, err)
		}
	}
	add := func(domain, local string) string {
		m, err := svc.store.CreateMailbox(ctx, store.Mailbox{StorageID: newStorageID(), Domain: domain, LocalPart: local,
			PasswordHash: testHash(), QuotaBytes: DefaultQuotaBytes, SendPerHour: 100, SendPerDay: 500}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	w.bobBox, w.rootBox = add("bobsite.example.com", "info"), add("rootsite.example.com", "root")
	a, err := svc.CreateMailAlias(ctx, bob, "bobsite.example.com", "sales", []string{"info@bobsite.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	w.bobAlias = a.ID
	return w
}

func TestMailPermissionMatrix(t *testing.T) {
	ctx := context.Background()
	actors := []struct {
		name string
		a    Actor
	}{
		{"admin", admin}, {"other admin", bob}, {"nobody", nobody}, {"system", System},
	}
	F, U := Forbidden, Unauthenticated
	read := []Kind{ok, ok, U, ok}
	write := []Kind{ok, ok, U, F}
	n := func(i int) *int { return &i }
	ops := []struct {
		name string
		run  func(w *mailWorld, a Actor) error
		want []Kind
	}{
		{"list domains", func(w *mailWorld, a Actor) error { _, err := w.svc.MailDomains(ctx, a); return err }, read},
		{"get member's domain", func(w *mailWorld, a Actor) error {
			_, err := w.svc.MailDomainOf(ctx, a, "bobsite.example.com")
			return err
		}, read},
		{"get admin's domain", func(w *mailWorld, a Actor) error {
			_, err := w.svc.MailDomainOf(ctx, a, "rootsite.example.com")
			return err
		}, read},
		{"check member's domain", func(w *mailWorld, a Actor) error {
			_, err := w.svc.CheckMailDomain(ctx, a, "bobsite.example.com")
			return err
		}, read},
		{"enable member's other site domain", func(w *mailWorld, a Actor) error {
			_, err := w.svc.EnableMailDomain(ctx, a, "bobother.example.com")
			return err
		}, write},
		{"delete member's domain", func(w *mailWorld, a Actor) error {
			return w.svc.DeleteMailDomain(ctx, a, "bobsite.example.com", "bobsite.example.com")
		}, write},
		{"delete admin's domain", func(w *mailWorld, a Actor) error {
			return w.svc.DeleteMailDomain(ctx, a, "rootsite.example.com", "rootsite.example.com")
		}, write},
		{"list mailboxes", func(w *mailWorld, a Actor) error { _, err := w.svc.Mailboxes(ctx, a, ""); return err }, read},
		{"get admin's mailbox", func(w *mailWorld, a Actor) error { _, err := w.svc.MailboxOf(ctx, a, w.rootBox); return err },
			read},
		{"create mailbox", func(w *mailWorld, a Actor) error {
			_, err := w.svc.CreateMailbox(ctx, a, "bobsite.example.com", MailboxInput{LocalPart: "new", Password: "short"})
			if KindOf(err) == Invalid { // permitted; the password is too short
				return nil
			}
			return err
		}, write},
		{"set mailbox password", func(w *mailWorld, a Actor) error {
			err := w.svc.SetMailboxPassword(ctx, a, w.bobBox, "x")
			if KindOf(err) == Invalid { // permitted; the password is too short
				return nil
			}
			return err
		}, write},
		{"lower limits", func(w *mailWorld, a Actor) error {
			_, err := w.svc.SetMailboxLimits(ctx, a, w.bobBox, MailboxLimits{SendPerHour: n(10)})
			return err
		}, write},
		{"raise limits", func(w *mailWorld, a Actor) error {
			_, err := w.svc.SetMailboxLimits(ctx, a, w.bobBox, MailboxLimits{SendPerHour: n(1000)})
			return err
		}, write},
		{"unblock", func(w *mailWorld, a Actor) error { return w.svc.UnblockMailbox(ctx, a, w.bobBox) },
			read},
		{"delete mailbox", func(w *mailWorld, a Actor) error { return w.svc.DeleteMailbox(ctx, a, w.bobBox) }, write},
		{"list aliases", func(w *mailWorld, a Actor) error { _, err := w.svc.MailAliases(ctx, a, ""); return err }, read},
		{"create alias", func(w *mailWorld, a Actor) error {
			_, err := w.svc.CreateMailAlias(ctx, a, "bobsite.example.com", "team", []string{"a@example.org"})
			return err
		}, write},
		{"update alias", func(w *mailWorld, a Actor) error {
			_, err := w.svc.UpdateMailAlias(ctx, a, w.bobAlias, "sales", []string{"b@example.org"})
			return err
		}, write},
		{"delete alias", func(w *mailWorld, a Actor) error { return w.svc.DeleteMailAlias(ctx, a, w.bobAlias) }, write},
		{"status", func(w *mailWorld, a Actor) error { _, err := w.svc.MailStatus(ctx, a); return err }, read},
		{"outbound check", func(w *mailWorld, a Actor) error { _, err := w.svc.CheckMailOutbound(ctx, a); return err },
			read},
	}
	for _, op := range ops {
		for i, ac := range actors {
			t.Run(op.name+"/"+ac.name, func(t *testing.T) {
				w := newMailWorld(t)
				err := op.run(w, ac.a)
				if want := op.want[i]; want == ok {
					if err != nil {
						t.Fatalf("want success, got %v: %v", KindOf(err), err)
					}
				} else {
					wantKind(t, err, want)
				}
			})
		}
	}
}

func TestMailLists(t *testing.T) {
	w := newMailWorld(t)
	ctx := context.Background()
	list, err := w.svc.MailDomains(ctx, bob)
	if err != nil || len(list) != 2 || list[0].Domain != "bobsite.example.com" || list[1].Domain != "rootsite.example.com" {
		t.Fatalf("%+v %v", list, err)
	}
	boxes, _ := w.svc.Mailboxes(ctx, bob, "rootsite.example.com")
	if len(boxes) != 1 || boxes[0].Address != "root@rootsite.example.com" {
		t.Fatalf("mailboxes %+v", boxes)
	}
	if _, err := w.svc.Mailboxes(ctx, bob, "unknown.example.com"); KindOf(err) != NotFound {
		t.Fatalf("unknown domain: %v", err)
	}
	aliases, _ := w.svc.MailAliases(ctx, admin, "")
	if len(aliases) != 1 || aliases[0].Address != "sales@bobsite.example.com" {
		t.Fatalf("aliases %+v", aliases)
	}
}

func TestEnableMailDomainRules(t *testing.T) {
	svc := newService(t)
	key := make([]byte, panzerschrank.KeySize)
	rand.Read(key)
	box, err := panzerschrank.New(key)
	if err != nil {
		t.Fatal(err)
	}
	svc.secrets = box
	svc.now = func() time.Time { return time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC) }
	mx := &fakeMX{hosts: map[string][]string{}, errs: map[string]error{}}
	svc.mx = mx
	ctx := context.Background()
	if _, err := svc.UpdateSettings(ctx, admin, SettingsUpdate{MailHost: strp(testMailHost)}); err != nil {
		t.Fatal(err)
	}

	md, err := svc.EnableMailDomain(ctx, bob, "Shop.Other.org.")
	if err != nil || md.Domain != "shop.other.org" || md.Active {
		t.Fatalf("domain: %+v %v", md, err)
	}
	if !strings.Contains(md.Problem, "does not come here yet") || !strings.Contains(md.Problem, testMailHost) {
		t.Fatalf("problem %q", md.Problem)
	}
	if md.DKIMSelector != "op202611" || !strings.HasPrefix(md.DKIMRecord, "v=DKIM1; k=rsa; p=MII") {
		t.Fatalf("dkim %q %q", md.DKIMSelector, md.DKIMRecord)
	}
	// Twice: refused.
	_, err = svc.EnableMailDomain(ctx, admin, "shop.other.org")
	wantKind(t, err, Conflict)
	// The mail host itself, IP addresses and garbage.
	for _, bad := range []string{testMailHost, "192.0.2.1", "not a domain", "localhost"} {
		_, err = svc.EnableMailDomain(ctx, admin, bad)
		wantKind(t, err, Invalid)
	}
	// The private key is stored sealed.
	keys, _ := svc.store.DKIMKeys(ctx, "shop.other.org")
	if len(keys) != 1 || strings.Contains(string(keys[0].PrivateKey), "PRIVATE KEY") {
		t.Fatalf("key stored in the clear: %d", len(keys))
	}
}

func TestMailActivation(t *testing.T) {
	w := newMailWorld(t)
	svc := w.svc
	ctx := context.Background()
	md, err := svc.EnableMailDomain(ctx, bob, "bobother.example.com")
	if err != nil || md.Active {
		t.Fatalf("%+v %v", md, err)
	}
	loads := w.mail.loadCount()

	// MX elsewhere, then a null MX.
	w.mx.point("bobother.example.com", "mx.elsewhere.example")
	w.now = w.now.Add(time.Minute)
	md, _ = svc.CheckMailDomain(ctx, bob, "bobother.example.com")
	if md.Active || !strings.Contains(md.Problem, "mx.elsewhere.example, not to "+testMailHost) {
		t.Fatalf("elsewhere: %+v", md)
	}
	// Asking again at once does not look up again.
	calls := w.mx.count()
	svc.CheckMailDomain(ctx, bob, "bobother.example.com")
	if w.mx.count() != calls {
		t.Fatal("checks on request must be rate-limited")
	}
	w.mx.point("bobother.example.com", "")
	w.now = w.now.Add(time.Minute)
	md, _ = svc.CheckMailDomain(ctx, bob, "bobother.example.com")
	if md.Active || !strings.Contains(md.Problem, "no e-mail at all") {
		t.Fatalf("null MX: %+v", md)
	}
	w.mx.set(func(f *fakeMX) { f.errs["bobother.example.com"] = errors.New("timeout") })
	w.now = w.now.Add(time.Minute)
	md, _ = svc.CheckMailDomain(ctx, bob, "bobother.example.com")
	if md.Active || !strings.Contains(md.Problem, "could not be looked up") {
		t.Fatalf("lookup failure: %+v", md)
	}
	if w.mail.loadCount() != loads {
		t.Fatal("an inactive domain must not be pushed")
	}

	// The background loop looks at most every 5 minutes.
	w.mx.set(func(f *fakeMX) { delete(f.errs, "bobother.example.com") })
	w.mx.point("bobother.example.com", "backup.example.net", testMailHost)
	calls = w.mx.count()
	if svc.activateMailDomains(ctx) || w.mx.count() != calls {
		t.Fatal("checked again too soon")
	}
	w.now = w.now.Add(mailCheckEvery)
	if !svc.activateMailDomains(ctx) {
		t.Fatal("not activated")
	}
	md, _ = svc.MailDomainOf(ctx, bob, "bobother.example.com")
	if !md.Active || md.Problem != "" || md.ActivatedAt == nil {
		t.Fatalf("activated %+v", md)
	}
	// Active domains are not looked at any more.
	calls = w.mx.count()
	w.now = w.now.Add(time.Hour)
	svc.activateMailDomains(ctx)
	if w.mx.count() != calls {
		t.Fatal("active domains must not be checked")
	}
	acts, _ := svc.store.Activities(ctx, 50)
	if !slices.ContainsFunc(acts, func(a store.Activity) bool {
		return a.Action == "mail.domain.activate" && a.Target == "bobother.example.com" && a.Actor == "system"
	}) {
		t.Fatalf("no activation entry: %+v", acts)
	}
}

func (f *fakeMX) set(fn func(f *fakeMX)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func TestMailConfigOnlyActiveDomainsAndNoSecretsInViews(t *testing.T) {
	w := newMailWorld(t)
	svc := w.svc
	ctx := context.Background()
	// An inactive domain with a mailbox and an alias.
	if _, err := svc.EnableMailDomain(ctx, bob, "bobother.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateMailbox(ctx, bob, "bobother.example.com", MailboxInput{LocalPart: "Hidden", Password: "mailbox-password-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateMailAlias(ctx, bob, "bobother.example.com", "*", []string{"Hidden@bobother.example.com"}); err != nil {
		t.Fatal(err)
	}
	second, err := svc.CreateMailbox(ctx, bob, "bobsite.example.com", MailboxInput{LocalPart: "zeta", Password: "mailbox-password-2"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Address != "zeta@bobsite.example.com" || second.QuotaBytes != DefaultQuotaBytes ||
		second.SendPerHour != config.DefaultSendPerHour || second.SendPerDay != config.DefaultSendPerDay {
		t.Fatalf("defaults %+v", second)
	}

	cfg, err := svc.buildMailConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Hostname != testMailHost || cfg.PostmasterAddress != "hostmaster@example.org" {
		t.Fatalf("host %q postmaster %q", cfg.Hostname, cfg.PostmasterAddress)
	}
	var domains, boxes, aliases []string
	for _, d := range cfg.Domains {
		domains = append(domains, d.Name)
		if len(d.DKIM) != 1 || !d.DKIM[0].Active || !strings.Contains(d.DKIM[0].PrivateKeyPEM, "BEGIN PRIVATE KEY") {
			t.Fatalf("dkim of %s: %+v", d.Name, d.DKIM)
		}
		if _, err := config.ParseDKIMKey(d.DKIM[0].PrivateKeyPEM); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range cfg.Mailboxes {
		boxes = append(boxes, m.Address)
	}
	for _, a := range cfg.Aliases {
		aliases = append(aliases, a.Address)
	}
	if !slices.Equal(domains, []string{"bobsite.example.com", "rootsite.example.com"}) ||
		!slices.Equal(boxes, []string{"info@bobsite.example.com", "root@rootsite.example.com", "zeta@bobsite.example.com"}) ||
		!slices.Equal(aliases, []string{"sales@bobsite.example.com"}) {
		t.Fatalf("config: %v %v %v", domains, boxes, aliases)
	}

	// Views never carry hashes or keys.
	md, _ := svc.MailDomains(ctx, admin)
	mb, _ := svc.Mailboxes(ctx, admin, "")
	al, _ := svc.MailAliases(ctx, admin, "")
	st, _ := svc.MailStatus(ctx, admin)
	b, _ := json.Marshal([]any{md, mb, al, st})
	for _, secret := range []string{"argon2", "PRIVATE KEY", cfg.Mailboxes[0].StorageID} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("a view contains %q", secret)
		}
	}
	acts, _ := svc.store.Activities(ctx, 100)
	ab, _ := json.Marshal(acts)
	if strings.Contains(string(ab), "mailbox-password") || strings.Contains(string(ab), "argon2") {
		t.Fatal("the activity log contains a secret")
	}
}

func TestMailSync(t *testing.T) {
	w := newMailWorld(t)
	svc := w.svc
	ctx := context.Background()

	// In sync: nothing is pushed again.
	if err := svc.mailSync(ctx); err != nil {
		t.Fatal(err)
	}
	n := w.mail.loadCount()
	if n == 0 {
		t.Fatal("nothing was pushed")
	}
	if err := svc.mailSync(ctx); err != nil || w.mail.loadCount() != n {
		t.Fatalf("pushed although in sync: %v", err)
	}
	// A change is pushed once.
	if _, err := svc.SetMailboxLimits(ctx, bob, w.bobBox, MailboxLimits{SendPerDay: func(i int) *int { return &i }(50)}); err != nil {
		t.Fatal(err)
	}
	if w.mail.loadCount() != n+1 || w.mail.last().Mailboxes[0].SendPerDay != 50 {
		t.Fatalf("not pushed: %d", w.mail.loadCount())
	}

	// Mail service down: saved, NotSynced.
	w.mail.set(func(f *fakeMail) { f.statusErr = errors.New("connection refused") })
	_, err := svc.CreateMailAlias(ctx, bob, "bobsite.example.com", "team", []string{"info@bobsite.example.com"})
	wantKind(t, err, NotSynced)
	if !strings.Contains(err.Error(), "saved, but the mail server could not be updated yet") {
		t.Fatalf("message %q", err)
	}
	if list, _ := svc.MailAliases(ctx, bob, "bobsite.example.com"); len(list) != 2 {
		t.Fatalf("alias not saved: %+v", list)
	}
	// Deleting while it is down: the data is deleted once it is back.
	box, _ := svc.store.Mailbox(ctx, w.bobBox)
	wantKind(t, svc.DeleteMailbox(ctx, bob, w.bobBox), NotSynced)
	if p, _ := svc.store.PendingMailDeletes(ctx); !slices.Equal(p, []string{box.StorageID}) {
		t.Fatalf("pending %v", p)
	}
	w.mail.set(func(f *fakeMail) { f.statusErr = nil })
	if err := svc.mailSync(ctx); err != nil {
		t.Fatal(err)
	}
	if p, _ := svc.store.PendingMailDeletes(ctx); len(p) != 0 || !slices.Contains(w.mail.deleted, box.StorageID) {
		t.Fatalf("pending %v deleted %v", p, w.mail.deleted)
	}
	for _, m := range w.mail.last().Mailboxes {
		if m.StorageID == box.StorageID {
			t.Fatal("deleted mailbox still pushed")
		}
	}

	// Deleting a domain deletes its mailboxes' data.
	rootBox, _ := svc.store.Mailbox(ctx, w.rootBox)
	wantKind(t, svc.DeleteMailDomain(ctx, admin, "rootsite.example.com", "nope"), Invalid)
	if err := svc.DeleteMailDomain(ctx, admin, "RootSite.example.com", " rootsite.example.com "); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(w.mail.deleted, rootBox.StorageID) {
		t.Fatalf("data of the domain's mailbox not deleted: %v", w.mail.deleted)
	}
	for _, d := range w.mail.last().Domains {
		if d.Name == "rootsite.example.com" {
			t.Fatal("deleted domain still pushed")
		}
	}
}

func TestMailWithoutService(t *testing.T) {
	w := newMailWorld(t)
	svc := w.svc
	svc.mail = nil
	ctx := context.Background()
	if _, err := svc.CreateMailbox(ctx, bob, "bobsite.example.com", MailboxInput{LocalPart: "new", Password: "mailbox-password-1"}); err != nil {
		t.Fatalf("stored without a mail service: %v", err)
	}
	st, err := svc.MailStatus(ctx, bob)
	if err != nil || st.ServiceSetUp || !strings.Contains(st.Problem, "not running") || st.MailHost != testMailHost || st.Client.IMAPPort != 993 {
		t.Fatalf("%+v %v", st, err)
	}
	wantKind(t, svc.UnblockMailbox(ctx, admin, w.bobBox), Conflict)
	if err := svc.mailSync(ctx); err != nil {
		t.Fatal(err)
	}
	boxes, _ := svc.Mailboxes(ctx, bob, "")
	if boxes[0].Usage != nil {
		t.Fatal("usage without a mail service")
	}
}

func TestMailEventsGoToTheActivityLog(t *testing.T) {
	w := newMailWorld(t)
	svc := w.svc
	ctx := context.Background()
	w.mail.set(func(f *fakeMail) {
		f.events = []config.Event{
			{ID: 1, Kind: config.EventBlocked, Address: "info@bobsite.example.com", Detail: "hourly limit reached three times"},
			{ID: 2, Kind: config.EventListenerFailed, Detail: "port 25 is in use"},
		}
	})
	if err := svc.recordMailEvents(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.recordMailEvents(ctx); err != nil { // nothing new
		t.Fatal(err)
	}
	w.mail.set(func(f *fakeMail) {
		f.events = append(f.events, config.Event{ID: 3, Kind: config.EventBounced, StorageID: "00", Detail: "no such user"})
	})
	if err := svc.recordMailEvents(ctx); err != nil {
		t.Fatal(err)
	}
	acts, _ := svc.store.Activities(ctx, 100)
	var got []string
	for _, a := range acts {
		if a.Actor == "mail" {
			got = append(got, a.Action+" "+a.Target)
		}
	}
	want := []string{"mail.delivery.bounced 00", "mail.listener.failed ", "mail.mailbox.blocked info@bobsite.example.com"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	m, _ := svc.store.Settings(ctx)
	if m[keyMailEventsCursor] != "3" {
		t.Fatalf("cursor %q", m[keyMailEventsCursor])
	}
}

func TestMailboxLimitsAndValidation(t *testing.T) {
	w := newMailWorld(t)
	svc := w.svc
	ctx := context.Background()
	i64 := func(v int64) *int64 { return &v }
	n := func(v int) *int { return &v }

	m, err := svc.SetMailboxLimits(ctx, bob, w.bobBox, MailboxLimits{QuotaBytes: i64(1 << 30), SendPerHour: n(10), SendPerDay: n(20)})
	if err != nil || m.QuotaBytes != 1<<30 || m.SendPerHour != 10 || m.SendPerDay != 20 {
		t.Fatalf("%+v %v", m, err)
	}
	if m, err = svc.SetMailboxLimits(ctx, bob, w.bobBox, MailboxLimits{QuotaBytes: i64(2 << 30)}); err != nil || m.QuotaBytes != 2<<30 {
		t.Fatalf("raise: %+v %v", m, err)
	}
	_, err = svc.SetMailboxLimits(ctx, bob, w.bobBox, MailboxLimits{QuotaBytes: i64(512)})
	wantKind(t, err, Invalid)
	_, err = svc.SetMailboxLimits(ctx, bob, w.bobBox, MailboxLimits{SendPerHour: n(0)})
	wantKind(t, err, Invalid)
	if m, err = svc.SetMailboxLimits(ctx, admin, w.bobBox, MailboxLimits{QuotaBytes: i64(0), SendPerDay: n(5000)}); err != nil || m.QuotaBytes != 0 {
		t.Fatalf("admin: %+v %v", m, err)
	}
	_, err = svc.SetMailboxLimits(ctx, admin, w.bobBox, MailboxLimits{SendPerDay: n(maxSendPerDay + 1)})
	wantKind(t, err, Invalid)
	// Created with higher limits.
	if m, err = svc.CreateMailbox(ctx, bob, "bobsite.example.com", MailboxInput{LocalPart: "big", Password: "mailbox-password-1", QuotaBytes: i64(10 << 30)}); err != nil || m.QuotaBytes != 10<<30 {
		t.Fatalf("big: %+v %v", m, err)
	}

	for _, bad := range []string{"", "a b", "*", "x@y", "ä", strings.Repeat("a", 65), ".a", "a..b"} {
		_, err := svc.CreateMailbox(ctx, bob, "bobsite.example.com", MailboxInput{LocalPart: bad, Password: "mailbox-password-1"})
		wantKind(t, err, Invalid)
	}
	// A local part is a mailbox or an alias, not both.
	_, err = svc.CreateMailbox(ctx, bob, "bobsite.example.com", MailboxInput{LocalPart: "Sales", Password: "mailbox-password-1"})
	wantKind(t, err, Conflict)
	_, err = svc.CreateMailAlias(ctx, bob, "bobsite.example.com", "INFO", []string{"x@example.org"})
	wantKind(t, err, Conflict)
	// Alias targets.
	for _, bad := range [][]string{nil, {""}, {"not an address"}, {"a@b"}} {
		_, err := svc.CreateMailAlias(ctx, bob, "bobsite.example.com", "list", bad)
		wantKind(t, err, Invalid)
	}
	many := make([]string, config.MaxTargets+1)
	for i := range many {
		many[i] = "u" + strings.Repeat("x", i) + "@example.org"
	}
	_, err = svc.CreateMailAlias(ctx, bob, "bobsite.example.com", "list", many)
	wantKind(t, err, Invalid)
	a, err := svc.CreateMailAlias(ctx, bob, "bobsite.example.com", "*", []string{" A@Example.org ", "a@example.org"})
	if err != nil || !a.CatchAll || !slices.Equal(a.Targets, []string{"a@example.org"}) {
		t.Fatalf("catch-all %+v %v", a, err)
	}

	// Password: validated, hashed, pushed; never logged.
	wantKind(t, svc.SetMailboxPassword(ctx, bob, w.bobBox, "short"), Invalid)
	before := w.mail.last().Mailboxes[0].PasswordHash
	if err := svc.SetMailboxPassword(ctx, bob, w.bobBox, "a-new-mailbox-password"); err != nil {
		t.Fatal(err)
	}
	after := w.mail.last().Mailboxes[0].PasswordHash
	if after == before || !mailboxHashSlots.Verify(after, "a-new-mailbox-password") {
		t.Fatal("new password not pushed")
	}

	// Unblock reaches the service with the storage id.
	box, _ := svc.store.Mailbox(ctx, w.bobBox)
	if err := svc.UnblockMailbox(ctx, admin, w.bobBox); err != nil || !slices.Equal(w.mail.unblocked, []string{box.StorageID}) {
		t.Fatalf("unblock %v %v", w.mail.unblocked, err)
	}
	// Usage and block state come from the service.
	w.mail.set(func(f *fakeMail) {
		f.usage = []config.MailboxStatus{{StorageID: box.StorageID, UsedBytes: 42, Messages: 3, Blocked: true, BlockedReason: "too many sign-ins"}}
	})
	got, _ := svc.MailboxOf(ctx, bob, w.bobBox)
	if got.Usage == nil || got.Usage.UsedBytes != 42 || !got.Usage.Blocked || got.Usage.BlockedReason != "too many sign-ins" {
		t.Fatalf("usage %+v", got.Usage)
	}
}

func TestMailHostSetting(t *testing.T) {
	w := newMailWorld(t)
	svc := w.svc
	ctx := context.Background()

	st, _ := svc.Settings(ctx, admin)
	if st.MailHost != testMailHost || st.MailHostLocked || st.PostmasterAddress != "hostmaster@example.org" {
		t.Fatalf("%+v", st)
	}
	// It cannot be a mail domain, an address or a name without a dot.
	for _, bad := range []string{"bobsite.example.com", "rootsite.example.com", "192.0.2.1", "nodot"} {
		_, err := svc.UpdateSettings(ctx, admin, SettingsUpdate{MailHost: strp(bad)})
		if err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
	if _, err := svc.UpdateSettings(ctx, bob, SettingsUpdate{MailHost: strp("Mail.Example.org")}); err != nil {
		t.Fatal(err)
	}
	if w.mail.last().Hostname != "mail.example.org" {
		t.Fatalf("pushed host %q", w.mail.last().Hostname)
	}
	_, err := svc.UpdateSettings(ctx, admin, SettingsUpdate{PostmasterAddress: strp("not an address")})
	wantKind(t, err, Invalid)
	_, err = svc.UpdateSettings(ctx, nobody, SettingsUpdate{MailHost: strp("mail.example.org")})
	wantKind(t, err, Unauthenticated)

	// -hostname locks the setting and wins over it.
	svc.mailHostFlag = "mx.example.net"
	_, err = svc.UpdateSettings(ctx, admin, SettingsUpdate{MailHost: strp("other.example.net")})
	wantKind(t, err, Conflict)
	if st, _ := svc.Settings(ctx, admin); st.MailHost != "mx.example.net" || !st.MailHostLocked {
		t.Fatalf("%+v", st)
	}
	if ms, _ := svc.MailStatus(ctx, bob); ms.MailHost != "mx.example.net" || ms.Client.Server != "mx.example.net" {
		t.Fatalf("client settings %+v", ms)
	}

	// A mail host flag that is a mail domain stops the daemon.
	_, err = New(ctx, Config{Store: svc.store, Resolver: noAddrs{}, MailHost: "bobsite.example.com"})
	if err == nil {
		t.Fatal("mail host that is a mail domain must be refused")
	}
}

func TestMailCertificates(t *testing.T) {
	w := newMailWorld(t)
	svc := w.svc
	ctx := context.Background()
	dir := t.TempDir()
	svc.certs = newMailCerts(dir, TLSInternal, "", "")
	svc.now = time.Now

	if svc.mailCertsLoaded() {
		t.Fatal("loaded before the first look")
	}
	if err := svc.mailSync(ctx); !errors.Is(err, errMailCertsLoading) {
		t.Fatalf("pushed without the certificate: %v", err)
	}
	if !svc.refreshMailCerts(ctx, true) {
		t.Fatal("no certificate made")
	}
	certs := svc.mailCertificates()
	if len(certs) != 1 || !strings.Contains(certs[0].CertPEM, "BEGIN CERTIFICATE") {
		t.Fatalf("%+v", certs)
	}
	// Kept: the same one again, also after a restart.
	if svc.refreshMailCerts(ctx, true) {
		t.Fatal("changed without reason")
	}
	svc.certs = newMailCerts(dir, TLSInternal, "", "")
	svc.refreshMailCerts(ctx, true)
	if svc.mailCertificates()[0].CertPEM != certs[0].CertPEM {
		t.Fatal("not reused after a restart")
	}
	if err := svc.mailSync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := w.mail.last().Certificates; len(got) != 1 || got[0].CertPEM != certs[0].CertPEM {
		t.Fatal("certificate not pushed")
	}
	// A new mail host gets a new certificate, pushed at once.
	if _, err := svc.UpdateSettings(ctx, admin, SettingsUpdate{MailHost: strp("mx.example.net")}); err != nil {
		t.Fatal(err)
	}
	got := w.mail.last()
	if got.Hostname != "mx.example.net" || len(got.Certificates) != 1 || got.Certificates[0].CertPEM == certs[0].CertPEM {
		t.Fatal("no new certificate for the new host")
	}
	if pair, err := parseCert(got.Certificates[0]); err != nil || pair != "mx.example.net" {
		t.Fatalf("certificate for %q: %v", pair, err)
	}

	// Only with ACME are challenges answered, and only for the mail host.
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("panel")) })
	h := svc.MailChallengeHandler(next)
	get := func(host, path string) string {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "http://"+host+path, nil)
		h.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	if get("mx.example.net", "/.well-known/acme-challenge/x") != "panel" {
		t.Fatal("internal TLS has no challenges")
	}
	res := &fakeResolver{answers: map[string][]netip.Addr{}, errs: map[string]error{}}
	svc.resolver, svc.serverIPs = res, []netip.Addr{serverV4}
	svc.certs = newMailCerts(t.TempDir(), TLSACME, "", "")
	svc.refreshMailCerts(ctx, true)
	if res.count() != 1 || svc.certs.manager() == nil || !svc.mailCertsLoaded() || len(svc.mailCertificates()) != 0 {
		t.Fatalf("ACME: %d lookups", res.count())
	}
	// HTTP-01 must be offered from the start, before any challenge request
	// (autocert keeps this in an unexported field; port 443 is the proxy's, so
	// TLS-ALPN-01 alone can never succeed).
	if !reflect.ValueOf(svc.certs.manager()).Elem().FieldByName("tryHTTP01").Bool() {
		t.Fatal("the certificate manager does not offer the HTTP-01 challenge")
	}
	// ...and TLS-ALPN-01 is never tried.
	if cl := svc.certs.manager().Client; cl == nil || cl.HTTPClient == nil {
		t.Fatal("the certificate manager has no ACME client of its own")
	} else if _, ok := cl.HTTPClient.Transport.(http01Only); !ok {
		t.Fatal("the ACME client does not drop the TLS-ALPN-01 challenge")
	}
	svc.refreshMailCerts(ctx, true)
	if res.count() != 1 {
		t.Fatal("looked up again before the retry time")
	} // makes the manager; the host does not point here, so no CA is asked
	if body := get("mx.example.net:80", "/.well-known/acme-challenge/unknown-token"); body == "panel" {
		t.Fatal("challenge for the mail host reached the panel")
	}
	if get("other.example.net", "/.well-known/acme-challenge/x") != "panel" || get("mx.example.net", "/") != "panel" {
		t.Fatal("other requests must reach the panel")
	}
}

func parseCert(c config.Certificate) (string, error) {
	cfg := config.Config{Certificates: []config.Certificate{c}}
	if err := cfg.Validate(); err != nil {
		return "", err
	}
	block, _ := pem.Decode([]byte(c.CertPEM))
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", err
	}
	return leaf.DNSNames[0], nil
}

func TestRunKeepsMailInSync(t *testing.T) {
	w := newMailWorld(t)
	svc := w.svc
	svc.unhealthyRetry = 10 * time.Millisecond
	n := w.mail.loadCount()
	w.mail.set(func(f *fakeMail) {
		f.hash = "" // e.g. a restarted mail service without its configuration
		f.events = []config.Event{{ID: 7, Kind: config.EventBlocked, Address: "info@bobsite.example.com", Detail: "x"}}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go svc.Run(ctx, time.Hour)
	deadline := time.Now().Add(5 * time.Second)
	for w.mail.loadCount() == n {
		if time.Now().After(deadline) {
			t.Fatal("the mail service was not synced")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for {
		m, _ := svc.store.Settings(context.Background())
		if m[keyMailEventsCursor] == "7" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("events not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Admins can make a domain receive mail without its MX pointing here; the
// system cannot.
func TestActivateMailDomainManually(t *testing.T) {
	w := newMailWorld(t)
	svc := w.svc
	ctx := context.Background()
	if _, err := svc.EnableMailDomain(ctx, bob, "bobother.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ActivateMailDomain(ctx, System, "bobother.example.com"); KindOf(err) != Forbidden {
		t.Fatalf("system: %v", err)
	}
	if _, err := svc.ActivateMailDomain(ctx, nobody, "bobother.example.com"); KindOf(err) != Unauthenticated {
		t.Fatalf("nobody: %v", err)
	}
	loads := w.mail.loadCount()
	md, err := svc.ActivateMailDomain(ctx, admin, "bobother.example.com")
	if err != nil || !md.Active {
		t.Fatalf("admin: %+v %v", md, err)
	}
	if w.mail.loadCount() == loads {
		t.Fatal("activating must push the configuration")
	}
	found := false
	for _, d := range w.mail.last().Domains {
		found = found || d.Name == "bobother.example.com"
	}
	if !found {
		t.Fatal("the activated domain is not in the configuration")
	}
}

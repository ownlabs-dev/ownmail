package control

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/store"
)

func TestMergeSPF(t *testing.T) {
	long := "v=spf1"
	for i := range 10 {
		long += fmt.Sprintf(" include:_spf%d.example.net", i)
	}
	cases := []struct {
		name, in, want string
		ok             bool
		conflict       string // part of the reason; "" if none
	}{
		{"soft fail kept", "v=spf1 include:_spf.google.com ~all", "v=spf1 mx include:_spf.google.com ~all", false, ""},
		{"redirect kept", "v=spf1 redirect=_spf.example.net", "v=spf1 mx redirect=_spf.example.net", false, ""},
		{"only version", "v=spf1", "v=spf1 mx", false, ""},
		{"upper case version", "V=SPF1 a -all", "v=spf1 mx a -all", false, ""},
		{"mx already", "v=spf1 mx -all", "v=spf1 mx -all", true, ""},
		{"+mx already", "v=spf1 a +mx ~all", "v=spf1 a +mx ~all", true, ""},
		{"mx of another domain", "v=spf1 mx:other.example -all", "v=spf1 mx mx:other.example -all", false, ""},
		{"+all", "v=spf1 a +all", "", false, "+all"},
		{"bare all", "v=spf1 all", "", false, "+all"},
		{"?all", "v=spf1 include:x.example ?all", "", false, "?all"},
		{"-mx", "v=spf1 -mx -all", "", false, "forbids"},
		{"ten lookups plus mx", long + " -all", "", false, "11 look-ups"},
		{"nine lookups plus mx", "v=spf1 a ptr exists:x.example include:1 include:2 include:3 include:4 include:5 include:6 -all",
			"v=spf1 mx a ptr exists:x.example include:1 include:2 include:3 include:4 include:5 include:6 -all", false, ""},
		{"redirect counts", "v=spf1 include:1 include:2 include:3 include:4 include:5 include:6 include:7 include:8 include:9 redirect=x.example", "", false, "11 look-ups"},
		{"ip and exp do not count", "v=spf1 ip4:192.0.2.0/24 ip6:2001:db8::/32 exp=explain.example -all", "v=spf1 mx ip4:192.0.2.0/24 ip6:2001:db8::/32 exp=explain.example -all", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := mergeSPF(c.in, "mx")
			if c.conflict != "" {
				if !strings.Contains(m.conflict.en, c.conflict) || m.value != c.in {
					t.Fatalf("want conflict %q, got %+v", c.conflict, m)
				}
				return
			}
			if m.conflict.en != "" || m.ok != c.ok || m.value != c.want {
				t.Fatalf("got %+v, want %q ok=%v", m, c.want, c.ok)
			}
		})
	}
	// Judging: none, one, two SPF records.
	spec := mailRecordSpec{kind: MailRecordSPF, typ: "TXT", sub: "@", want: defaultSPF}
	if j := judge(spec, testMailHost, []string{"google-site-verification=x"}); j.status != RecordMissing || j.want != defaultSPF {
		t.Fatalf("none: %+v", j)
	}
	if j := judge(spec, testMailHost, []string{"v=spf1 -all", "v=spf1 mx -all"}); j.status != RecordConflict || !strings.Contains(j.note.en, "several entries") {
		t.Fatalf("two: %+v", j)
	}
	if j := judge(spec, testMailHost, []string{"v=spf1 a +all"}); j.status != RecordConflict {
		t.Fatalf("+all: %+v", j)
	}
}

// fakeDNS answers every kind of lookup from maps of name and type to
// values, like a domain's authoritative nameservers; names in errs fail.
type fakeDNS struct {
	mu   sync.Mutex
	recs map[string][]string // "name TYPE" -> values
	ptr  map[string][]string
	errs map[string]error
}

func newFakeDNS() *fakeDNS {
	return &fakeDNS{recs: map[string][]string{}, ptr: map[string][]string{}, errs: map[string]error{}}
}

func (f *fakeDNS) put(name, typ string, values ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recs[name+" "+typ] = values
}

func (f *fakeDNS) fail(name string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs[name] = err
}

func (f *fakeDNS) values(name, typ string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name = strings.TrimSuffix(name, ".")
	if err := f.errs[name]; err != nil {
		return nil, err
	}
	if v := f.recs[name+" "+typ]; len(v) > 0 {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (f *fakeDNS) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	v, err := f.values(name, "MX")
	var out []*net.MX
	for _, x := range v {
		var pref uint16
		var host string
		fmt.Sscanf(x, "%d %s", &pref, &host)
		out = append(out, &net.MX{Pref: pref, Host: host})
	}
	return out, err
}

// LookupNetIP follows CNAMEs, then answers A and AAAA records.
func (f *fakeDNS) LookupNetIP(_ context.Context, _, name string) ([]netip.Addr, error) {
	for range 8 {
		v, err := f.values(name, "CNAME")
		if err != nil {
			var de *net.DNSError
			if !errors.As(err, &de) {
				return nil, err
			}
			break
		}
		name = strings.TrimSuffix(v[0], ".")
	}
	var out []netip.Addr
	for _, typ := range []string{"A", "AAAA"} {
		v, err := f.values(name, typ)
		var de *net.DNSError
		if err != nil && !errors.As(err, &de) {
			return nil, err
		}
		for _, x := range v {
			out = append(out, netip.MustParseAddr(x))
		}
	}
	if len(out) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
	}
	return out, nil
}

func (f *fakeDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	return f.values(name, "TXT")
}

func (f *fakeDNS) LookupSRV(_ context.Context, _, _, name string) (string, []*net.SRV, error) {
	v, err := f.values(name, "SRV")
	var out []*net.SRV
	for _, x := range v {
		var r net.SRV
		fmt.Sscanf(x, "%d %d %d %s", &r.Priority, &r.Weight, &r.Port, &r.Target)
		out = append(out, &r)
	}
	return name + ".", out, err
}

func (f *fakeDNS) LookupAddr(_ context.Context, addr string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.errs[addr]; err != nil {
		return nil, err
	}
	if n, ok := f.ptr[addr]; ok {
		return n, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
}

type recordsWorld struct {
	*mailWorld
	dns *fakeDNS
}

// newRecordsWorld: the mail world where DNS answers from fakeDNS and the
// server's address is serverV4; bobzone.org has mail (MX elsewhere, so not
// active) and some records already.
func newRecordsWorld(t *testing.T) *recordsWorld {
	t.Helper()
	w := &recordsWorld{mailWorld: newMailWorld(t), dns: newFakeDNS()}
	svc := w.svc
	svc.resolver, svc.mx = w.dns, w.dns
	svc.serverIPs = []netip.Addr{serverV4}
	d := w.dns
	d.put("bobzone.org", "MX", "10 mx.other.net.")
	d.put("bobzone.org", "TXT", "google-site-verification=xyz", "v=spf1 include:_spf.google.com ~all")
	d.put("_dmarc.bobzone.org", "TXT", "v=DMARC1; p=reject")
	d.put("_imaps._tcp.bobzone.org", "SRV", "0 1 993 mail.host.test.")
	d.put(testMailHost, "A", serverV4.String())
	md, err := svc.EnableMailDomain(context.Background(), bob, "bobzone.org")
	if err != nil || md.Active {
		t.Fatalf("enable: %+v %v", md, err)
	}
	return w
}

func recordOf(t *testing.T, r MailRecords, kind string) MailRecord {
	t.Helper()
	for _, x := range r.Records {
		if x.Kind == kind {
			return x
		}
	}
	t.Fatalf("no %s record in %+v", kind, r.Records)
	return MailRecord{}
}

func TestMailRecordStatuses(t *testing.T) {
	w := newRecordsWorld(t)
	ctx := context.Background()
	w.dns.fail("_submissions._tcp.bobzone.org", errors.New("timeout"))

	r, err := w.svc.MailRecords(ctx, bob, "BobZone.org")
	if err != nil {
		t.Fatal(err)
	}
	if r.Domain != "bobzone.org" || r.MailHost != testMailHost || r.CanApply || r.ApplyNote == "" {
		t.Fatalf("records %+v", r)
	}
	for _, x := range r.Records {
		if x.TTL != 3600 {
			t.Fatalf("ttl %+v", x)
		}
		switch x.Status {
		case RecordOK, RecordMissing, RecordDifferent, RecordUnknown:
		default:
			t.Fatalf("status %+v", x)
		}
	}
	mx := recordOf(t, r, MailRecordMX)
	if mx.Status != RecordDifferent || mx.Want != "10 mail.host.test." || !slices.Equal(mx.Found, []string{"10 mx.other.net."}) ||
		mx.Name != "@" || mx.FQDN != "bobzone.org" || !strings.Contains(mx.Note, "mx.other.net") {
		t.Fatalf("mx %+v", mx)
	}
	spf := recordOf(t, r, MailRecordSPF)
	if spf.Status != RecordDifferent || spf.Want != "v=spf1 mx include:_spf.google.com ~all" || len(spf.Found) != 1 {
		t.Fatalf("spf %+v", spf)
	}
	dkim := recordOf(t, r, MailRecordDKIM)
	md, _ := w.svc.MailDomainOf(ctx, bob, "bobzone.org")
	if dkim.Status != RecordMissing || dkim.Want != md.DKIMRecord || dkim.Name != md.DKIMSelector+"._domainkey" || dkim.Type != "TXT" {
		t.Fatalf("dkim %+v", dkim)
	}
	if !strings.Contains(dkim.Note, "split") {
		t.Fatalf("no split hint for a long DKIM record: %q", dkim.Note)
	}
	dmarc := recordOf(t, r, MailRecordDMARC)
	if dmarc.Status != RecordOK || dmarc.Want != "v=DMARC1; p=reject" || !strings.Contains(dmarc.Note, "keep them as they are") || dmarc.FQDN != "_dmarc.bobzone.org" {
		t.Fatalf("dmarc %+v", dmarc)
	}
	if sub := recordOf(t, r, MailRecordSRVSubmissions); sub.Status != RecordUnknown || sub.Want != "0 1 465 mail.host.test." || len(sub.Found) != 0 || !sub.Optional {
		t.Fatalf("submissions %+v", sub)
	}
	if imaps := recordOf(t, r, MailRecordSRVIMAPS); imaps.Status != RecordOK || imaps.Name != "_imaps._tcp" || !imaps.Optional {
		t.Fatalf("imaps %+v", imaps)
	}
	// The mail host's own records.
	if a := recordOf(t, r, MailRecordHostA); a.Status != RecordOK || a.Want != serverV4.String() || a.FQDN != testMailHost || a.Optional {
		t.Fatalf("host A %+v", a)
	}
	for _, x := range r.Records {
		if x.Kind == MailRecordHostAAAA {
			t.Fatalf("AAAA without IPv6: %+v", x)
		}
	}
	if hs := recordOf(t, r, MailRecordHostSPF); hs.Status != RecordMissing || hs.Want != defaultHostSPF {
		t.Fatalf("host SPF %+v", hs)
	}
	// The reverse name hint.
	if r.PTR.ID != HealthPTR || r.PTR.State != HealthError || !slices.Equal(r.PTR.Expected, []string{serverV4.String() + " → " + testMailHost}) {
		t.Fatalf("ptr %+v", r.PTR)
	}

	_, err = w.svc.MailRecords(ctx, bob, "unknown.example")
	wantKind(t, err, NotFound)
	_, err = w.svc.MailRecords(ctx, nobody, "bobzone.org")
	wantKind(t, err, Unauthenticated)

	// Several SPF records are a conflict, answered as different.
	w.dns.put("bobzone.org", "TXT", "v=spf1 -all", "v=spf1 mx ~all")
	w.dns.put("bobzone.org", "MX", "10 mail.host.test.")
	w.dns.put(testMailHost, "TXT", "v=spf1 a -all")
	w.dns.put(testMailHost, "A", "198.51.100.7")
	w.dns.ptr[serverV4.String()] = []string{testMailHost + "."}
	r, _ = w.svc.MailRecords(ctx, bob, "bobzone.org")
	if spf := recordOf(t, r, MailRecordSPF); spf.Status != RecordDifferent || !strings.Contains(spf.Note, "several entries") {
		t.Fatalf("two SPF %+v", spf)
	}
	if mx := recordOf(t, r, MailRecordMX); mx.Status != RecordOK {
		t.Fatalf("mx %+v", mx)
	}
	if hs := recordOf(t, r, MailRecordHostSPF); hs.Status != RecordOK {
		t.Fatalf("host SPF %+v", hs)
	}
	if a := recordOf(t, r, MailRecordHostA); a.Status != RecordDifferent || !slices.Equal(a.Found, []string{"198.51.100.7"}) {
		t.Fatalf("host A elsewhere %+v", a)
	}
	if r.PTR.State != HealthOK {
		t.Fatalf("ptr %+v", r.PTR)
	}

	// The mail host must be set.
	w.svc.settingsMu.Lock()
	w.svc.settings.mailHost = ""
	w.svc.settingsMu.Unlock()
	_, err = w.svc.MailRecords(ctx, bob, "bobzone.org")
	wantKind(t, err, Conflict)
}

// TestMailHostAddressRecords: with an IPv6 address both records are
// listed; without known addresses nothing can be told.
func TestMailHostAddressRecords(t *testing.T) {
	w := newRecordsWorld(t)
	ctx := context.Background()
	w.svc.serverIPs = []netip.Addr{serverV4, serverV6}
	r, err := w.svc.MailRecords(ctx, bob, "bobzone.org")
	if err != nil {
		t.Fatal(err)
	}
	if a := recordOf(t, r, MailRecordHostA); a.Status != RecordOK {
		t.Fatalf("A %+v", a)
	}
	if aaaa := recordOf(t, r, MailRecordHostAAAA); aaaa.Status != RecordMissing || aaaa.Want != serverV6.String() || aaaa.Optional {
		t.Fatalf("AAAA %+v", aaaa)
	}

	w.svc.serverIPs = nil
	r, err = w.svc.MailRecords(ctx, bob, "bobzone.org")
	if err != nil {
		t.Fatal(err)
	}
	a := recordOf(t, r, MailRecordHostA)
	if a.Status != RecordUnknown || a.Want != "" || !slices.Equal(a.Found, []string{serverV4.String()}) || !strings.Contains(a.Note, "settings") {
		t.Fatalf("A without addresses %+v", a)
	}
	if r.PTR.State != HealthUnknown {
		t.Fatalf("ptr %+v", r.PTR)
	}
}

// TestCloudflareProxy: a name that answers with the addresses of
// Cloudflare's proxy is told to be set to "DNS only", also without the
// server's addresses.
func TestCloudflareProxy(t *testing.T) {
	w := newRecordsWorld(t)
	ctx := context.Background()
	d := w.dns
	w.svc.serverIPs = []netip.Addr{serverV4}
	d.put(testMailHost, "A", "104.21.32.1")
	d.put("autoconfig.bobzone.org", "A", "172.67.1.1")
	r, err := w.svc.MailRecords(ctx, bob, "bobzone.org")
	if err != nil {
		t.Fatal(err)
	}
	if a := recordOf(t, r, MailRecordHostA); a.Status != RecordDifferent || a.Note != cloudflareMailHostNote.en || a.Optional {
		t.Fatalf("host A %+v", a)
	}
	if ac := recordOf(t, r, MailRecordAutoconfig); ac.Status != RecordDifferent || ac.Note != cloudflareSetupNote.en {
		t.Fatalf("autoconfig %+v", ac)
	}
	// Another foreign address keeps the usual note.
	d.put("autoconfig.bobzone.org", "A", "198.51.100.7")
	r, _ = w.svc.MailRecords(ctx, bob, "bobzone.org")
	if ac := recordOf(t, r, MailRecordAutoconfig); ac.Note == cloudflareSetupNote.en {
		t.Fatalf("autoconfig elsewhere %+v", ac)
	}

	// A server with only IPv6: the proxied A record must go.
	w.svc.serverIPs = []netip.Addr{serverV6}
	r, _ = w.svc.MailRecords(ctx, bob, "bobzone.org")
	if a := recordOf(t, r, MailRecordHostA); a.Status != RecordDifferent || a.Note != cloudflareStrayNote.en || a.Optional || a.Want != "" {
		t.Fatalf("host A of a server without IPv4 %+v", a)
	}

	w.svc.serverIPs = nil
	r, _ = w.svc.MailRecords(ctx, bob, "bobzone.org")
	if a := recordOf(t, r, MailRecordHostA); a.Status != RecordUnknown || a.Note != cloudflareMailHostNote.en {
		t.Fatalf("host A without addresses %+v", a)
	}
}

// TestMailSetupNames: the names for setting up mail programs are judged
// against the server's addresses, or without them, against where the mail
// host points.
func TestMailSetupNames(t *testing.T) {
	w := newRecordsWorld(t)
	ctx := context.Background()
	d := w.dns
	d.put("autoconfig.bobzone.org", "A", serverV4.String())
	d.put("autodiscover.bobzone.org", "A", "198.51.100.7")

	r, err := w.svc.MailRecords(ctx, bob, "bobzone.org")
	if err != nil {
		t.Fatal(err)
	}
	ac, ad := recordOf(t, r, MailRecordAutoconfig), recordOf(t, r, MailRecordAutodiscover)
	if ac.Status != RecordOK || !ac.Optional || ac.Type != "CNAME" || ac.Want != testMailHost+"." || ac.FQDN != "autoconfig.bobzone.org" {
		t.Fatalf("autoconfig %+v", ac)
	}
	if ad.Status != RecordDifferent || !slices.Equal(ad.Found, []string{"198.51.100.7"}) || !ad.Optional {
		t.Fatalf("autodiscover %+v", ad)
	}
	// Mail is delivered and accepted without the names programs look up;
	// it is not without these.
	for _, kind := range []string{MailRecordMX, MailRecordSPF, MailRecordDKIM, MailRecordDMARC, MailRecordHostSPF} {
		if x := recordOf(t, r, kind); x.Optional {
			t.Fatalf("%s is not optional", kind)
		}
	}

	// Without the server's addresses: a CNAME to the mail host is fine.
	w.svc.serverIPs = nil
	d.put("autodiscover.bobzone.org", "CNAME", testMailHost+".")
	d.put("autodiscover.bobzone.org", "A")
	r, _ = w.svc.MailRecords(ctx, bob, "bobzone.org")
	if ad := recordOf(t, r, MailRecordAutodiscover); ad.Status != RecordOK {
		t.Fatalf("autodiscover by CNAME %+v", ad)
	}
	// Nor where the mail host points: nothing can be told.
	d.put(testMailHost, "A")
	r, _ = w.svc.MailRecords(ctx, bob, "bobzone.org")
	if ad := recordOf(t, r, MailRecordAutodiscover); ad.Status != RecordUnknown {
		t.Fatalf("autodiscover without a target %+v", ad)
	}
}

// TestDAVRecords: with calendars and contacts on the mail host, the
// records that let their programs find the server come with the others.
func TestDAVRecords(t *testing.T) {
	w := newRecordsWorld(t)
	ctx := context.Background()
	if p := w.svc.selfServiceProblem(); p != "" {
		t.Fatal(p)
	}
	d := w.dns
	for _, name := range []string{"_caldavs._tcp.bobzone.org", "_carddavs._tcp.bobzone.org"} {
		d.put(name, "SRV", "0 1 443 mail.host.test.")
		d.put(name, "TXT", "path=/dav/")
	}
	r, err := w.svc.MailRecords(ctx, bob, "bobzone.org")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{MailRecordSRVCalDAV, MailRecordTXTCalDAV, MailRecordSRVCardDAV, MailRecordTXTCardDAV} {
		if x := recordOf(t, r, kind); x.Status != RecordOK || !x.Optional {
			t.Fatalf("%s %+v", kind, x)
		}
	}
	// Another path is different.
	d.put("_caldavs._tcp.bobzone.org", "TXT", "path=/caldav/")
	r, _ = w.svc.MailRecords(ctx, bob, "bobzone.org")
	if x := recordOf(t, r, MailRecordTXTCalDAV); x.Status != RecordDifferent {
		t.Fatalf("%+v", x)
	}
	// Programs get the address too.
	if c := w.svc.clientSettings(testMailHost, store.MailDomain{}); c.DAVURL != "https://mail.host.test/dav/" {
		t.Fatal(c.DAVURL)
	}
}

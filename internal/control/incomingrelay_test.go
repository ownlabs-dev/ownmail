package control

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// TestIncomingRelaySettings: relays are set only by a person signed in
// with a password, wide networks and wrong names are refused, the list is
// normalized, shown, pushed to the mail service (networks only) and
// removed with an empty list.
func TestIncomingRelaySettings(t *testing.T) {
	w := newMailWorld(t)
	ctx := context.Background()
	list := []IncomingRelay{{Name: " Home relay ", Networks: []string{"203.0.113.0/24", " 2001:db8:5::1 ", "203.0.113.0/24"},
		MXHosts: []string{"MX.Relay.example.", ""}}}

	for _, a := range []Actor{
		{UserID: admin.UserID, Name: admin.Name, Admin: true, Via: ViaToken, tokenName: "w"},
		{UserID: admin.UserID, Name: admin.Name, Admin: true, Via: ViaOAuth},
	} {
		if _, err := w.svc.UpdateSettings(ctx, a, SettingsUpdate{MailIncomingRelays: &list}); KindOf(err) != Forbidden {
			t.Fatalf("%s sets relays: %v", a.Via, err)
		}
	}
	for _, bad := range [][]IncomingRelay{
		{{Name: "wide", Networks: []string{"0.0.0.0/0"}}},
		{{Name: "wide", Networks: []string{"10.0.0.0/15"}}},
		{{Name: "wide", Networks: []string{"2001:db8::/31"}}},
		{{Name: "", Networks: []string{"203.0.113.5"}}},
		{{Name: "none", Networks: nil}},
		{{Name: "typo", Networks: []string{"203.0.113.300"}}},
		{{Name: "self", Networks: []string{"203.0.113.5"}, MXHosts: []string{testMailHost}}},
		{{Name: "a", Networks: []string{"203.0.113.5"}}, {Name: "A", Networks: []string{"203.0.113.6"}}},
	} {
		if _, err := w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailIncomingRelays: &bad}); KindOf(err) != Invalid {
			t.Fatalf("%+v: %v", bad, err)
		}
	}

	s, err := w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailIncomingRelays: &list})
	if err != nil {
		t.Fatal(err)
	}
	want := IncomingRelay{Name: "Home relay", Networks: []string{"203.0.113.0/24", "2001:db8:5::1"}, MXHosts: []string{"mx.relay.example"}}
	if len(s.MailIncomingRelays) != 1 || !incomingRelaysEqual(s.MailIncomingRelays, []IncomingRelay{want}) {
		t.Fatalf("view %+v", s.MailIncomingRelays)
	}
	cfg := w.mail.last()
	if len(cfg.IncomingRelays) != 1 || cfg.IncomingRelays[0].Name != "Home relay" || !slices.Equal(cfg.IncomingRelays[0].Networks, want.Networks) {
		t.Fatalf("pushed %+v", cfg.IncomingRelays)
	}
	// Read back after a start.
	if err := w.svc.loadSettings(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := w.svc.Settings(ctx, admin); !incomingRelaysEqual(v.MailIncomingRelays, []IncomingRelay{want}) {
		t.Fatalf("loaded %+v", v.MailIncomingRelays)
	}

	empty := []IncomingRelay{}
	if s, err = w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailIncomingRelays: &empty}); err != nil || len(s.MailIncomingRelays) != 0 || s.MailIncomingRelays == nil {
		t.Fatalf("removed: %+v %v", s.MailIncomingRelays, err)
	}
	if cfg := w.mail.last(); len(cfg.IncomingRelays) != 0 {
		t.Fatalf("pushed %+v", cfg.IncomingRelays)
	}
}

// TestIncomingRelayRecords: with a relay as the only MX, the domains want
// its MX hosts and SPF names the mail host by name; as a backup, both MX
// with priorities. Right records are right (no DNS notice), and the
// MTA-STS policy lists every MX host.
func TestIncomingRelayRecords(t *testing.T) {
	w := newRecordsWorld(t)
	ctx := context.Background()
	const domain = "bobsite.example.com"
	relays := []IncomingRelay{{Name: "relay", Networks: []string{"203.0.113.0/24"}, MXHosts: []string{"mx1.relay.example", "mx2.relay.example"}}}
	if _, err := w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailIncomingRelays: &relays}); err != nil {
		t.Fatal(err)
	}

	r, err := w.svc.MailRecords(ctx, bob, "bobzone.org")
	if err != nil {
		t.Fatal(err)
	}
	mx := recordOf(t, r, MailRecordMX)
	if mx.Want != "10 mx1.relay.example., 10 mx2.relay.example." || mx.Status != RecordDifferent || !strings.Contains(mx.Note, "relay") {
		t.Fatalf("mx %+v", mx)
	}
	if spf := recordOf(t, r, MailRecordSPF); spf.Want != "v=spf1 a:"+testMailHost+" include:_spf.google.com ~all" {
		t.Fatalf("spf %+v", spf)
	}
	if !strings.Contains(r.ZoneFile, "IN MX    10 mx1.relay.example.\n") || !strings.Contains(r.ZoneFile, "IN MX    10 mx2.relay.example.\n") {
		t.Fatalf("zone file:\n%s", r.ZoneFile)
	}
	policy, _, _ := w.svc.MTASTSPolicyFor(ctx, "mta-sts."+domain)
	if policy != "version: STSv1\r\nmode: testing\r\nmx: mx1.relay.example\r\nmx: mx2.relay.example\r\nmax_age: 604800\r\n" {
		t.Fatalf("policy %q", policy)
	}

	// Every needed record in place: nothing wrong, so no DNS notice.
	put := func(domain string) {
		recs, err := w.svc.MailRecords(ctx, System, domain)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range recs.Records {
			if !r.Optional && !strings.HasPrefix(r.Kind, "mail-host") {
				w.dns.put(r.FQDN, r.Type, wantValues(r)...)
			}
		}
		recs, _ = w.svc.MailRecords(ctx, System, domain)
		if wrong, unknown := wrongRecords(recs, nil); len(wrong) > 0 || unknown {
			t.Fatalf("%s: wrong %v (unknown %v)", domain, wrong, unknown)
		}
		if mx := recordOf(t, recs, MailRecordMX); mx.Status != RecordOK {
			t.Fatalf("mx %+v", mx)
		}
	}
	put(domain)

	// A backup MX: the mail host first, the relay after it.
	relays[0].Backup = true
	if _, err := w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailIncomingRelays: &relays}); err != nil {
		t.Fatal(err)
	}
	r, _ = w.svc.MailRecords(ctx, bob, domain)
	if mx := recordOf(t, r, MailRecordMX); mx.Want != "10 "+testMailHost+"., 20 mx1.relay.example., 20 mx2.relay.example." || mx.Status != RecordDifferent {
		t.Fatalf("backup mx %+v", mx)
	}
	if spf := recordOf(t, r, MailRecordSPF); !strings.HasPrefix(spf.Want, "v=spf1 mx") {
		t.Fatalf("backup spf %+v", spf)
	}
	policy, _, _ = w.svc.MTASTSPolicyFor(ctx, "mta-sts."+domain)
	if !strings.Contains(policy, "mx: "+testMailHost+"\r\nmx: mx1.relay.example\r\nmx: mx2.relay.example\r\n") {
		t.Fatalf("backup policy %q", policy)
	}
	put(domain)
}

// TestInboundHealth: the server status names the relays and their port.
func TestInboundHealth(t *testing.T) {
	w := newMailWorld(t)
	ctx := context.Background()
	if c := w.svc.healthInbound(nil); c.State != HealthOK || len(c.Found) != 0 || !strings.Contains(c.Detail, "directly on port 25") {
		t.Fatalf("direct %+v", c)
	}
	relays := []IncomingRelay{{Name: "Backup MX", Networks: []string{"203.0.113.5"}}}
	if _, err := w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailIncomingRelays: &relays}); err != nil {
		t.Fatal(err)
	}
	if c := w.svc.healthInbound(nil); !slices.Equal(c.Found, []string{"Backup MX"}) || !strings.Contains(c.Detail, "port 25 of this server") {
		t.Fatalf("relay on port 25 %+v", c)
	}
	st := &config.Status{Listeners: []config.Listener{{Name: "smtp-relay", Address: ":2525", Listening: true}}}
	if c := w.svc.healthInbound(st); !strings.Contains(c.Detail, "handed on to :2525") || c.DetailWords[0].Code != "inbound_relay_port" {
		t.Fatalf("relay port %+v", c)
	}
}

// The port for relays, turned off unless chosen, is no problem to mail
// the administrators about.
func TestDisabledRelayPortNoNotice(t *testing.T) {
	t.Parallel()
	st := config.Status{Listeners: []config.Listener{
		{Name: "smtp", Address: ":25", Listening: true},
		{Name: "smtp-relay", Error: config.ListenerDisabled},
	}}
	if n, _ := listenersProblem(st); n != nil {
		t.Fatalf("notice %+v", n)
	}
	st.Listeners[1] = config.Listener{Name: "smtp-relay", Address: ":2525", Error: "address in use"}
	if n, _ := listenersProblem(st); n == nil {
		t.Fatal("a port that failed is no notice")
	}
}

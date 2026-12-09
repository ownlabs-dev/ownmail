package control

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// pushedDomain is the domain name as last pushed to the mail service.
func (w *mailWorld) pushedDomain(t *testing.T, name string) config.Domain {
	t.Helper()
	for _, d := range w.mail.last().Domains {
		if d.Name == name {
			return d
		}
	}
	t.Fatalf("domain %s not pushed", name)
	return config.Domain{}
}

// TestMailDomainRelay (#179): a domain admin sets their domain's relay;
// the password is sealed like the server-wide one, never shown, pushed
// with that domain only, kept only for the same relay and user, and the
// relay is removed with an empty host. Admins of other domains don't see
// the domain; access tokens may read but never set or test it.
func TestMailDomainRelay(t *testing.T) {
	ctx := context.Background()
	w := newMailWorld(t)
	bob := domainAdmin(t, w.svc, "keeper@example.org", "bobsite.example.com")
	in := RelayInput{Host: "SMTP.Provider.example.", Port: 587, Username: "bob", Password: strPtr("relay-pw")}

	d, err := w.svc.SetMailDomainRelay(ctx, bob, "BobSite.example.com", in)
	if err != nil {
		t.Fatal(err)
	}
	if r := d.Relay; r == nil || r.Host != "smtp.provider.example" || r.Port != 587 || r.Username != "bob" || !r.PasswordSet {
		t.Fatalf("view %+v", d.Relay)
	}
	raw, _ := json.Marshal(d)
	md, _ := w.svc.store.MailDomain(ctx, "bobsite.example.com")
	if strings.Contains(string(raw), "relay-pw") || strings.Contains(md.Relay, "relay-pw") || md.Relay == "" {
		t.Fatalf("password shown or stored in the clear: %s / %q", raw, md.Relay)
	}
	if r := w.pushedDomain(t, "bobsite.example.com").Relay; r == nil || r.Host != "smtp.provider.example" || r.Password != "relay-pw" {
		t.Fatalf("pushed %+v", r)
	}
	if w.pushedDomain(t, "rootsite.example.com").Relay != nil || w.mail.last().Relay != nil {
		t.Fatal("pushed for the wrong domain or the whole server")
	}
	if a := w.activity(t, "mail.domain.relay"); len(a) != 1 || a[0].Target != "bobsite.example.com" ||
		a[0].Detail != "smtp.provider.example:587 as bob" {
		t.Fatalf("activity: %+v", a)
	}

	// Without a password: kept for the same relay and user only.
	same := RelayInput{Host: "smtp.provider.example", Port: 465, Username: "bob"}
	if _, err := w.svc.SetMailDomainRelay(ctx, bob, "bobsite.example.com", same); err != nil {
		t.Fatalf("same relay: %v", err)
	}
	if r := w.pushedDomain(t, "bobsite.example.com").Relay; r.Port != 465 || r.Password != "relay-pw" {
		t.Fatalf("pushed %+v", r)
	}
	other := RelayInput{Host: "evil.example", Port: 465, Username: "bob"}
	if _, err := w.svc.SetMailDomainRelay(ctx, bob, "bobsite.example.com", other); KindOf(err) != Invalid {
		t.Fatalf("saved password for another relay: %v", err)
	}
	if _, err := w.svc.TestMailDomainRelay(ctx, bob, "bobsite.example.com", other); KindOf(err) != Invalid {
		t.Fatalf("test with the saved password for another relay: %v", err)
	}
	// The server-wide relay's saved password is not the domain's.
	if _, err := w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailRelay: &RelayInput{Host: "server.relay.example", Port: 465, Username: "srv", Password: strPtr("server-pw")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.SetMailDomainRelay(ctx, admin, "rootsite.example.com", RelayInput{Host: "server.relay.example", Port: 465, Username: "srv"}); KindOf(err) != Invalid {
		t.Fatalf("domain got the server's password: %v", err)
	}

	// Testing: with the saved password, and with a wrong one.
	if res, err := w.svc.TestMailDomainRelay(ctx, bob, "bobsite.example.com", same); err != nil || !res.OK {
		t.Fatalf("test: %+v %v", res, err)
	}
	if res, err := w.svc.TestMailDomainRelay(ctx, bob, "bobsite.example.com", RelayInput{Host: "smtp.provider.example", Port: 465, Username: "bob", Password: strPtr("nope")}); err != nil || res.OK {
		t.Fatalf("test with a wrong password: %+v %v", res, err)
	}

	// Who may: not another domain's admin, not a token, not nobody.
	if _, err := w.svc.SetMailDomainRelay(ctx, bob, "rootsite.example.com", in); KindOf(err) != NotFound {
		t.Fatalf("other's domain: %v", err)
	}
	if _, err := w.svc.TestMailDomainRelay(ctx, bob, "rootsite.example.com", in); KindOf(err) != NotFound {
		t.Fatalf("test for other's domain: %v", err)
	}
	tok := Actor{UserID: admin.UserID, Name: admin.Name, Admin: true, Via: ViaToken, tokenName: "w"}
	reader := Actor{UserID: admin.UserID, Name: admin.Name, Admin: true, Via: ViaToken, ReadOnly: true}
	oauth := Actor{UserID: admin.UserID, Name: admin.Name, Admin: true, Via: ViaOAuth}
	for _, a := range []Actor{tok, reader, oauth} {
		if _, err := w.svc.SetMailDomainRelay(ctx, a, "bobsite.example.com", in); KindOf(err) != Forbidden {
			t.Fatalf("%v sets a relay: %v", a.Via, err)
		}
		if _, err := w.svc.TestMailDomainRelay(ctx, a, "bobsite.example.com", in); KindOf(err) != Forbidden {
			t.Fatalf("%v tests a relay: %v", a.Via, err)
		}
	}
	if d, err := w.svc.MailDomainOf(ctx, reader, "bobsite.example.com"); err != nil || d.Relay == nil || d.Relay.Host != "smtp.provider.example" {
		t.Fatalf("reader sees: %+v %v", d.Relay, err)
	}
	if _, err := w.svc.SetMailDomainRelay(ctx, nobody, "bobsite.example.com", in); KindOf(err) != Unauthenticated {
		t.Fatalf("nobody: %v", err)
	}

	// Bad input.
	for _, bad := range []RelayInput{
		{Host: "not a host", Port: 465},
		{Host: "smtp.provider.example", Port: 70000},
		{Host: "smtp.provider.example", Port: 465, Username: "u", Password: strPtr("pw\r\nRCPT TO:<x@y>")},
	} {
		if _, err := w.svc.SetMailDomainRelay(ctx, bob, "bobsite.example.com", bad); KindOf(err) != Invalid {
			t.Fatalf("%+v: %v", bad, err)
		}
	}

	// Removed: the domain's mail goes out like the others' again.
	d, err = w.svc.SetMailDomainRelay(ctx, bob, "bobsite.example.com", RelayInput{})
	if err != nil || d.Relay != nil || w.pushedDomain(t, "bobsite.example.com").Relay != nil {
		t.Fatalf("removed: %+v %v", d.Relay, err)
	}
	if a := w.activity(t, "mail.domain.relay"); len(a) != 3 || a[0].Detail != "removed" && a[len(a)-1].Detail != "removed" {
		t.Fatalf("activity: %+v", a)
	}
}

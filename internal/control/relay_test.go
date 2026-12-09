package control

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// CheckRelay makes fakeMail a RelayChecker: the relay works with the
// password "relay-pw".
func (f *fakeMail) CheckRelay(_ context.Context, r config.Relay) (config.RelayCheck, error) {
	f.mu.Lock()
	f.relayChecks = append(f.relayChecks, r)
	err := f.relayErr
	f.mu.Unlock()
	if err != nil {
		return config.RelayCheck{}, err
	}
	if r.Password != "relay-pw" {
		return config.RelayCheck{Error: "signing in: 535 wrong user name or password"}, nil
	}
	return config.RelayCheck{OK: true}, nil
}

func strPtr(s string) *string { return &s }

// TestMailRelaySettings: the relay is saved with its password sealed,
// never shown, pushed to the mail service, kept only for the same relay
// and user, removed with an empty host, and set and tested only by a
// person signed in with a password.
func TestMailRelaySettings(t *testing.T) {
	w := newMailWorld(t)
	ctx := context.Background()
	in := RelayInput{Host: "SMTP.Relay.example.", Port: 587, Username: "ownmail", Password: strPtr("relay-pw")}

	tok := Actor{UserID: admin.UserID, Name: admin.Name, Admin: true, Via: ViaToken, tokenName: "w"}
	if _, err := w.svc.UpdateSettings(ctx, tok, SettingsUpdate{MailRelay: &in}); KindOf(err) != Forbidden {
		t.Fatalf("token sets a relay: %v", err)
	}
	if _, err := w.svc.TestMailRelay(ctx, tok, in); KindOf(err) != Forbidden {
		t.Fatalf("token tests a relay: %v", err)
	}

	s, err := w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailRelay: &in})
	if err != nil {
		t.Fatal(err)
	}
	if r := s.MailRelay; r == nil || r.Host != "smtp.relay.example" || r.Port != 587 || r.Username != "ownmail" || !r.PasswordSet {
		t.Fatalf("view %+v", s.MailRelay)
	}
	raw, _ := json.Marshal(s)
	stored, _ := w.svc.store.Settings(ctx)
	if strings.Contains(string(raw), "relay-pw") || strings.Contains(stored[keyMailRelay], "relay-pw") {
		t.Fatalf("password shown or stored in the clear: %s / %s", raw, stored[keyMailRelay])
	}
	if cfg := w.mail.last(); cfg.Relay == nil || cfg.Relay.Host != "smtp.relay.example" || cfg.Relay.Password != "relay-pw" {
		t.Fatalf("pushed %+v", cfg.Relay)
	}

	// Without a password: kept for the same relay and user, refused for
	// another one.
	same := RelayInput{Host: "smtp.relay.example", Port: 465, Username: "ownmail"}
	if _, err := w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailRelay: &same}); err != nil {
		t.Fatalf("same relay: %v", err)
	}
	if cfg := w.mail.last(); cfg.Relay.Port != 465 || cfg.Relay.Password != "relay-pw" {
		t.Fatalf("pushed %+v", cfg.Relay)
	}
	for _, other := range []RelayInput{
		{Host: "evil.example", Port: 465, Username: "ownmail"},
		{Host: "smtp.relay.example", Port: 465, Username: "someone-else"},
	} {
		if _, err := w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailRelay: &other}); KindOf(err) != Invalid || !strings.Contains(err.Error(), "password") {
			t.Fatalf("saved password for %+v: %v", other, err)
		}
		if _, err := w.svc.TestMailRelay(ctx, admin, other); KindOf(err) != Invalid {
			t.Fatalf("test with the saved password for %+v: %v", other, err)
		}
	}

	// Testing: with the saved password, and with a wrong one given.
	res, err := w.svc.TestMailRelay(ctx, admin, same)
	if err != nil || !res.OK {
		t.Fatalf("test: %+v %v", res, err)
	}
	res, err = w.svc.TestMailRelay(ctx, admin, RelayInput{Host: "smtp.relay.example", Port: 465, Username: "ownmail", Password: strPtr("nope")})
	if err != nil || res.OK || !strings.Contains(res.Error, "sign") {
		t.Fatalf("test with a wrong password: %+v %v", res, err)
	}

	// Bad input.
	for _, bad := range []RelayInput{
		{Host: "not a host", Port: 465},
		{Host: "smtp.relay.example", Port: 70000},
		{Host: "smtp.relay.example", Port: 465, Username: "u", Password: strPtr("pw\r\nRCPT TO:<x@y>")},
	} {
		if _, err := w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailRelay: &bad}); KindOf(err) != Invalid {
			t.Fatalf("%+v: %v", bad, err)
		}
	}

	// Removed: mail goes directly again.
	s, err = w.svc.UpdateSettings(ctx, admin, SettingsUpdate{MailRelay: &RelayInput{}})
	if err != nil || s.MailRelay != nil || w.mail.last().Relay != nil {
		t.Fatalf("removed: %+v %v", s.MailRelay, err)
	}
}

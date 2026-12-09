package smtpd

import (
	"context"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// Tagged addresses (#178) at RCPT: "alice+news@" reaches alice and her
// filters see the tag; a group's sender policy holds for every tag; a
// domain that turned tags off refuses them.
func TestPlusAddressing(t *testing.T) {
	t.Parallel()
	cfg := bigConfig(t)
	cfg.Aliases = append(cfg.Aliases,
		config.Alias{Address: "staff@example.org", Targets: []string{"alice@example.org"}, SenderPolicy: config.SenderMembers})
	e := start(t, cfg)
	ctx := context.Background()
	e.store.EnsureMailbox(ctx, idAlice)
	if err := e.store.CreateFolder(ctx, idAlice, "News"); err != nil {
		t.Fatal(err)
	}
	setScript(t, e, idAlice, `require ["fileinto", "envelope", "subaddress"];
if envelope :detail :is "to" "news" { fileinto "News"; }`)
	sendIt := goodSender(t, e)
	if err := sendIt([]string{"Alice+News@example.org"}, goodMsg); err != nil {
		t.Fatal(err)
	}
	if got := folder(t, e, idAlice, "News"); len(got) != 1 || !strings.HasPrefix(got[0], "Return-Path: <a@sender.test>\r\n") {
		t.Fatalf("News: %q", got)
	}
	if err := sendIt([]string{"alice+other@example.org"}, goodMsg); err != nil {
		t.Fatal(err)
	}
	if got := inbox(t, e, idAlice); len(got) != 1 {
		t.Fatalf("INBOX: %d", len(got))
	}

	c := dial(t, e.addr, false)
	if err := c.Mail("someone@sender.test", nil); err != nil {
		t.Fatal(err)
	}
	for rcpt, want := range map[string]int{"staff+x@example.org": 550, "nobody+x@example.org": 550} {
		if err := c.Rcpt(rcpt, nil); code(err) != want {
			t.Errorf("%s: %v, want %d", rcpt, err, want)
		}
	}
	c.Reset()

	cfg2 := bigConfig(t)
	for i := range cfg2.Domains {
		cfg2.Domains[i].NoPlusAddressing = true
	}
	off := start(t, cfg2)
	c = dial(t, off.addr, false)
	if err := c.Mail("someone@sender.test", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Rcpt("alice+news@example.org", nil); code(err) != 550 {
		t.Errorf("tags off: %v", err)
	}
	if err := c.Rcpt("alice@example.org", nil); err != nil {
		t.Errorf("exact with tags off: %v", err)
	}
}

package smtpd

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// A moderated group (#154) takes what its sender policy would refuse, and
// keeps it for its moderators instead of delivering it; a member who is
// who they claim goes through as before. Letting a held message through
// delivers it to the group as it is then; doing it twice does nothing.
// Junk is never held, and a sender cannot fill the queue.
func TestModeratedGroup(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	cfg.Aliases = append(cfg.Aliases,
		config.Alias{Address: "staff@example.org", Targets: []string{"alice@example.org"}, SenderPolicy: config.SenderMembers,
			Moderators: []string{"bob@example.org"}},
	)
	var mu sync.Mutex
	var told []storage.Held
	e := start(t, cfg, func(o *Options) {
		o.Held = func(h storage.Held) { mu.Lock(); told = append(told, h); mu.Unlock() }
	})
	e.res.TXT["example.org"] = []string{"v=spf1 ip4:192.0.2.0/24 -all"}
	ctx := context.Background()

	// From outside: accepted, but held, not delivered.
	e.from("203.0.113.5")
	c := dial(t, e.addr, false)
	if err := send(c, "someone@sender.test", []string{"staff@example.org"}, "From: someone@sender.test\r\nSubject: Offer\r\n\r\nHello.\r\n"); err != nil {
		t.Fatalf("outside sender: %v", err)
	}
	if n := len(inbox(t, e, idAlice)); n != 0 {
		t.Fatalf("delivered while held: %d", n)
	}
	held, err := e.store.HeldMessages(ctx, []string{"staff@example.org"})
	if err != nil || len(held) != 1 || held[0].Subject != "Offer" || held[0].Sender != "someone@sender.test" {
		t.Fatalf("held: %+v %v", held, err)
	}
	mu.Lock()
	if len(told) != 1 || told[0].ID != held[0].ID {
		t.Fatalf("moderators told: %+v", told)
	}
	mu.Unlock()

	// A member with an SPF pass: straight through.
	e.from("192.0.2.20")
	c = dial(t, e.addr, false)
	if err := send(c, "alice@example.org", []string{"staff@example.org"}, "From: alice@example.org\r\nSubject: inside\r\n\r\nHi.\r\n"); err != nil {
		t.Fatalf("member: %v", err)
	}
	if n := len(inbox(t, e, idAlice)); n != 1 {
		t.Fatalf("member's message: %d", n)
	}

	// Let the held one through: delivered once.
	if err := e.srv.ReleaseHeld(ctx, held[0].ID); err != nil {
		t.Fatal(err)
	}
	in := inbox(t, e, idAlice)
	if len(in) != 2 || !strings.Contains(strings.Join(in, "\n"), "Subject: Offer") {
		t.Fatalf("after letting through: %d", len(in))
	}
	if err := e.srv.ReleaseHeld(ctx, held[0].ID); err != storage.ErrNotHeld {
		t.Fatalf("twice: %v", err)
	}

	// One sender may not fill the queue: beyond MaxHeldPerSender nothing
	// more waits, and the sender still sees no difference.
	e.from("203.0.113.5")
	c = dial(t, e.addr, false)
	for i := range storage.MaxHeldPerSender + 2 {
		if err := send(c, "flood@sender.test", []string{"staff@example.org"}, "From: flood@sender.test\r\nSubject: again\r\n\r\nHello.\r\n"); err != nil {
			t.Fatalf("flood %d: %v", i, err)
		}
	}
	if held, _ := e.store.HeldMessages(ctx, []string{"staff@example.org"}); len(held) != storage.MaxHeldPerSender {
		t.Fatalf("flood held: %d", len(held))
	}
}

// Without moderators that count (one that is no mailbox here),
// the group refuses as before.
func TestModeratorOutsideOrganisation(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	cfg.Aliases = append(cfg.Aliases,
		config.Alias{Address: "staff@example.org", Targets: []string{"alice@example.org"}, SenderPolicy: config.SenderMembers,
			Moderators: []string{"nobody@example.org"}},
	)
	e := start(t, cfg)
	e.from("203.0.113.5")
	c := dial(t, e.addr, false)
	if err := c.Mail("someone@sender.test", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Rcpt("staff@example.org", nil); code(err) != 550 {
		t.Fatalf("not moderated: %v", err)
	}
}

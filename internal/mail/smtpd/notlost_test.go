package smtpd

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/deliver"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// enhanced is the enhanced status code of an SMTP answer.
func enhanced(err error) smtp.EnhancedCode {
	var se *smtp.SMTPError
	if errors.As(err, &se) {
		return se.EnhancedCode
	}
	return smtp.EnhancedCode{}
}

// Junk that no mailbox here would keep (#175 case 2) is refused before
// 250 instead of being accepted and lost: junk is never forwarded and
// never put before moderators. With a mailbox it goes to Junk as before.
func TestJunkKeptNowhere(t *testing.T) {
	t.Parallel()
	cfg := fwdConfig(t)
	cfg.Aliases = append(cfg.Aliases,
		config.Alias{Address: "staff@example.org", Targets: []string{"alice@example.org"}, SenderPolicy: config.SenderMembers,
			Moderators: []string{"bob@example.org"}},
	)
	noDate := strings.Replace(goodMsg, "Date: Mon, 23 Nov 2026 10:00:00 +0000\r\n", "", 1)
	for _, tc := range []struct {
		name  string
		to    []string
		code  int
		junkN int // copies in alice's Junk
	}{
		{"forward only", []string{"out@example.org"}, 550, 0},
		{"moderated group only", []string{"staff@example.org"}, 550, 0},
		{"moderated group and forward", []string{"staff@example.org", "out@example.org"}, 550, 0},
		{"with a mailbox", []string{"out@example.org", "alice@example.org"}, 0, 1},
		{"alias with a mailbox", []string{"team@example.org"}, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := start(t, cfg)
			senderDNS(t, e, "")
			e.from("198.51.100.7") // no PTR, SPF fail, no Date: 5 points
			c := dial(t, e.addr, false)
			err := send(c, "a@sender.test", tc.to, noDate)
			if got := code(err); got != tc.code {
				t.Fatalf("answer %d: %v", got, err)
			}
			if tc.code == 550 && enhanced(err) != (smtp.EnhancedCode{5, 7, 1}) {
				t.Fatalf("enhanced code: %v", err)
			}
			if n := len(folder(t, e, idAlice, "Junk")); n != tc.junkN {
				t.Fatalf("junk copies: %d", n)
			}
			e.q.Flush()
			if got := e.sink.Messages(); len(got) != 0 {
				t.Fatalf("junk forwarded: %+v", got)
			}
			if held, _ := e.store.HeldMessages(context.Background(), []string{"staff@example.org"}); len(held) != 0 {
				t.Fatalf("junk held: %d", len(held))
			}
		})
	}
}

// A moderator letting a message through into a mailbox without room
// (#175 case 3) is told, and the message keeps waiting; once there is
// room it goes through.
func TestReleaseHeldMailboxFull(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	cfg.Aliases = append(cfg.Aliases,
		config.Alias{Address: "staff@example.org", Targets: []string{"alice@example.org", "bob@example.org"}, SenderPolicy: config.SenderMembers,
			Moderators: []string{"alice@example.org"}},
	)
	e := start(t, cfg)
	ctx := context.Background()
	e.from("203.0.113.5")
	c := dial(t, e.addr, false)
	if err := send(c, "someone@sender.test", []string{"staff@example.org"}, "From: someone@sender.test\r\nSubject: Offer\r\n\r\nHello.\r\n"); err != nil {
		t.Fatal(err)
	}
	held, err := e.store.HeldMessages(ctx, []string{"staff@example.org"})
	if err != nil || len(held) != 1 {
		t.Fatalf("held: %+v %v", held, err)
	}
	// bob (quota 6000) fills up while it waits.
	if _, err := e.store.Append(ctx, idBob, storage.Inbox, strings.NewReader(strings.Repeat("x", 5990)), storage.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := e.srv.ReleaseHeld(ctx, held[0].ID); !errors.Is(err, ErrHeldMailboxFull) {
		t.Fatalf("into a full mailbox: %v", err)
	}
	if n := len(inbox(t, e, idAlice)); n != 0 {
		t.Fatalf("alice got it while bob could not: %d", n)
	}
	if still, _ := e.store.HeldMessages(ctx, []string{"staff@example.org"}); len(still) != 1 {
		t.Fatalf("no longer waits: %d", len(still))
	}
	// More room: it goes through to both, once.
	cfg2 := testConfig(t)
	cfg2.Aliases = cfg.Aliases
	for i := range cfg2.Mailboxes {
		if cfg2.Mailboxes[i].StorageID == idBob {
			cfg2.Mailboxes[i].QuotaBytes = 100000
		}
	}
	e.dir.Store(directory.New(cfg2))
	if err := e.srv.ReleaseHeld(ctx, held[0].ID); err != nil {
		t.Fatal(err)
	}
	if len(inbox(t, e, idAlice)) != 1 || len(inbox(t, e, idBob)) != 2 {
		t.Fatalf("after room: alice %d, bob %d", len(inbox(t, e, idAlice)), len(inbox(t, e, idBob)))
	}
	if err := e.srv.ReleaseHeld(ctx, held[0].ID); err != storage.ErrNotHeld {
		t.Fatalf("twice: %v", err)
	}
}

// A message with more than 100 Received fields is refused as looping
// (#179 item 1, RFC 5321 6.3).
func TestTooManyHops(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		hops int
		code int
	}{
		{"at the limit", maxReceived, 0},
		{"above the limit", maxReceived + 1, 554},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := start(t, bigConfig(t))
			c := dial(t, e.addr, false)
			msg := strings.Repeat("Received: from a.test by b.test; Mon, 23 Nov 2026 10:00:00 +0000\r\n", tc.hops) + body
			err := send(c, "x@sender.test", []string{"out@example.org"}, msg)
			if got := code(err); got != tc.code {
				t.Fatalf("answer %d: %v", got, err)
			}
			if tc.code != 0 && enhanced(err) != (smtp.EnhancedCode{5, 4, 6}) {
				t.Fatalf("enhanced code: %v", err)
			}
			e.q.Flush()
			if n := len(e.sink.Messages()); (n == 1) != (tc.code == 0) {
				t.Fatalf("forwarded: %d", n)
			}
		})
	}
}

// Forwarding addresses mark what they forward (#179 item 1) and never
// forward a message that carries their mark, nor one this server's
// forwarding marked too often: the copy coming back from an address that
// forwards here again is refused when it would go nowhere else, and only
// stored where a mailbox gets it.
func TestAliasForwardLoop(t *testing.T) {
	t.Parallel()
	e := start(t, fwdConfig(t))
	senderDNS(t, e, "")
	e.from("192.0.2.10")
	c := dial(t, e.addr, false)
	if err := send(c, "a@sender.test", []string{"out@example.org"}, goodMsg); err != nil {
		t.Fatal(err)
	}
	e.q.Flush()
	got := e.sink.Messages()
	if len(got) != 1 {
		t.Fatalf("forwarded: %d", len(got))
	}
	mark := string(deliver.ForwardHeader("mail.example.net", "out@example.org", "out@example.org"))
	if !strings.Contains(string(got[0].Data), mark) {
		t.Fatalf("no loop mark in %q", got[0].Data)
	}
	back := string(got[0].Data)
	manyMarks := strings.Repeat(deliver.LoopHeader+": 0123456789abcdef0123\r\n", 5) + goodMsg
	team := string(deliver.ForwardHeader("mail.example.net", "team@example.org", "team@example.org")) + goodMsg
	for _, tc := range []struct {
		name   string
		to     string
		msg    string
		code   int
		stored int // copies alice gets
	}{
		{"own mark back to a forward-only address", "out@example.org", back, 554, 0},
		{"too many marks", "out@example.org", manyMarks, 554, 0},
		{"own mark back to an alias with mailboxes", "team@example.org", team, 0, 1},
		{"another alias's mark", "team@example.org", back, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := len(inbox(t, e, idAlice))
			sent := len(e.sink.Messages())
			c.Reset()
			err := send(c, "a@sender.test", []string{tc.to}, tc.msg)
			if got := code(err); got != tc.code {
				t.Fatalf("answer %d: %v", got, err)
			}
			if tc.code != 0 && enhanced(err) != (smtp.EnhancedCode{5, 4, 6}) {
				t.Fatalf("enhanced code: %v", err)
			}
			if n := len(inbox(t, e, idAlice)) - before; n != tc.stored {
				t.Fatalf("alice got %d", n)
			}
			e.q.Flush()
			wantSent := sent
			if tc.name == "another alias's mark" {
				wantSent++ // team@ never forwarded it: it goes out
			}
			if n := len(e.sink.Messages()); n != wantSent {
				t.Fatalf("sent %d, want %d", n, wantSent)
			}
		})
	}
	ev, _ := e.store.Events(context.Background(), 0)
	found := false
	for _, x := range ev {
		found = found || (x.Kind == config.EventNotForwarded && x.Address == "team@example.org" && strings.Contains(x.Detail, "loop"))
	}
	if !found {
		t.Fatalf("no event for the stopped forward: %+v", ev)
	}
}

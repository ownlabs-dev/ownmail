package account

import (
	"context"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// A moderator sees the mail waiting for their group, reads it, lets one
// through (it reaches the group's members) and discards another; someone
// who moderates nothing sees none and cannot decide; deciding twice says
// it no longer waits.
func TestModeration(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.cfg.Aliases = []config.Alias{{Address: "staff@example.org", Targets: []string{"bob@example.org"}, SenderPolicy: config.SenderMembers,
		Moderators: []string{address}}}
	if err := e.srv.Load(ctx, e.cfg); err != nil {
		t.Fatal(err)
	}
	st := e.srv.Store()
	hold := func(subject string) storage.Held {
		t.Helper()
		h, err := st.Hold(ctx, "staff@example.org", "x@outside.test", `{"envelope_from":"x@outside.test"}`,
			strings.NewReader("From: X <x@outside.test>\r\nSubject: "+subject+"\r\n\r\nPlease buy.\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	one, two := hold("First"), hold("Second")

	cookie := e.signIn(address, password)
	want(t, e.do(req{method: "GET", path: "/account/api/me", cookie: cookie}), 200, `"moderates":["staff@example.org"]`)
	want(t, e.do(req{method: "GET", path: "/account/api/moderation", cookie: cookie}), 200, `"subject":"First"`)
	want(t, e.do(req{method: "GET", path: "/account/api/moderation/" + one.ID, cookie: cookie}), 200, `Please buy.`)

	bob := e.signIn("bob@example.org", "bob-password-1")
	want(t, e.do(req{method: "GET", path: "/account/api/moderation", cookie: bob}), 200, `"messages":[]`)
	want(t, e.do(req{method: "POST", path: "/account/api/moderation/" + one.ID + "/release", cookie: bob}), 404, "held_gone")

	want(t, e.do(req{method: "POST", path: "/account/api/moderation/" + one.ID + "/release", cookie: cookie}), 204, "")
	_, msgs, err := st.Select(ctx, mailtest.ID('b'), storage.Inbox)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("bob's inbox: %d %v", len(msgs), err)
	}
	want(t, e.do(req{method: "POST", path: "/account/api/moderation/" + one.ID + "/release", cookie: cookie}), 404, "held_gone")
	want(t, e.do(req{method: "DELETE", path: "/account/api/moderation/" + two.ID, cookie: cookie}), 204, "")
	if left, _ := st.HeldMessages(ctx, []string{"staff@example.org"}); len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
}

// Letting a message through into a mailbox without room (#175) tells the
// moderator so, and the message keeps waiting.
func TestModerationMailboxFull(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.cfg.Aliases = []config.Alias{{Address: "staff@example.org", Targets: []string{"bob@example.org"}, SenderPolicy: config.SenderMembers,
		Moderators: []string{address}}}
	for i := range e.cfg.Mailboxes {
		if e.cfg.Mailboxes[i].Address == "bob@example.org" {
			e.cfg.Mailboxes[i].QuotaBytes = 10
		}
	}
	if err := e.srv.Load(ctx, e.cfg); err != nil {
		t.Fatal(err)
	}
	st := e.srv.Store()
	h, err := st.Hold(ctx, "staff@example.org", "x@outside.test", `{"envelope_from":"x@outside.test"}`,
		strings.NewReader("From: X <x@outside.test>\r\nSubject: Big\r\n\r\nPlease buy.\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	cookie := e.signIn(address, password)
	want(t, e.do(req{method: "POST", path: "/account/api/moderation/" + h.ID + "/release", cookie: cookie}), 409, "held_mailbox_full")
	want(t, e.do(req{method: "GET", path: "/account/api/moderation", cookie: cookie}), 200, `"subject":"Big"`)
	if _, msgs, _ := st.Select(ctx, mailtest.ID('b'), storage.Inbox); len(msgs) != 0 {
		t.Fatalf("stored anyway: %d", len(msgs))
	}
}

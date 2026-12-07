package account

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
)

// A calendar shared with a forwarding address (#155): everyone it delivers
// to gets it, also through a group inside it; a person's own share and the
// group's add up; members cannot remove it; it follows the members.
func TestGroupCollectionShares(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	cfg := *e.cfg
	cfg.Mailboxes = append(cfg.Mailboxes,
		config.Mailbox{StorageID: mailtest.ID('c'), Address: "carl@example.org", PasswordHash: mailtest.CheapHash("carl-password-1")})
	cfg.Aliases = []config.Alias{
		{Address: "team@example.org", Targets: []string{"bob@example.org", "inner@example.org"}},
		{Address: "inner@example.org", Targets: []string{"carl@example.org"}},
	}
	if err := e.srv.Load(ctx, &cfg); err != nil {
		t.Fatal(err)
	}
	cookie := e.signIn(address, password)
	const path = "/account/api/collections/calendar/calendar/shares"
	want(t, e.do(req{method: "GET", path: "/account/api/collections", cookie: cookie}), 200, "")
	want(t, e.do(req{method: "PUT", path: path, cookie: cookie,
		body: `{"shares":[{"address":"team@example.org","access":"read"},{"address":"bob@example.org","access":"read-write"}]}`}),
		200, `"groups":[{"address":"team@example.org","access":"read","active":true}]`)

	received := func(user, pw string) []receivedView {
		t.Helper()
		rec := e.do(req{method: "GET", path: "/account/api/collections/received", cookie: e.signIn(user, pw)})
		var got struct {
			Received []receivedView `json:"received"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s %v", rec.Body, err)
		}
		return got.Received
	}
	if r := received("carl@example.org", "carl-password-1"); len(r) != 1 || r[0].Access != "read" || !r[0].FromGroup {
		t.Fatalf("carl (through inner@): %+v", r)
	}
	b := received("bob@example.org", "bob-password-1")
	if len(b) != 1 || b[0].Access != "read-write" || !b[0].FromGroup {
		t.Fatalf("bob (own read-write and group read): %+v", b)
	}
	bob := e.signIn("bob@example.org", "bob-password-1")
	want(t, e.do(req{method: "DELETE", path: "/account/api/collections/received/" + b[0].ID, cookie: bob}), 409, "share_from_group")
	// The owner's list shows bob's own share, not the members.
	want(t, e.do(req{method: "GET", path: path, cookie: cookie}), 200,
		`{"shares":[{"address":"bob@example.org","display_name":"","access":"read-write","active":true}],"groups":[{"address":"team@example.org","access":"read","active":true}]}`)

	// Bob's own share goes: the group's read stays.
	want(t, e.do(req{method: "PUT", path: path, cookie: cookie, body: `{"shares":[{"address":"team@example.org","access":"read"}]}`}), 200, `"shares":[]`)
	if b := received("bob@example.org", "bob-password-1"); len(b) != 1 || b[0].Access != "read" {
		t.Fatalf("bob after his own share went: %+v", b)
	}
	// Carl leaves the group: his share goes.
	cfg.Aliases[1].Targets = []string{"bob@example.org"}
	if err := e.srv.Load(ctx, &cfg); err != nil {
		t.Fatal(err)
	}
	if r := received("carl@example.org", "carl-password-1"); len(r) != 0 {
		t.Fatalf("carl after leaving: %+v", r)
	}
	// The group share goes: so does bob's.
	want(t, e.do(req{method: "PUT", path: path, cookie: cookie, body: `{"shares":[]}`}), 200, `"groups":[]`)
	if b := received("bob@example.org", "bob-password-1"); len(b) != 0 {
		t.Fatalf("bob after the group share went: %+v", b)
	}
}

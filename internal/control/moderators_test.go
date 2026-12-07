package control

import (
	"context"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// Moderators of a group: personal mailboxes of the organisation in a
// domain the admin manages, kept and pushed with a policy that refuses
// someone, dropped with "anyone"; anything else answers like an address
// nobody has.
func TestAliasModerators(t *testing.T) {
	ctx := context.Background()
	w := newDomWorld(t)
	pushed := func() []string {
		t.Helper()
		for _, a := range w.mail.last().Aliases {
			if a.Address == "sales@"+domOne {
				return a.Moderators
			}
		}
		t.Fatal("sales@ not pushed")
		return nil
	}
	set := func(policy string, mods ...string) (MailAlias, error) {
		return w.svc.UpdateMailAlias(ctx, w.dom, w.bobAlias, "sales", []string{"info@" + domOne},
			AliasGroup{SenderPolicy: policy, Moderators: mods})
	}
	a, err := set(config.SenderMembers, " Info@BobSite.example.com ", "info@"+domOne)
	if err != nil || len(a.Moderators) != 1 || a.Moderators[0] != "info@"+domOne {
		t.Fatalf("set: %+v %v", a, err)
	}
	if m := pushed(); len(m) != 1 || m[0] != "info@"+domOne {
		t.Fatalf("pushed: %v", m)
	}
	for name, mod := range map[string]string{"shared": "team@" + domOne, "other domain": "root@" + domOther, "nobody": "nobody@" + domOne, "invalid": "not an address"} {
		if _, err := set(config.SenderMembers, mod); KindOf(err) != Invalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	if a, err = set(config.SenderAnyone, "info@"+domOne); err != nil || len(a.Moderators) != 0 || len(pushed()) != 0 {
		t.Fatalf("anyone: %+v %v", a, err)
	}
}

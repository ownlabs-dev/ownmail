package control

import (
	"context"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// Giving a group access to a shared mailbox: the group is named by its
// address like a person, shown on the mailbox, pushed with its address,
// recorded, changed and taken away; a group of another organisation or a
// domain the admin doesn't manage answers like an unknown person, and
// making the mailbox personal drops the group's access.
func TestMailboxGroupGrants(t *testing.T) {
	ctx := context.Background()
	w := newDomWorld(t)
	pushed := func() []config.GroupGrant {
		t.Helper()
		for _, m := range w.mail.last().Mailboxes {
			if m.Address == "team@"+domOne {
				return m.GroupGrants
			}
		}
		t.Fatal("team@ not pushed")
		return nil
	}

	v, err := w.svc.SetMailboxGrant(ctx, w.dom, w.bobShared, " Sales@BobSite.example.com ", []string{"read", "send-as"})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.SharedWithGroups) != 1 || v.SharedWithGroups[0].Address != "sales@"+domOne || v.SharedWithGroups[0].GroupID != w.bobAlias ||
		!v.SharedWithGroups[0].Active || len(v.SharedWith) != 0 {
		t.Fatalf("view: %+v", v)
	}
	if g := pushed(); len(g) != 1 || g[0].Group != "sales@"+domOne || len(g[0].Rights) != 2 {
		t.Fatalf("pushed: %+v", g)
	}
	if a := w.activity(t, "mail.mailbox.grant"); len(a) != 1 || a[0].Detail != "sales@"+domOne+": read, send-as" {
		t.Fatalf("activity: %+v", a)
	}
	if v, err = w.svc.SetMailboxGrant(ctx, w.dom, w.bobShared, "sales@"+domOne, []string{"write"}); err != nil ||
		len(v.SharedWithGroups) != 1 || len(v.SharedWithGroups[0].Rights) != 2 {
		t.Fatalf("change: %+v %v", v.SharedWithGroups, err)
	}
	if a := w.activity(t, "mail.mailbox.grant-change"); len(a) != 1 {
		t.Fatalf("change not recorded: %+v", a)
	}

	// team@rootsite is a group in a domain the admin does not manage.
	if _, err := w.svc.SetMailboxGrant(ctx, w.dom, w.bobShared, "team@"+domOther, []string{"read"}); KindOf(err) != Invalid {
		t.Fatalf("other domain's group: %v", err)
	}

	if v, err = w.svc.RemoveMailboxGrant(ctx, w.dom, w.bobShared, w.bobAlias); err != nil || len(v.SharedWithGroups) != 0 || len(pushed()) != 0 {
		t.Fatalf("remove: %+v %v", v, err)
	}
	if a := w.activity(t, "mail.mailbox.grant-remove"); len(a) != 1 || a[0].Detail != "sales@"+domOne {
		t.Fatalf("remove activity: %+v", a)
	}
	if _, err := w.svc.RemoveMailboxGrant(ctx, w.dom, w.bobShared, w.bobAlias); KindOf(err) != NotFound {
		t.Fatalf("remove twice: %v", err)
	}

	// Made personal: the group's access goes.
	if _, err := w.svc.SetMailboxGrant(ctx, w.dom, w.bobShared, "sales@"+domOne, []string{"read"}); err != nil {
		t.Fatal(err)
	}
	if v, err = w.svc.SetMailboxKind(ctx, w.dom, w.bobShared, config.KindPersonal, newPassword()); err != nil || len(v.SharedWithGroups) != 0 {
		t.Fatalf("made personal: %+v %v", v.SharedWithGroups, err)
	}
	if g, _ := w.svc.store.MailboxGroupGrants(ctx, w.bobShared); len(g) != 0 {
		t.Fatalf("left in the store: %+v", g)
	}
}

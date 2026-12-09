package control

import (
	"context"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// Filtered mail shows other people's subjects: only with a password
// session, only for domains the admin manages.
func TestFilteredMailAccess(t *testing.T) {
	ctx := context.Background()
	w := newDomWorld(t)
	if _, err := w.svc.FilteredMail(ctx, w.domToken, domOne, "", ""); KindOf(err) != Forbidden {
		t.Errorf("access token: %v", err)
	}
	if _, err := w.svc.FilteredMail(ctx, w.dom, domOther, "", ""); KindOf(err) != NotFound {
		t.Errorf("other domain: %v", err)
	}
	if _, err := w.svc.MoveFilteredToInbox(ctx, w.domReader, domOne, "x"); KindOf(err) != Forbidden {
		t.Errorf("read token moves: %v", err)
	}
	if err := w.svc.ForgetMailboxLearned(ctx, w.domReader, w.bobBox); KindOf(err) != Forbidden {
		t.Errorf("read token forgets: %v", err)
	}
	// The test mail service keeps no record: the session gets that far.
	if _, err := w.svc.FilteredMail(ctx, w.dom, domOne, "", ""); KindOf(err) != Conflict {
		t.Errorf("session: %v", err)
	}
}

// fakeFiltered is a mail service that keeps a record of filtered mail with
// one held message per domain.
type fakeFiltered struct {
	*fakeMail
	release error
	calls   []string
}

func (f *fakeFiltered) held(domain, id string) config.FilteredEntry {
	return config.FilteredEntry{ID: id, Domain: domain, Recipient: "bob@" + domain, Sender: "x@sender.test",
		Outcome: config.FilteredHeld, Releasable: true}
}

func (f *fakeFiltered) SearchFiltered(_ context.Context, domain, _, _ string) (config.FilteredResult, error) {
	f.calls = append(f.calls, "search "+domain)
	return config.FilteredResult{Entries: []config.FilteredEntry{f.held(domain, "h1")}}, nil
}

func (f *fakeFiltered) MoveFilteredToInbox(context.Context, string, string) (config.FilteredEntry, error) {
	return config.FilteredEntry{}, &config.Error{Status: 409}
}

func (f *fakeFiltered) ReleaseFiltered(_ context.Context, domain, id string) (config.FilteredEntry, error) {
	f.calls = append(f.calls, "release "+domain+" "+id)
	if f.release != nil {
		return config.FilteredEntry{}, f.release
	}
	e := f.held(domain, id)
	e.Releasable = false
	return e, nil
}

func (f *fakeFiltered) DeleteFiltered(_ context.Context, domain, id string) (config.FilteredEntry, error) {
	f.calls = append(f.calls, "delete "+domain+" "+id)
	return f.held(domain, id), nil
}

func (f *fakeFiltered) Learned(context.Context, string) (config.LearnedCounts, error) {
	return config.LearnedCounts{}, nil
}

func (f *fakeFiltered) ForgetLearned(context.Context, string) error { return nil }

// Mail held in the quarantine (#180): listed with the record, released or
// deleted only by an admin of its domain with a password session, and
// both recorded.
func TestHeldMailAccess(t *testing.T) {
	ctx := context.Background()
	w := newDomWorld(t)
	fake := &fakeFiltered{fakeMail: w.mail}
	w.svc.mail = fake

	res, err := w.svc.FilteredMail(ctx, w.dom, domOne, "", "")
	if err != nil || len(res.Entries) != 1 || res.Entries[0].Outcome != config.FilteredHeld || !res.Entries[0].Releasable {
		t.Fatalf("list: %+v %v", res, err)
	}
	// Another domain's held mail is not there for a domain admin, neither
	// to list nor to release or delete.
	if _, err := w.svc.FilteredMail(ctx, w.dom, domOther, "", ""); KindOf(err) != NotFound {
		t.Errorf("other domain listed: %v", err)
	}
	if _, err := w.svc.ReleaseQuarantined(ctx, w.dom, domOther, "h1"); KindOf(err) != NotFound {
		t.Errorf("other domain released: %v", err)
	}
	if err := w.svc.DeleteQuarantined(ctx, w.dom, domOther, "h1"); KindOf(err) != NotFound {
		t.Errorf("other domain deleted: %v", err)
	}
	// Access tokens never release or delete, not even with write access.
	for _, tok := range []Actor{w.domToken, w.domReader} {
		if _, err := w.svc.ReleaseQuarantined(ctx, tok, domOne, "h1"); KindOf(err) != Forbidden {
			t.Errorf("token released: %v", err)
		}
		if err := w.svc.DeleteQuarantined(ctx, tok, domOne, "h1"); KindOf(err) != Forbidden {
			t.Errorf("token deleted: %v", err)
		}
	}
	if len(fake.calls) != 1 {
		t.Fatalf("the mail service was asked: %v", fake.calls)
	}

	e, err := w.svc.ReleaseQuarantined(ctx, w.dom, domOne, "h1")
	if err != nil || e.Releasable {
		t.Fatalf("release: %+v %v", e, err)
	}
	acts, _ := w.svc.store.Activities(ctx, 1)
	if len(acts) != 1 || acts[0].Action != "mail.filtered.released" || acts[0].Target != "bob@"+domOne {
		t.Fatalf("release not recorded: %+v", acts)
	}
	if err := w.svc.DeleteQuarantined(ctx, w.dom, domOne, "h2"); err != nil {
		t.Fatal(err)
	}
	acts, _ = w.svc.store.Activities(ctx, 1)
	if len(acts) != 1 || acts[0].Action != "mail.filtered.deleted" {
		t.Fatalf("delete not recorded: %+v", acts)
	}
	// A server admin reaches every domain.
	if _, err := w.svc.ReleaseQuarantined(ctx, admin, domOther, "h3"); err != nil {
		t.Fatalf("server admin: %v", err)
	}

	fake.release = &config.Error{Status: 409}
	if _, err := w.svc.ReleaseQuarantined(ctx, w.dom, domOne, "h1"); KindOf(err) != Conflict {
		t.Errorf("released twice: %v", err)
	}
	fake.release = &config.Error{Status: 507}
	if _, err := w.svc.ReleaseQuarantined(ctx, w.dom, domOne, "h1"); KindOf(err) != Conflict {
		t.Errorf("mailbox full: %v", err)
	}
}

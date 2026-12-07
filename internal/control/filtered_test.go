package control

import (
	"context"
	"testing"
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

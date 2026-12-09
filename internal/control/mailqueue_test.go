package control

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

func (f *fakeMail) Queue(_ context.Context, from []string) (config.QueueList, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Like the mail service: filtered by sender domain when asked.
	out := config.QueueList{Messages: []config.QueuedMessage{}}
	for _, m := range f.queue {
		if from == nil || slices.Contains(from, m.SenderDomain) {
			out.Messages = append(out.Messages, m)
		}
	}
	out.Total = len(out.Messages)
	return out, nil
}

func (f *fakeMail) QueuedMessage(_ context.Context, id string) (config.QueuedMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.queue {
		if m.ID == id {
			return m, nil
		}
	}
	return config.QueuedMessage{}, &config.Error{Status: http.StatusNotFound, Msg: "not waiting"}
}

func (f *fakeMail) RetryQueue(_ context.Context, r config.QueueRetry) (config.QueueRetried, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retries = append(f.retries, r)
	return config.QueueRetried{Messages: 1, Recipients: 1}, nil
}

func (f *fakeMail) RemoveQueued(_ context.Context, r config.QueueRemove) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.queueBusy {
		return &config.Error{Status: http.StatusConflict, Msg: "busy"}
	}
	f.removes = append(f.removes, r)
	return nil
}

func queuedFrom(id, senderDomain string) config.QueuedMessage {
	return config.QueuedMessage{ID: id, Sender: "x@" + senderDomain, SenderDomain: senderDomain,
		Recipients: []config.QueuedRecipient{{Address: "someone@remote.test", Domain: "remote.test", Attempts: 2, LastAnswer: "451 later"}}}
}

func ids(l config.QueueList) []string {
	var out []string
	for _, m := range l.Messages {
		out = append(out, m.ID)
	}
	return out
}

// The outgoing queue: admins of the whole server see every message,
// admins of some domains those sent from their domains (others answer
// "not found"); read-only tokens only look.
func TestMailQueueAccess(t *testing.T) {
	ctx := context.Background()
	w := newDomWorld(t)
	forwarded := queuedFrom("fwd", "")
	forwarded.Sender = "SRS0=x@mail.example"
	w.mail.queue = []config.QueuedMessage{queuedFrom("one", domOne), queuedFrom("two", domTwo), queuedFrom("other", domOther), forwarded}

	all, err := w.svc.MailQueueList(ctx, admin)
	if err != nil || !slices.Equal(ids(all), []string{"one", "two", "other", "fwd"}) || all.Total != 4 {
		t.Fatalf("admin: %v %v", ids(all), err)
	}
	for name, a := range map[string]Actor{"session": w.dom, "write token": w.domToken, "read token": w.domReader} {
		l, err := w.svc.MailQueueList(ctx, a)
		if err != nil || !slices.Equal(ids(l), []string{"one", "two"}) || l.Total != 2 {
			t.Errorf("%s: %v %v", name, ids(l), err)
		}
	}
	if _, err := w.svc.MailQueueList(ctx, Actor{}); KindOf(err) != Unauthenticated {
		t.Errorf("nobody: %v", err)
	}
	// An admin of no domain sees nothing, without asking the mail service.
	if l, err := w.svc.MailQueueList(ctx, Actor{UserID: "9", Name: "none@example.org", Via: ViaSession}); err != nil || len(l.Messages) != 0 {
		t.Errorf("no domains: %+v %v", l, err)
	}

	// Reading tokens never change it.
	if _, err := w.svc.RetryQueuedMessage(ctx, w.domReader, "one"); KindOf(err) != Forbidden {
		t.Errorf("read token retries: %v", err)
	}
	if _, err := w.svc.RetryQueueDomain(ctx, w.domReader, "remote.test"); KindOf(err) != Forbidden {
		t.Errorf("read token retries a domain: %v", err)
	}
	if err := w.svc.RemoveQueuedMessage(ctx, w.domReader, "one", false); KindOf(err) != Forbidden {
		t.Errorf("read token removes: %v", err)
	}
	if err := w.svc.RemoveQueuedMessage(ctx, System, "one", false); KindOf(err) != Forbidden {
		t.Errorf("system removes: %v", err)
	}

	// Messages of other domains and of none look missing.
	for _, id := range []string{"other", "fwd", "missing"} {
		if _, err := w.svc.RetryQueuedMessage(ctx, w.dom, id); KindOf(err) != NotFound {
			t.Errorf("retry %s: %v", id, err)
		}
		if err := w.svc.RemoveQueuedMessage(ctx, w.domToken, id, true); KindOf(err) != NotFound {
			t.Errorf("remove %s: %v", id, err)
		}
	}
	if len(w.mail.retries) != 0 || len(w.mail.removes) != 0 {
		t.Fatalf("asked the mail service: %+v %+v", w.mail.retries, w.mail.removes)
	}

	if _, err := w.svc.RetryQueuedMessage(ctx, w.dom, "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.RetryQueueDomain(ctx, w.domToken, " Remote.Test. "); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.RetryQueueDomain(ctx, admin, "remote.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.RetryQueueDomain(ctx, admin, "not a domain"); KindOf(err) != Invalid {
		t.Errorf("invalid domain: %v", err)
	}
	r := w.mail.retries
	if len(r) != 3 || r[0].ID != "one" || r[1].Domain != "remote.test" || r[1].AnySender ||
		!slices.Equal(r[1].SenderDomains, []string{domOne, domTwo}) || !r[2].AnySender || r[2].SenderDomains != nil {
		t.Fatalf("retries %+v", r)
	}

	if err := w.svc.RemoveQueuedMessage(ctx, w.dom, "two", true); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.RemoveQueuedMessage(ctx, admin, "fwd", false); err != nil {
		t.Fatal(err)
	}
	if rm := w.mail.removes; len(rm) != 2 || rm[0] != (config.QueueRemove{ID: "two", Bounce: true}) || rm[1] != (config.QueueRemove{ID: "fwd"}) {
		t.Fatalf("removes %+v", rm)
	}
	w.mail.queueBusy = true
	if err := w.svc.RemoveQueuedMessage(ctx, admin, "one", false); KindOf(err) != Conflict {
		t.Errorf("busy: %v", err)
	}
	acts, err := w.svc.Activities(ctx, admin, 50)
	if err != nil {
		t.Fatal(err)
	}
	var removed, retried int
	for _, a := range acts {
		switch a.Action {
		case "mail.queue.removed":
			removed++
		case "mail.queue.retried", "mail.queue.retried-domain":
			retried++
		}
	}
	if removed != 2 || retried != 3 {
		t.Fatalf("activity: %d removed, %d retried", removed, retried)
	}
}

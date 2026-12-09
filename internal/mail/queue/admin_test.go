package queue

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

func (e *env) list() []storage.QueuedMessage {
	e.t.Helper()
	l, err := e.q.List(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return l
}

// TestRetryNow: a message waiting for its next try is tried at once, only
// to the domain asked for.
func TestRetryNow(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.sink.SetRcpt(func(string) error {
		return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 7, 1}, Message: "try later"}
	})
	e.enqueue("alice@example.org", "bob@remote.test", "dave@implicit.test")
	e.q.Flush()
	l := e.list()
	if len(l) != 1 || len(l[0].Rcpts) != 2 || l[0].Rcpts[0].Attempts != 1 || !strings.Contains(l[0].Rcpts[0].LastError, "try later") {
		t.Fatalf("listed %+v", l)
	}
	id := l[0].ID
	e.q.Flush() // not due: nothing happens
	if e.list()[0].Rcpts[0].Attempts != 1 {
		t.Fatal("tried before it was due")
	}
	n, err := e.q.RetryNow(context.Background(), id, "remote.test")
	if err != nil || n != 1 {
		t.Fatalf("retry %d %v", n, err)
	}
	e.q.Flush()
	for _, r := range e.list()[0].Rcpts {
		want := 1
		if r.Domain == "remote.test" {
			want = 2
		}
		if r.Attempts != want {
			t.Errorf("%s: %d attempts, want %d", r.Address, r.Attempts, want)
		}
	}
	if n, err := e.q.RetryNow(context.Background(), id, ""); err != nil || n != 2 {
		t.Fatalf("retry all %d %v", n, err)
	}
	if _, err := e.q.RetryNow(context.Background(), "nope", ""); !errors.Is(err, storage.ErrNoMessage) {
		t.Fatalf("unknown: %v", err)
	}
}

// TestRetryNowDomainDown: trying again connects even when the domain's
// servers were remembered as unreachable.
func TestRetryNowDomainDown(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.sink.SetRcpt(func(string) error {
		return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 7, 1}, Message: "try later"}
	})
	e.enqueue("alice@example.org", "bob@remote.test")
	e.q.Flush()
	id := e.list()[0].ID
	e.q.setDomainDown("remote.test", true)
	if n, err := e.q.RetryNow(context.Background(), id, ""); err != nil || n != 1 {
		t.Fatalf("retry %d %v", n, err)
	}
	if _, down := e.q.domainDown("remote.test"); down {
		t.Fatal("domain still marked as unreachable")
	}
	e.q.Flush()
	if a := e.list()[0].Rcpts[0].Attempts; a != 2 {
		t.Fatalf("%d attempts, want 2 (put off instead of tried)", a)
	}
}

// TestRemove: a removed message is gone with its file; its sender is told
// only when asked for, about the recipients still waiting.
func TestRemove(t *testing.T) {
	for _, bounce := range []bool{false, true} {
		e := newEnv(t, mailtest.SinkPlain)
		e.down.Store(true)
		e.enqueue("alice@example.org", "bob@remote.test")
		e.q.Flush()
		l := e.list()
		if len(l) != 1 {
			t.Fatalf("listed %+v", l)
		}
		if err := e.q.Remove(context.Background(), l[0].ID, bounce); err != nil {
			t.Fatal(err)
		}
		if len(e.list()) != 0 || e.length() != 0 {
			t.Fatal("still queued")
		}
		if _, err := e.store.OpenQueued(l[0]); err == nil {
			t.Fatal("file left")
		}
		in := e.inbox()
		if !bounce {
			if len(in) != 0 {
				t.Fatal("bounced without being asked")
			}
			continue
		}
		if len(in) != 1 || !strings.Contains(in[0], "Final-Recipient: rfc822; bob@remote.test") ||
			!strings.Contains(in[0], "took the message out of the queue") || !strings.Contains(in[0], "Subject: hello") ||
			strings.Contains(in[0], "Hi there.") {
			t.Fatalf("bounce %q", in)
		}
		if err := e.q.Remove(context.Background(), l[0].ID, bounce); !errors.Is(err, storage.ErrNoMessage) {
			t.Fatalf("again: %v", err)
		}
	}
}

// TestRemoveWhileDelivering: a message being delivered is not removed.
func TestRemoveWhileDelivering(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.enqueue("alice@example.org", "bob@remote.test")
	id := e.list()[0].ID
	e.q.mu.Lock()
	e.q.inflight[groupKey{id, "remote.test"}] = true
	e.q.mu.Unlock()
	if err := e.q.Remove(context.Background(), id, false); !errors.Is(err, ErrBusy) {
		t.Fatalf("remove: %v", err)
	}
	// Retrying leaves the running attempt alone.
	if n, err := e.q.RetryNow(context.Background(), id, ""); err != nil || n != 0 {
		t.Fatalf("retry: %d %v", n, err)
	}
	e.q.mu.Lock()
	delete(e.q.inflight, groupKey{id, "remote.test"})
	e.q.mu.Unlock()
	if err := e.q.Remove(context.Background(), id, false); err != nil {
		t.Fatal(err)
	}
}

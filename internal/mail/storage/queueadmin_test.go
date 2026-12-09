package storage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestQueueAdmin(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir(), 0)
	enq := func(rcpts ...QueuedRcpt) string {
		t.Helper()
		id, err := s.Enqueue(ctx, strings.NewReader("Subject: x\r\n\r\nbody\r\n"), QueuedMessage{Sender: "a@example.org", StorageID: idA, Rcpts: rcpts})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := enq(QueuedRcpt{Address: "b@one.test", Domain: "one.test"}, QueuedRcpt{Address: "c@two.test", Domain: "two.test"})
	second := enq(QueuedRcpt{Address: "d@one.test", Domain: "one.test"})
	m, err := s.QueueMessage(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	// One recipient delivered, the other waits an hour.
	later := time.Now().Add(time.Hour)
	m.Rcpts[0].State = RcptDelivered
	m.Rcpts[1].NextTry, m.Rcpts[1].Attempts, m.Rcpts[1].LastError = later, 1, "451 try later"
	if err := s.QueueUpdate(ctx, m.Rcpts); err != nil {
		t.Fatal(err)
	}
	l, err := s.QueueList(ctx)
	if err != nil || len(l) != 2 || l[0].ID != first || l[1].ID != second || len(l[0].Rcpts) != 1 ||
		l[0].Rcpts[0].Address != "c@two.test" || l[0].Rcpts[0].LastError != "451 try later" {
		t.Fatalf("list %+v %v", l, err)
	}
	// Only the pending recipients of the domain asked for.
	if n, err := s.QueueRetryAt(ctx, first, "one.test", time.Now()); err != nil || n != 0 {
		t.Fatalf("retry delivered %d %v", n, err)
	}
	now := time.Now()
	if n, err := s.QueueRetryAt(ctx, first, "two.test", now); err != nil || n != 1 {
		t.Fatalf("retry %d %v", n, err)
	}
	due, err := s.QueueDue(ctx, now.Add(time.Second), 10)
	if err != nil || len(due) != 2 {
		t.Fatalf("due %+v %v", due, err)
	}
	if err := s.QueueRemove(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenQueued(m); err == nil {
		t.Fatal("file left")
	}
	if err := s.QueueRemove(ctx, first); !errors.Is(err, ErrNoMessage) {
		t.Fatalf("again: %v", err)
	}
	if l, _ := s.QueueList(ctx); len(l) != 1 || l[0].ID != second {
		t.Fatalf("after remove %+v", l)
	}
}

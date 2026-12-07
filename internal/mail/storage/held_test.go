package storage

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Held messages: kept with their subject, bounded per group and sender,
// removed once (DropHeld twice says it is gone), and swept after HeldFor
// or when their group is no longer moderated.
func TestHeld(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	s, err := Open(t.TempDir(), Options{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	hold := func(group, sender string) (Held, error) {
		return s.Hold(ctx, group, sender, "{}", strings.NewReader("From: A <a@x.test>\r\nSubject: =?utf-8?q?Gr=C3=BC=C3=9Fe?=\r\n\r\nHi\r\n"))
	}
	first, err := hold("staff@example.org", "a@x.test")
	if err != nil || first.Subject != "Grüße" || first.From != "A <a@x.test>" || !first.Until.Equal(now.Add(HeldFor)) {
		t.Fatalf("first: %+v %v", first, err)
	}
	for range MaxHeldPerSender - 1 {
		if _, err := hold("staff@example.org", "a@x.test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := hold("staff@example.org", "a@x.test"); err != ErrHeldFull {
		t.Fatalf("sender over its limit: %v", err)
	}
	other, err := hold("board@example.org", "b@x.test")
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := s.HeldMessages(ctx, []string{"staff@example.org"}); len(list) != MaxHeldPerSender {
		t.Fatalf("list: %d", len(list))
	}
	if err := s.DropHeld(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DropHeld(ctx, first.ID); err != ErrNotHeld {
		t.Fatalf("twice: %v", err)
	}
	if _, _, err := s.OpenHeld(ctx, first.ID); err != ErrNotHeld {
		t.Fatalf("open dropped: %v", err)
	}
	// board@ is no longer moderated: its message goes at once.
	keep := func(g string) bool { return g == "staff@example.org" }
	if n, err := s.SweepHeld(ctx, keep); err != nil || n != 1 {
		t.Fatalf("sweep unmoderated: %d %v", n, err)
	}
	if _, _, err := s.OpenHeld(ctx, other.ID); err != ErrNotHeld {
		t.Fatalf("board's message: %v", err)
	}
	now = now.Add(HeldFor + time.Minute)
	if n, err := s.SweepHeld(ctx, keep); err != nil || n != MaxHeldPerSender-1 {
		t.Fatalf("sweep old: %d %v", n, err)
	}
}

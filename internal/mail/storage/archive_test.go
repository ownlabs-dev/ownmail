package storage

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func TestArchive(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	s, err := Open(t.TempDir(), Options{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	put := func(domain, dir, from, subject string, years int) {
		t.Helper()
		msg := fmt.Sprintf("From: %s\r\nSubject: =?utf-8?q?%s?=\r\nMessage-ID: <%d@x>\r\nDate: Mon, 7 Dec 2026 09:00:00 +0100\r\n\r\nBody\r\n", from, subject, now.UnixNano())
		if err := s.Archive(ctx, ArchiveItem{Domain: domain, Years: years, StorageID: idA, Mailbox: "anna@" + domain, Direction: dir, Recipients: []string{"x@y.test", "z@y.test"}}, strings.NewReader(msg)); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
	}
	for i := range 5 {
		put("example.com", ArchiveIn, fmt.Sprintf("Kunde %d <k%d@kunde.test>", i, i), fmt.Sprintf("Rechnung_%d", i), 10)
	}
	put("example.com", ArchiveOut, "Anna <anna@example.com>", "Angebot_M=C3=BCller", 10)
	put("other.test", ArchiveIn, "a@b.test", "Elsewhere", 1)

	all, err := s.SearchArchive(ctx, ArchiveQuery{Domain: "example.com"})
	if err != nil || len(all.Entries) != 6 || all.Next != "" {
		t.Fatalf("all: %+v %v", all, err)
	}
	first := all.Entries[0]
	if first.Direction != ArchiveOut || first.Subject != "Angebot Müller" || first.Sender != "Anna <anna@example.com>" ||
		len(first.Recipients) != 2 || first.Date.Hour() != 8 {
		t.Fatalf("newest: %+v", first)
	}
	// Text without case; paging with the cursor.
	found, _ := s.SearchArchive(ctx, ArchiveQuery{Domain: "example.com", Text: "RECHNUNG", Limit: 2})
	if len(found.Entries) != 2 || found.Next == "" || found.Entries[0].Subject != "Rechnung 4" {
		t.Fatalf("page 1: %+v", found)
	}
	more, _ := s.SearchArchive(ctx, ArchiveQuery{Domain: "example.com", Text: "rechnung", Limit: 2, Cursor: found.Next})
	if len(more.Entries) != 2 || more.Entries[0].Subject != "Rechnung 2" {
		t.Fatalf("page 2: %+v", more)
	}
	if r, _ := s.SearchArchive(ctx, ArchiveQuery{Domain: "example.com", Text: "elsewhere"}); len(r.Entries) != 0 {
		t.Fatalf("other domain's mail found: %+v", r)
	}
	// One message, only in its domain.
	_, f, err := s.OpenArchived(ctx, "example.com", first.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if !strings.Contains(string(b), "Angebot_M=C3=BCller") {
		t.Fatalf("message: %q", b)
	}
	if _, _, err := s.OpenArchived(ctx, "other.test", first.ID); err != ErrNotArchived {
		t.Fatalf("other domain: %v", err)
	}

	// Two years later: example.com keeps 10 years, other.test 1.
	now = now.AddDate(2, 0, 0)
	keep := map[string][3]int{"example.com": {10, 0, 1}, "other.test": {1, 0, 1}}
	fn := func(d string) (int, bool, bool) { k := keep[d]; return k[0], k[1] == 1, k[2] == 1 }
	if n, err := s.SweepArchive(ctx, fn, 100); err != nil || n != 1 {
		t.Fatalf("sweep: %d %v", n, err)
	}
	// example.com shortened to 1 year, but on hold: nothing goes.
	keep["example.com"] = [3]int{1, 1, 1}
	if n, _ := s.SweepArchive(ctx, fn, 100); n != 0 {
		t.Fatalf("hold: %d", n)
	}
	// Archiving turned off: each copy keeps its 10 years.
	keep["example.com"] = [3]int{0, 0, 1}
	if n, _ := s.SweepArchive(ctx, fn, 100); n != 0 {
		t.Fatalf("off: %d", n)
	}
	// 1 year now, no hold: everything is older.
	keep["example.com"] = [3]int{1, 0, 1}
	if n, _ := s.SweepArchive(ctx, fn, 100); n != 6 {
		t.Fatalf("shortened: %d", n)
	}
	if r, _ := s.SearchArchive(ctx, ArchiveQuery{Domain: "example.com"}); len(r.Entries) != 0 {
		t.Fatalf("left: %+v", r)
	}
	if _, _, err := s.OpenArchived(ctx, "example.com", first.ID); err != ErrNotArchived {
		t.Fatalf("removed message: %v", err)
	}
}

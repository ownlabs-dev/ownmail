package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const heldText = "From: A <a@x.test>\r\nSubject: Your invoice\r\nMessage-Id: <1@x.test>\r\n\r\nattached\r\n"

func quarantined(t *testing.T, s *Store) []string {
	t.Helper()
	files, err := os.ReadDir(filepath.Join(s.dir, quarantineDir))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, f.Name())
	}
	return names
}

func heldEntries(t *testing.T, s *Store, domain string) []Filtered {
	t.Helper()
	page, err := s.SearchFiltered(context.Background(), FilteredQuery{Domain: domain})
	if err != nil {
		t.Fatal(err)
	}
	return page.Entries
}

// The quarantine (#180): one file for every recipient of a message, listed
// as held; released into a recipient's Junk once with a warning in front
// of the subject; deleted per recipient, the file going with the last
// entry; swept after FilteredFor.
func TestQuarantine(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	s, err := Open(t.TempDir(), Options{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	entries := []Filtered{
		{Domain: "example.org", StorageID: idA, Recipient: "a@example.org", Sender: "x@sender.test", Subject: "Your invoice", Reasons: "invoice.exe"},
		{Domain: "example.net", StorageID: idB, Recipient: "b@example.net", Sender: "x@sender.test", Subject: "Your invoice", Reasons: "invoice.exe"},
	}
	if err := s.Quarantine(ctx, strings.NewReader(heldText), entries); err != nil {
		t.Fatal(err)
	}
	if files := quarantined(t, s); len(files) != 1 {
		t.Fatalf("files %v", files)
	}
	org := heldEntries(t, s, "example.org")
	if len(org) != 1 || org[0].Outcome != FilteredHeld || !org[0].Releasable || org[0].Movable || org[0].Recipient != "a@example.org" {
		t.Fatalf("entries %+v", org)
	}
	net := heldEntries(t, s, "example.net")

	// Not in any mailbox until released.
	if _, msgs, err := s.Select(ctx, idA, "Junk"); err != nil || len(msgs) != 0 {
		t.Fatalf("Junk before: %d %v", len(msgs), err)
	}
	if _, err := s.ReleaseQuarantined(ctx, "example.net", org[0].ID, nil); err != ErrNotQuarantined {
		t.Fatalf("released from another domain: %v", err)
	}
	warn := func(id string) string {
		if id != idA {
			t.Errorf("warning for %s", id)
		}
		return "[Gefährlicher Anhang]"
	}
	rel, err := s.ReleaseQuarantined(ctx, "example.org", org[0].ID, warn)
	if err != nil || rel.Releasable || rel.Moved == nil {
		t.Fatalf("release: %+v %v", rel, err)
	}
	_, msgs, err := s.Select(ctx, idA, "Junk")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("Junk after: %d %v", len(msgs), err)
	}
	got := read(t, s, msgs[0])
	if !strings.Contains(got, "\r\nSubject: =?utf-8?q?[Gef=C3=A4hrlicher_Anhang]?= Your invoice\r\n") || !strings.HasSuffix(got, "\r\n\r\nattached\r\n") {
		t.Fatalf("released message:\n%s", got)
	}
	if _, err := s.ReleaseQuarantined(ctx, "example.org", org[0].ID, warn); err != ErrNotQuarantined {
		t.Fatalf("released twice: %v", err)
	}
	// The other recipient still has it.
	if files := quarantined(t, s); len(files) != 1 {
		t.Fatalf("file gone with one recipient left: %v", files)
	}
	if _, err := s.DeleteQuarantined(ctx, "example.org", net[0].ID); err != ErrNotQuarantined {
		t.Fatalf("deleted from another domain: %v", err)
	}
	if _, err := s.DeleteQuarantined(ctx, "example.net", net[0].ID); err != nil {
		t.Fatal(err)
	}
	if files := quarantined(t, s); len(files) != 0 {
		t.Fatalf("file kept: %v", files)
	}
	if left := heldEntries(t, s, "example.net"); len(left) != 0 {
		t.Fatalf("entry kept: %+v", left)
	}
	if _, err := s.DeleteQuarantined(ctx, "example.net", net[0].ID); err != ErrNotQuarantined {
		t.Fatalf("deleted twice: %v", err)
	}

	// Other entries are not the quarantine's.
	if err := s.RecordFiltered(ctx, Filtered{Domain: "example.org", Recipient: "a@example.org", Outcome: FilteredRefused}); err != nil {
		t.Fatal(err)
	}
	for _, e := range heldEntries(t, s, "example.org") {
		if e.Outcome == FilteredRefused {
			if _, err := s.DeleteQuarantined(ctx, "example.org", e.ID); err != ErrNotQuarantined {
				t.Fatalf("refused entry deleted: %v", err)
			}
		}
	}

	// Expiry: entries and file go after FilteredFor.
	if err := s.Quarantine(ctx, strings.NewReader(heldText), entries[:1]); err != nil {
		t.Fatal(err)
	}
	now = now.Add(FilteredFor - time.Hour)
	if _, err := s.SweepFiltered(ctx); err != nil || len(quarantined(t, s)) != 1 {
		t.Fatalf("swept early: %v %v", err, quarantined(t, s))
	}
	now = now.Add(2 * time.Hour)
	if _, err := s.SweepFiltered(ctx); err != nil {
		t.Fatal(err)
	}
	if files := quarantined(t, s); len(files) != 0 {
		t.Fatalf("not swept: %v", files)
	}
	if left := heldEntries(t, s, "example.org"); len(left) != 0 {
		t.Fatalf("entries left: %+v", left)
	}
}

// A full mailbox keeps the message held; the bound per domain refuses
// more.
func TestQuarantineBounds(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir(), Options{Quota: func(string) int64 { return 10 }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := []Filtered{{Domain: "example.org", StorageID: idA, Recipient: "a@example.org"}}
	if err := s.Quarantine(ctx, strings.NewReader(heldText), e); err != nil {
		t.Fatal(err)
	}
	id := heldEntries(t, s, "example.org")[0].ID
	if _, err := s.ReleaseQuarantined(ctx, "example.org", id, func(string) string { return "[!]" }); err != ErrOverQuota {
		t.Fatalf("full mailbox: %v", err)
	}
	if got := heldEntries(t, s, "example.org"); !got[0].Releasable || len(quarantined(t, s)) != 1 {
		t.Fatalf("not held any more: %+v", got)
	}
	defer func(n int64) { maxHeldPerDomain = n }(maxHeldPerDomain)
	maxHeldPerDomain = 5
	for range maxHeldPerDomain - 1 {
		if err := s.Quarantine(ctx, strings.NewReader("Subject: x\r\n\r\n"), e); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Quarantine(ctx, strings.NewReader(heldText), e); err != ErrQuarantineFull {
		t.Fatalf("over the bound: %v", err)
	}
}

func TestWithWarning(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Subject: Hi\r\n\r\nbody", "Subject: [!] Hi\r\n\r\nbody"},
		{"From: a\r\nsubject:\r\n\r\nbody", "From: a\r\nSubject: [!]\r\n\r\nbody"},
		{"From: a\r\n\r\nbody", "From: a\r\nSubject: [!]\r\n\r\nbody"},
		{"From: a\nSubject: =?utf-8?q?x?=\n\tfolded\n\nbody", "From: a\nSubject: [!] =?utf-8?q?x?=\n\tfolded\n\nbody"},
		{"From: a\r\n", "From: a\r\nSubject: [!]\r\n"},
	} {
		var b strings.Builder
		r := withWarning(strings.NewReader(c.in), "[!]")
		buf := make([]byte, 7)
		for {
			n, err := r.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		if b.String() != c.want {
			t.Errorf("%q: got %q", c.in, b.String())
		}
	}
}

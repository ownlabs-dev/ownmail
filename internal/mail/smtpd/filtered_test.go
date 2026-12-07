package smtpd

import (
	"context"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// The record of filtered mail (#157): a message refused for its attachment
// and one that went to Junk are noted with sender, subject and why; the
// Junk one can be moved to the inbox once.
func TestFilteredRecord(t *testing.T) {
	t.Parallel()
	e := start(t, bigConfig(t))
	senderDNS(t, e, "")
	ctx := context.Background()
	c := dial(t, e.addr, false)
	refused := strings.Replace(withAttachment("invoice.exe", "application/octet-stream", "TVo="), "MIME-Version", "Subject: Your invoice\r\nMIME-Version", 1)
	if err := send(c, "a@sender.test", []string{"alice@example.org"}, refused); err == nil {
		t.Fatal("not refused")
	}
	c.Reset()

	e.from("198.51.100.7") // no PTR, SPF fail
	c = dial(t, e.addr, false)
	noDate := strings.Replace(goodMsg, "Date: Mon, 23 Nov 2026 10:00:00 +0000\r\n", "", 1)
	if err := send(c, "a@sender.test", []string{"alice@example.org"}, noDate); err != nil {
		t.Fatal(err)
	}
	if len(folder(t, e, idAlice, "Junk")) != 1 {
		t.Fatal("not in Junk")
	}

	page, err := e.store.SearchFiltered(ctx, storage.FilteredQuery{Domain: "example.org"})
	if err != nil || len(page.Entries) != 2 {
		t.Fatalf("record: %+v %v", page, err)
	}
	junk, ref := page.Entries[0], page.Entries[1]
	if ref.Outcome != storage.FilteredRefused || ref.Subject != "Your invoice" || ref.Recipient != "alice@example.org" ||
		!strings.Contains(ref.Reasons, "invoice.exe") || ref.Movable {
		t.Fatalf("refused entry: %+v", ref)
	}
	if junk.Outcome != storage.FilteredJunk || junk.Sender != "a@sender.test" || !strings.Contains(junk.Reasons, "junk") || !junk.Movable {
		t.Fatalf("junk entry: %+v", junk)
	}
	if found, _ := e.store.SearchFiltered(ctx, storage.FilteredQuery{Domain: "example.org", Text: "INVOICE"}); len(found.Entries) != 1 {
		t.Fatalf("search: %+v", found)
	}
	if other, _ := e.store.SearchFiltered(ctx, storage.FilteredQuery{Domain: "example.net"}); len(other.Entries) != 0 {
		t.Fatalf("other domain: %+v", other)
	}

	moved, err := e.store.MoveFilteredToInbox(ctx, "example.org", junk.ID)
	if err != nil || moved.Moved == nil || moved.Movable {
		t.Fatalf("move: %+v %v", moved, err)
	}
	if len(folder(t, e, idAlice, "Junk")) != 0 || len(inbox(t, e, idAlice)) != 1 {
		t.Fatal("not moved to the inbox")
	}
	if _, err := e.store.MoveFilteredToInbox(ctx, "example.org", junk.ID); err != storage.ErrNotMovable {
		t.Fatalf("twice: %v", err)
	}
	if _, err := e.store.MoveFilteredToInbox(ctx, "example.org", ref.ID); err != storage.ErrNotMovable {
		t.Fatalf("refused one: %v", err)
	}
}

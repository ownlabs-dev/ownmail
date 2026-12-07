package submission

import (
	"context"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// With archiving on for example.org, a message alice sends is archived
// once as sent (signed, with every recipient), and once as received by
// bob; deleting both mailboxes' copies leaves the archive as it is.
func TestPipelineArchives(t *testing.T) {
	e := start(t)
	cfg := testConfig(t)
	for i := range cfg.Domains {
		cfg.Domains[i].ArchiveYears = 10
	}
	e.dir.Store(directory.New(cfg))
	p := e.pipeline()
	ctx := context.Background()
	if err := p.Send(ctx, e.mailbox(idAlice), Envelope{From: alice, To: []string{bob, "x@outside.test"}}, strings.NewReader(message(alice, bob, "kept")), viaTest); err != nil {
		t.Fatal(err)
	}
	res, err := e.store.SearchArchive(ctx, storage.ArchiveQuery{Domain: "example.org"})
	if err != nil || len(res.Entries) != 2 {
		t.Fatalf("archive: %+v %v", res, err)
	}
	var in, out bool
	for _, a := range res.Entries {
		switch {
		case a.Direction == storage.ArchiveOut && a.Mailbox == alice && strings.Join(a.Recipients, ",") == bob+",x@outside.test":
			out = true
		case a.Direction == storage.ArchiveIn && a.Mailbox == bob:
			in = true
		}
	}
	if !in || !out {
		t.Fatalf("entries: %+v", res.Entries)
	}
	if err := e.store.DeleteMailbox(ctx, idBob); err != nil {
		t.Fatal(err)
	}
	if res, _ := e.store.SearchArchive(ctx, storage.ArchiveQuery{Domain: "example.org", Text: "kept"}); len(res.Entries) != 2 {
		t.Fatalf("after deleting bob's mailbox: %+v", res.Entries)
	}
}

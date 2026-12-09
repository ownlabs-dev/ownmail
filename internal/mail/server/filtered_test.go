package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

func TestHeldWarningTexts(t *testing.T) {
	if err := heldWarning.Check(); err != nil {
		t.Fatal(err)
	}
}

// The quarantine on the admin socket (#180): release puts the message into
// the recipient's Junk with the warning in their language, once; delete
// removes the entry.
func TestFilteredReleaseAndDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv := newQuiet(t, t.TempDir())
	const id = "0123456789abcdef0123456789abcdef"
	if err := srv.store.SetLanguage(ctx, id, "de"); err != nil {
		t.Fatal(err)
	}
	entries := []storage.Filtered{{Domain: "example.org", StorageID: id, Recipient: "a@example.org", Sender: "x@sender.test"}}
	for range 2 {
		if err := srv.store.Quarantine(ctx, strings.NewReader("Subject: Invoice\r\n\r\nbody\r\n"), entries); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	srv.filteredRoutes(mux)
	call := func(path, domain, entry string) (int, config.FilteredEntry) {
		body, _ := json.Marshal(map[string]string{"domain": domain, "id": entry})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body))))
		var e config.FilteredEntry
		json.Unmarshal(rec.Body.Bytes(), &e)
		return rec.Code, e
	}
	page, err := srv.store.SearchFiltered(ctx, storage.FilteredQuery{Domain: "example.org"})
	if err != nil || len(page.Entries) != 2 {
		t.Fatalf("held: %+v %v", page, err)
	}
	first, second := page.Entries[0].ID, page.Entries[1].ID

	if code, e := call(config.PathFilteredRelease, "example.org", first); code != http.StatusOK || e.Releasable || e.Moved == nil {
		t.Fatalf("release: %d %+v", code, e)
	}
	if code, _ := call(config.PathFilteredRelease, "example.org", first); code != http.StatusConflict {
		t.Fatalf("release twice: %d", code)
	}
	_, msgs, err := srv.store.Select(ctx, id, "Junk")
	if err != nil || len(msgs) != 1 {
		t.Fatalf("Junk: %d %v", len(msgs), err)
	}
	f, _ := srv.store.Open(msgs[0])
	b, _ := io.ReadAll(f)
	f.Close()
	if !strings.HasPrefix(string(b), "Subject: =?utf-8?q?[Gef=C3=A4hrlicher_Anhang]?= Invoice\r\n") {
		t.Fatalf("released:\n%s", b)
	}

	if code, _ := call(config.PathFilteredDelete, "example.net", second); code != http.StatusNotFound {
		t.Fatalf("delete in another domain: %d", code)
	}
	if code, e := call(config.PathFilteredDelete, "example.org", second); code != http.StatusOK || e.ID != second {
		t.Fatalf("delete: %d %+v", code, e)
	}
	if code, _ := call(config.PathFilteredDelete, "example.org", second); code != http.StatusNotFound {
		t.Fatalf("delete twice: %d", code)
	}
	if code, _ := call(config.PathFilteredRelease, "bad domain", second); code != http.StatusBadRequest {
		t.Fatalf("bad request: %d", code)
	}
}

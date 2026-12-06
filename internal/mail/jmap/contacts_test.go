package jmap

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-vcard"

	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Address books and contacts over JMAP: the own account's, a shared
// mailbox's with write and one with read only; creating, reading,
// querying, changing (keeping what JMAP doesn't show), the changes since
// a state, moving and deleting.
func TestContacts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.alice([]any{"AddressBook/get", map[string]any{"accountId": idAlice}, "0"},
		[]any{"ContactCard/get", map[string]any{"accountId": idAlice}, "1"})
	books := want(t, r[0], "AddressBook/get")["list"].([]any)
	if len(books) != 1 || books[0].(map[string]any)["isDefault"] != true {
		t.Fatalf("books %v", books)
	}
	bookID := books[0].(map[string]any)["id"].(string)
	state0 := want(t, r[1], "ContactCard/get")["state"].(string)

	r = e.alice([]any{"ContactCard/set", map[string]any{"accountId": idAlice, "create": map[string]any{
		"z": map[string]any{"@type": "Card", "addressBookIds": map[string]any{bookID: true},
			"name":   map[string]any{"components": []any{map[string]any{"kind": "given", "value": "Zed"}, map[string]any{"kind": "surname", "value": "Müller"}}},
			"emails": map[string]any{"e1": map[string]any{"address": "zed@beispiel.test", "contexts": map[string]any{"work": true}}},
			"phones": map[string]any{"p1": map[string]any{"number": "+49 170 555", "features": map[string]any{"mobile": true}}}},
		"y":   map[string]any{"name": map[string]any{"full": "Yvonne Ypsilon"}, "organizations": map[string]any{"o": map[string]any{"name": "Ypsilon AG"}}},
		"bad": map[string]any{"emails": map[string]any{"e": map[string]any{"address": "no"}}},
	}}, "0"}, []any{"ContactCard/get", map[string]any{"accountId": idAlice, "ids": []string{"#z"}}, "1"})
	set := want(t, r[0], "ContactCard/set")
	created := set["created"].(map[string]any)
	zed, yv := created["z"].(map[string]any)["id"].(string), created["y"].(map[string]any)["id"].(string)
	if set["notCreated"].(map[string]any)["bad"] == nil {
		t.Fatalf("bad contact created: %v", set)
	}
	got := want(t, r[1], "ContactCard/get")["list"].([]any)[0].(map[string]any)
	if got["id"] != zed || obj(got["name"])["full"] != "Zed Müller" || obj(got["addressBookIds"])[bookID] != true {
		t.Fatalf("got %v", got)
	}

	// The changes since the first state: both created.
	r = e.alice([]any{"ContactCard/changes", map[string]any{"accountId": idAlice, "sinceState": state0}, "0"})
	ch := want(t, r[0], "ContactCard/changes")
	if c := ids(ch["created"]); len(c) != 2 || len(ch["updated"].([]any)) != 0 {
		t.Fatalf("changes %v", ch)
	}
	state1 := ch["newState"].(string)

	// A field JMAP doesn't map (added by another program) stays when the
	// card is changed over JMAP.
	st := e.srv.Store()
	list, err := st.DAVCollections(t.Context(), idAlice, "addressbook")
	if err != nil || len(list) != 1 {
		t.Fatalf("collections %v %v", list, err)
	}
	objs, _ := st.DAVObjects(t.Context(), list[0], 0, 0)
	for _, o := range objs {
		if cardJID(o.ID) != zed {
			continue
		}
		data, _ := st.ReadDAVObject(o)
		withPhoto := strings.Replace(string(data), "END:VCARD", "X-OTHER-PROGRAM:keep me\r\nEND:VCARD", 1)
		info, _, _ := parseCardForTest(t, withPhoto)
		if _, _, err := st.PutDAVObject(t.Context(), list[0], o.Name, []byte(withPhoto), info, putAny()); err != nil {
			t.Fatal(err)
		}
	}
	r = e.alice([]any{"ContactCard/set", map[string]any{"accountId": idAlice, "update": map[string]any{
		zed: map[string]any{"emails/e1/address": "z.mueller@beispiel.test", "notes": map[string]any{"n": map[string]any{"note": "Mag Kaffee"}}},
	}}, "0"}, []any{"ContactCard/changes", map[string]any{"accountId": idAlice, "sinceState": state1}, "1"})
	if _, ok := want(t, r[0], "ContactCard/set")["updated"].(map[string]any)[zed]; !ok {
		t.Fatalf("update %v", r[0])
	}
	if u := ids(want(t, r[1], "ContactCard/changes")["updated"]); len(u) != 1 || u[0] != zed {
		t.Fatalf("changes after update %v", r[1])
	}
	objs, _ = st.DAVObjects(t.Context(), list[0], 0, 0)
	for _, o := range objs {
		if cardJID(o.ID) == zed {
			data, _ := st.ReadDAVObject(o)
			if s := string(data); !strings.Contains(s, "X-OTHER-PROGRAM:keep me") || !strings.Contains(s, "z.mueller@beispiel.test") || !strings.Contains(s, "Mag Kaffee") {
				t.Fatalf("stored card:\n%s", s)
			}
		}
	}

	// Queries: by text, by e-mail, sorted by surname.
	r = e.alice([]any{"ContactCard/query", map[string]any{"accountId": idAlice, "filter": map[string]any{"text": "ypsilon"}}, "0"},
		[]any{"ContactCard/query", map[string]any{"accountId": idAlice, "filter": map[string]any{"email": "z.MUELLER"}}, "1"},
		[]any{"ContactCard/query", map[string]any{"accountId": idAlice, "sort": []any{map[string]any{"property": "name/surname"}}, "calculateTotal": true}, "2"},
		[]any{"ContactCard/query", map[string]any{"accountId": idAlice, "sort": []any{map[string]any{"property": "phonetic"}}}, "3"})
	if q := ids(want(t, r[0], "ContactCard/query")["ids"]); len(q) != 1 || q[0] != yv {
		t.Fatalf("text query %v", r[0])
	}
	if q := ids(want(t, r[1], "ContactCard/query")["ids"]); len(q) != 1 || q[0] != zed {
		t.Fatalf("email query %v", r[1])
	}
	if q := want(t, r[2], "ContactCard/query"); q["total"] != 2.0 || ids(q["ids"])[1] != zed {
		t.Fatalf("sorted %v", q)
	}
	if r[3][0] != "error" || args(r[3])["type"] != "unsupportedSort" {
		t.Fatalf("unknown sort %v", r[3])
	}

	// Deleting: destroyed in the changes.
	state2 := want(t, e.alice([]any{"ContactCard/get", map[string]any{"accountId": idAlice, "ids": []string{}}, "0"})[0], "ContactCard/get")["state"].(string)
	r = e.alice([]any{"ContactCard/set", map[string]any{"accountId": idAlice, "destroy": []string{yv, "knope"}}, "0"},
		[]any{"ContactCard/changes", map[string]any{"accountId": idAlice, "sinceState": state2}, "1"})
	if d := ids(want(t, r[0], "ContactCard/set")["destroyed"]); len(d) != 1 || d[0] != yv {
		t.Fatalf("destroy %v", r[0])
	}
	if d := ids(want(t, r[1], "ContactCard/changes")["destroyed"]); len(d) != 1 || d[0] != yv {
		t.Fatalf("changes after destroy %v", r[1])
	}

	// The shared mailbox with write: its own address book, writable; the
	// one with read only refuses changes.
	r = e.alice([]any{"AddressBook/get", map[string]any{"accountId": idTeam}, "0"},
		[]any{"AddressBook/get", map[string]any{"accountId": idRead}, "1"},
		[]any{"ContactCard/set", map[string]any{"accountId": idRead, "create": map[string]any{"n": map[string]any{"name": map[string]any{"full": "Nope"}}}}, "2"},
		[]any{"ContactCard/set", map[string]any{"accountId": idTeam, "create": map[string]any{"t": map[string]any{"name": map[string]any{"full": "Team contact"}}}}, "3"},
		[]any{"AddressBook/set", map[string]any{"accountId": idAlice, "create": map[string]any{"b": map[string]any{"name": "More"}}}, "4"})
	if rights := obj(want(t, r[0], "AddressBook/get")["list"].([]any)[0].(map[string]any)["myRights"]); rights["mayWrite"] != true {
		t.Fatalf("team rights %v", rights)
	}
	if rights := obj(want(t, r[1], "AddressBook/get")["list"].([]any)[0].(map[string]any)["myRights"]); rights["mayWrite"] != false {
		t.Fatalf("read rights %v", rights)
	}
	if obj(want(t, r[2], "ContactCard/set")["notCreated"])["n"] == nil {
		t.Fatalf("created in read-only %v", r[2])
	}
	if obj(want(t, r[3], "ContactCard/set")["created"])["t"] == nil {
		t.Fatalf("team create %v", r[3])
	}
	if obj(want(t, r[4], "AddressBook/set")["notCreated"])["b"] == nil {
		t.Fatalf("address book created %v", r[4])
	}

	// Bob reaches neither alice's nor the team's address books.
	r = e.call("bob@example.org", "bob-pw", []any{"ContactCard/get", map[string]any{"accountId": idAlice}, "0"})
	if r[0][0] != "error" || args(r[0])["type"] != "accountNotFound" {
		t.Fatalf("bob %v", r[0])
	}
}

// The session tells programs that contacts are there.
func TestContactsInSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	resp := e.do("alice@example.org", "alice-pw", "GET", "/jmap/session", "", nil)
	defer resp.Body.Close()
	var s struct {
		Capabilities    map[string]any    `json:"capabilities"`
		PrimaryAccounts map[string]string `json:"primaryAccounts"`
	}
	if err := decodeBody(resp, &s); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Capabilities[capContacts]; !ok || s.PrimaryAccounts[capContacts] != idAlice {
		t.Fatalf("session %+v", s)
	}
}

func parseCardForTest(t *testing.T, s string) (davobj.Info, vcard.Card, error) {
	t.Helper()
	info, card, err := davobj.ParseCard([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return info, card, nil
}

func putAny() storage.PutCondition { return storage.PutCondition{} }

func decodeBody(resp *http.Response, v any) error { return json.NewDecoder(resp.Body).Decode(v) }

// A changed contact is pushed as a ContactCard state change, and only that
// type changes.
func TestContactsPush(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.alice([]any{"AddressBook/get", map[string]any{"accountId": idAlice}, "0"}) // the address book exists
	resp := e.do("alice@example.org", "alice-pw", "GET", "/jmap/eventsource?types=ContactCard,Email&closeafter=state&ping=0", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("event source %d", resp.StatusCode)
	}
	done := make(chan string, 1)
	go func() {
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		done <- string(b)
	}()
	time.Sleep(100 * time.Millisecond)
	e.alice([]any{"ContactCard/set", map[string]any{"accountId": idAlice, "create": map[string]any{"c": map[string]any{"name": map[string]any{"full": "Pushed"}}}}, "0"})
	select {
	case s := <-done:
		if !strings.Contains(s, `"ContactCard"`) || strings.Contains(s, `"Email"`) {
			t.Fatalf("events %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no state event")
	}
}

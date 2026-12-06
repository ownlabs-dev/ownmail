package account

import (
	"encoding/json"
	"strings"
	"testing"
)

type contactsAnswer struct {
	Books    []bookView    `json:"books"`
	Contacts []contactView `json:"contacts"`
}

func (e *env) contactList(cookie string) contactsAnswer {
	e.t.Helper()
	rec := e.do(req{method: "GET", path: "/account/api/contacts", cookie: cookie})
	want(e.t, rec, 200, "")
	var out contactsAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// Contacts are read and changed as fields; a change keeps the fields of a
// card the page doesn't know, and doesn't overwrite a change made meanwhile.
func TestContacts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie := e.signIn(address, password)
	list := e.contactList(cookie)
	if len(list.Books) != 1 || !list.Books[0].Own || len(list.Contacts) != 0 {
		t.Fatalf("start %+v", list)
	}
	book := list.Books[0].ID
	path := "/account/api/contacts/" + book + "/"

	// A card made by a program, with a photo and a field of its own.
	want(t, e.do(req{method: "POST", path: "/account/api/collections/addressbook/contacts/import", cookie: cookie,
		body: "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:ann-1\r\nFN:Ann Example\r\nN:Example;Ann;;;\r\nEMAIL;TYPE=WORK:ann@work.test\r\nPHOTO;VALUE=URI:https://example.org/a.png\r\nX-CUSTOM:keep me\r\nEND:VCARD\r\n"}),
		200, `"added":1`)
	list = e.contactList(cookie)
	ann := list.Contacts[0]
	if ann.Name != "Ann Example" || ann.Given != "Ann" || len(ann.Emails) != 1 || ann.Emails[0].Label != "work" {
		t.Fatalf("ann %+v", ann)
	}

	// Changing it keeps the photo and the own field.
	ann.Phones = []contactValue{{Label: "mobile", Value: "+49 170 1234567"}}
	ann.Note = "Met at the fair"
	body, _ := json.Marshal(ann)
	rec := e.do(req{method: "PUT", path: path + ann.ID, cookie: cookie, body: string(body), header: map[string]string{"If-Match": ann.ETag}})
	want(t, rec, 200, `"note":"Met at the fair"`)
	rec2 := e.do(req{method: "GET", path: "/account/api/collections/addressbook/contacts/export", cookie: cookie})
	card := rec2.Body.String()
	for _, s := range []string{"PHOTO", "X-CUSTOM:keep me", "TEL;TYPE=cell:+49 170 1234567", "NOTE:Met at the fair", "UID:ann-1"} {
		if !strings.Contains(card, s) {
			t.Errorf("card lacks %q:\n%s", s, card)
		}
	}
	// The ETag seen before the change is stale now.
	want(t, e.do(req{method: "PUT", path: path + ann.ID, cookie: cookie, body: string(body), header: map[string]string{"If-Match": ann.ETag}}),
		409, "changed meanwhile")

	// A new contact.
	want(t, e.do(req{method: "PUT", path: path + "new", cookie: cookie, body: `{"emails":[{"label":"home","value":"bob@home.test"}]}`}),
		200, `"name":"bob@home.test"`)
	want(t, e.do(req{method: "PUT", path: path + "new", cookie: cookie, body: `{"name":"X","emails":[{"label":"home","value":"not an address"}]}`}),
		400, "not valid")
	want(t, e.do(req{method: "PUT", path: path + "new", cookie: cookie, body: `{"note":"only a note"}`}), 400, "Enter a name")
	want(t, e.do(req{method: "PUT", path: path + "new", cookie: cookie, body: `{"name":"X\u0000"}`}), 400, "")
	if n := len(e.contactList(cookie).Contacts); n != 2 {
		t.Fatalf("%d contacts", n)
	}

	// Deleting.
	want(t, e.do(req{method: "DELETE", path: path + ann.ID, cookie: cookie}), 204, "")
	want(t, e.do(req{method: "DELETE", path: path + ann.ID, cookie: cookie}), 404, "")
	want(t, e.do(req{method: "PUT", path: "/account/api/contacts/own-nope/new", cookie: cookie, body: `{"name":"X"}`}), 404, "")
	want(t, e.do(req{method: "PUT", path: path + "..%2F..%2Fx", cookie: cookie, body: `{"name":"X"}`}), 404, "")
	// Changing needs the area's own requests.
	want(t, e.do(req{method: "PUT", path: path + "new", cookie: cookie, body: `{"name":"X"}`, header: map[string]string{CSRFHeader: ""}}), 403, "")
}

// An address book shared for reading can't be changed.
func TestContactsShared(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	alice := e.signIn(address, password)
	want(t, e.do(req{method: "GET", path: "/account/api/collections", cookie: alice}), 200, "")
	want(t, e.do(req{method: "PUT", path: "/account/api/contacts/own-contacts/new", cookie: alice, body: `{"name":"Shared One"}`}), 200, "")
	want(t, e.do(req{method: "PUT", path: "/account/api/collections/addressbook/contacts/shares", cookie: alice,
		body: `{"shares":[{"address":"bob@example.org","access":"read"}]}`}), 200, "")
	bob := e.signIn("bob@example.org", "bob-password-1")
	list := e.contactList(bob)
	var shared bookView
	for _, b := range list.Books {
		if !b.Own {
			shared = b
		}
	}
	if shared.ID == "" || shared.Writable || shared.Owner != address {
		t.Fatalf("books %+v", list.Books)
	}
	var c contactView
	for _, x := range list.Contacts {
		if x.Book == shared.ID {
			c = x
		}
	}
	if c.Name != "Shared One" {
		t.Fatalf("contacts %+v", list.Contacts)
	}
	want(t, e.do(req{method: "PUT", path: "/account/api/contacts/" + shared.ID + "/" + c.ID, cookie: bob, body: `{"name":"Changed"}`}), 403, "read")
	want(t, e.do(req{method: "DELETE", path: "/account/api/contacts/" + shared.ID + "/" + c.ID, cookie: bob}), 403, "")
}

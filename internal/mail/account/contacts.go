package account

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"github.com/emersion/go-vcard"

	"github.com/ownlabs-dev/ownmail/internal/mail/dav"
	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Contacts in the browser (#32): the contacts of the mailbox's own address
// books and of those shared with it, read and changed as simple fields.
// They are the same vCards calendar and contacts programs see (package
// dav): a change here keeps every field of a card this page doesn't show
// (photos, custom fields) and only replaces those it does. The
// organisation's directory comes from /account/api/collections/people.

// Limits of one contact.
const (
	maxContactValues = 30
	maxContactText   = 1000
	maxContactNote   = 10000
	maxContactBody   = 256 << 10
)

// Kinds of values: what kind of address or number it is.
var contactLabels = []string{"home", "work", "mobile", "other"}

type contactValue struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type contactAddress struct {
	Label   string `json:"label"`
	Street  string `json:"street"`
	City    string `json:"city"`
	Postal  string `json:"postal"`
	Region  string `json:"region"`
	Country string `json:"country"`
}

// contactView is a contact as the page shows and changes it.
type contactView struct {
	Book      string           `json:"book"`
	ID        string           `json:"id"`
	ETag      string           `json:"etag"`
	Name      string           `json:"name"`
	Given     string           `json:"given"`
	Family    string           `json:"family"`
	Org       string           `json:"org"`
	Title     string           `json:"title"`
	Note      string           `json:"note"`
	Birthday  string           `json:"birthday"`
	Emails    []contactValue   `json:"emails"`
	Phones    []contactValue   `json:"phones"`
	Addresses []contactAddress `json:"addresses"`
}

type bookView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Own      bool   `json:"own"`
	Writable bool   `json:"writable"`
	// Owner is the address of the mailbox that shared it ("" for the own).
	Owner string `json:"owner"`
	// Collection is the own address book's name, for its upload and download.
	Collection string `json:"collection,omitempty"`
}

// contactBook is an address book the mailbox reaches.
type contactBook struct {
	view bookView
	coll storage.DAVCollection
}

// contactBooks lists the own address books, then those shared with the
// mailbox (while the share is in effect).
func (h *Handler) contactBooks(r *http.Request, s *session) ([]contactBook, error) {
	st := h.opts.Backend.Store()
	if err := st.EnsureDefaultDAVCollections(r.Context(), s.mailbox.StorageID); err != nil {
		return nil, err
	}
	own, err := st.DAVCollections(r.Context(), s.mailbox.StorageID, davobj.AddressBook)
	if err != nil {
		return nil, err
	}
	var out []contactBook
	for _, c := range own {
		name := c.DisplayName
		if name == "" {
			name = c.Name
		}
		out = append(out, contactBook{view: bookView{ID: "own-" + c.Name, Name: name, Own: true, Writable: true, Collection: c.Name}, coll: c})
	}
	received, err := st.ReceivedDAVShares(r.Context(), s.mailbox.StorageID)
	if err != nil {
		return nil, err
	}
	dir := h.opts.Backend.Directory()
	for _, sh := range received {
		if sh.Collection.Kind != davobj.AddressBook || !dir.MayShareCollection(sh.Owner, s.mailbox.StorageID) {
			continue
		}
		owner, _ := dir.MailboxByStorageID(sh.Owner)
		share := sh.DAVShare
		v := dav.View{Owner: owner, Coll: sh.Collection, Share: &share}
		out = append(out, contactBook{view: bookView{ID: "shared-" + sh.ID, Name: v.DisplayName(), Writable: sh.Access == storage.ShareReadWrite,
			Owner: owner.Address}, coll: sh.Collection})
	}
	return out, nil
}

func (h *Handler) contacts(w http.ResponseWriter, r *http.Request, s *session) {
	books, err := h.contactBooks(r, s)
	if err != nil {
		h.fail(w, err)
		return
	}
	st := h.opts.Backend.Store()
	out := struct {
		Books    []bookView    `json:"books"`
		Contacts []contactView `json:"contacts"`
		MaxFile  int           `json:"max_file_bytes"`
	}{Books: []bookView{}, Contacts: []contactView{}, MaxFile: davobj.MaxFileBytes}
	for _, b := range books {
		out.Books = append(out.Books, b.view)
		objs, err := st.DAVObjects(r.Context(), b.coll, 0, 0)
		if err != nil {
			h.fail(w, err)
			return
		}
		for _, o := range objs {
			data, err := st.ReadDAVObject(o)
			if err != nil {
				continue
			}
			card, err := davobj.DecodeCard(data)
			if err != nil {
				continue
			}
			out.Contacts = append(out.Contacts, viewOf(b.view.ID, o, card))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func text(card vcard.Card, key string) string {
	if f := card.Get(key); f != nil {
		return f.Value
	}
	return ""
}

func labelOf(f *vcard.Field) string {
	for _, t := range f.Params.Types() {
		switch strings.ToLower(t) {
		case "home":
			return "home"
		case "work":
			return "work"
		case "cell", "mobile", "iphone":
			return "mobile"
		}
	}
	return "other"
}

func viewOf(book string, o storage.DAVObject, card vcard.Card) contactView {
	v := contactView{Book: book, ID: o.Name, ETag: o.ETag(), Name: text(card, vcard.FieldFormattedName), Title: text(card, vcard.FieldTitle),
		Note: text(card, vcard.FieldNote), Emails: []contactValue{}, Phones: []contactValue{}, Addresses: []contactAddress{}}
	if n := card.Name(); n != nil {
		v.Given, v.Family = n.GivenName, n.FamilyName
	}
	if org := card.Get(vcard.FieldOrganization); org != nil {
		v.Org = strings.TrimRight(strings.ReplaceAll(org.Value, ";", ", "), ", ")
	}
	if bd := text(card, vcard.FieldBirthday); len(bd) >= 8 {
		v.Birthday = birthday(bd)
	}
	for _, f := range card[vcard.FieldEmail] {
		v.Emails = append(v.Emails, contactValue{Label: labelOf(f), Value: f.Value})
	}
	for _, f := range card[vcard.FieldTelephone] {
		v.Phones = append(v.Phones, contactValue{Label: labelOf(f), Value: strings.TrimPrefix(f.Value, "tel:")})
	}
	for _, a := range card.Addresses() {
		label := "other"
		if a.Field != nil {
			label = labelOf(a.Field)
		}
		v.Addresses = append(v.Addresses, contactAddress{Label: label, Street: a.StreetAddress, City: a.Locality, Postal: a.PostalCode,
			Region: a.Region, Country: a.Country})
	}
	if v.Name == "" {
		v.Name = strings.TrimSpace(v.Given + " " + v.Family)
	}
	return v
}

var dateRe = regexp.MustCompile(`^(\d{4})-?(\d{2})-?(\d{2})`)

// birthday reads a vCard date as YYYY-MM-DD ("" when it is another form).
func birthday(s string) string {
	m := dateRe.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return m[1] + "-" + m[2] + "-" + m[3]
}

// bookOf finds the address book named in the path; on failure it has
// answered.
func (h *Handler) bookOf(w http.ResponseWriter, r *http.Request, s *session, write bool) (contactBook, bool) {
	books, err := h.contactBooks(r, s)
	if err != nil {
		h.fail(w, err)
		return contactBook{}, false
	}
	id := r.PathValue("book")
	for _, b := range books {
		if b.view.ID == id {
			if write && !b.view.Writable {
				writeCoded(w, http.StatusForbidden, "address_book_read_only", "You may only read this address book.")
				return contactBook{}, false
			}
			return b, true
		}
	}
	writeCoded(w, http.StatusNotFound, "collection_gone", "That calendar or address book doesn't exist (anymore).")
	return contactBook{}, false
}

func clean(s string, max int) (string, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if len(s) > max {
		return "", false
	}
	for _, r := range s {
		if r < 0x20 && r != '\n' && r != '\t' {
			return "", false
		}
	}
	return s, true
}

func oneLine(s string, max int) (string, bool) {
	s, ok := clean(s, max)
	if !ok || strings.ContainsAny(s, "\n") {
		return "", false
	}
	return s, true
}

// checkContact validates and tidies what the page sent; it returns the
// code of what is wrong, "" when nothing is.
func checkContact(c *contactView) string {
	bad := func() string { return "contact_invalid" }
	var ok bool
	for _, p := range []*string{&c.Name, &c.Given, &c.Family, &c.Org, &c.Title} {
		if *p, ok = oneLine(*p, maxContactText); !ok {
			return bad()
		}
	}
	if c.Note, ok = clean(c.Note, maxContactNote); !ok {
		return bad()
	}
	if c.Birthday != "" && birthday(c.Birthday) != c.Birthday {
		return bad()
	}
	if len(c.Emails) > maxContactValues || len(c.Phones) > maxContactValues || len(c.Addresses) > maxContactValues {
		return bad()
	}
	keep := func(list []contactValue, check func(string) bool) ([]contactValue, bool) {
		var out []contactValue
		for _, v := range list {
			val, ok := oneLine(v.Value, maxContactText)
			if !ok {
				return nil, false
			}
			if val == "" {
				continue
			}
			if !check(val) {
				return nil, false
			}
			if !slices.Contains(contactLabels, v.Label) {
				v.Label = "other"
			}
			out = append(out, contactValue{Label: v.Label, Value: val})
		}
		return out, true
	}
	if c.Emails, ok = keep(c.Emails, func(s string) bool {
		a, err := mail.ParseAddress(s)
		return err == nil && a.Address == s
	}); !ok {
		return "contact_email_invalid"
	}
	if c.Phones, ok = keep(c.Phones, func(s string) bool { return true }); !ok {
		return bad()
	}
	var addrs []contactAddress
	for _, a := range c.Addresses {
		for _, p := range []*string{&a.Street, &a.City, &a.Postal, &a.Region, &a.Country} {
			if *p, ok = clean(*p, maxContactText); !ok {
				return bad()
			}
		}
		if a.Street+a.City+a.Postal+a.Region+a.Country == "" {
			continue
		}
		if !slices.Contains(contactLabels, a.Label) {
			a.Label = "other"
		}
		addrs = append(addrs, a)
	}
	c.Addresses = addrs
	if c.Name == "" {
		c.Name = strings.TrimSpace(c.Given + " " + c.Family)
	}
	if c.Name == "" {
		c.Name = c.Org
	}
	if c.Name == "" && len(c.Emails) > 0 {
		c.Name = c.Emails[0].Value
	}
	if c.Name == "" {
		return "contact_name_needed"
	}
	return ""
}

func typeParams(label string) vcard.Params {
	switch label {
	case "home":
		return vcard.Params{vcard.ParamType: {vcard.TypeHome}}
	case "work":
		return vcard.Params{vcard.ParamType: {vcard.TypeWork}}
	case "mobile":
		return vcard.Params{vcard.ParamType: {vcard.TypeCell}}
	}
	return vcard.Params{}
}

// applyContact writes the fields of c into card, keeping every other field.
func applyContact(card vcard.Card, c contactView) {
	for _, k := range []string{vcard.FieldFormattedName, vcard.FieldName, vcard.FieldOrganization, vcard.FieldTitle, vcard.FieldNote,
		vcard.FieldBirthday, vcard.FieldEmail, vcard.FieldTelephone, vcard.FieldAddress} {
		delete(card, k)
	}
	card.SetValue(vcard.FieldFormattedName, c.Name)
	card.SetName(&vcard.Name{FamilyName: c.Family, GivenName: c.Given})
	if c.Org != "" {
		card.SetValue(vcard.FieldOrganization, c.Org)
	}
	if c.Title != "" {
		card.SetValue(vcard.FieldTitle, c.Title)
	}
	if c.Note != "" {
		card.SetValue(vcard.FieldNote, c.Note)
	}
	if c.Birthday != "" {
		card.SetValue(vcard.FieldBirthday, c.Birthday)
	}
	for _, e := range c.Emails {
		p := typeParams(e.Label)
		if e.Label == "mobile" {
			p = vcard.Params{}
		}
		card.Add(vcard.FieldEmail, &vcard.Field{Value: e.Value, Params: p})
	}
	for _, t := range c.Phones {
		card.Add(vcard.FieldTelephone, &vcard.Field{Value: t.Value, Params: typeParams(t.Label)})
	}
	for _, a := range c.Addresses {
		p := typeParams(a.Label)
		if a.Label == "mobile" {
			p = vcard.Params{}
		}
		card.AddAddress(&vcard.Address{Field: &vcard.Field{Params: p}, StreetAddress: a.Street, Locality: a.City,
			PostalCode: a.Postal, Region: a.Region, Country: a.Country})
	}
}

func newContactUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b) + "@ownmail"
}

var contactNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,200}$`)

// putContact creates (id "new") or changes a contact; the If-Match header
// carries the ETag the page saw, so a change made meanwhile elsewhere is
// not overwritten.
func (h *Handler) putContact(w http.ResponseWriter, r *http.Request, s *session) {
	b, ok := h.bookOf(w, r, s, true)
	if !ok {
		return
	}
	var c contactView
	if err := json.NewDecoder(io.LimitReader(r.Body, maxContactBody)).Decode(&c); err != nil {
		writeCoded(w, http.StatusBadRequest, "contact_invalid", "Something in the contact is too long or not valid.")
		return
	}
	switch checkContact(&c) {
	case "contact_email_invalid":
		writeCoded(w, http.StatusBadRequest, "contact_email_invalid", "An e-mail address of the contact is not valid.")
		return
	case "contact_name_needed":
		writeCoded(w, http.StatusBadRequest, "contact_name_needed", "Enter a name, a company or an e-mail address.")
		return
	case "contact_invalid":
		writeCoded(w, http.StatusBadRequest, "contact_invalid", "Something in the contact is too long or not valid.")
		return
	}
	st := h.opts.Backend.Store()
	id := r.PathValue("id")
	var card vcard.Card
	cond := storage.PutCondition{}
	name := id
	if id == "new" {
		uid := newContactUID()
		name = uid + ".vcf"
		card = vcard.Card{}
		card.SetValue(vcard.FieldVersion, "3.0")
		card.SetValue(vcard.FieldUID, uid)
		cond.IfNoneMatch = []string{"*"}
	} else {
		if !contactNameRe.MatchString(id) {
			writeCoded(w, http.StatusNotFound, "contact_gone", "That contact doesn't exist (anymore).")
			return
		}
		o, err := st.DAVObject(r.Context(), b.coll, id)
		if errors.Is(err, storage.ErrNoObject) {
			writeCoded(w, http.StatusNotFound, "contact_gone", "That contact doesn't exist (anymore).")
			return
		} else if err != nil {
			h.fail(w, err)
			return
		}
		data, err := st.ReadDAVObject(o)
		if err != nil {
			h.fail(w, err)
			return
		}
		if card, err = davobj.DecodeCard(data); err != nil {
			writeCoded(w, http.StatusConflict, "contact_unreadable", "This contact can only be changed in a contacts program.")
			return
		}
		if m := strings.Trim(r.Header.Get("If-Match"), `"`); m != "" {
			cond.IfMatch = []string{m}
		}
	}
	applyContact(card, c)
	if text(card, vcard.FieldVersion) == "4.0" {
		vcard.ToV4(card)
	}
	var buf bytes.Buffer
	if err := vcard.NewEncoder(&buf).Encode(card); err != nil {
		h.fail(w, err)
		return
	}
	info, _, err := davobj.ParseCard(buf.Bytes())
	if err != nil {
		writeCoded(w, http.StatusBadRequest, "contact_invalid", "Something in the contact is too long or not valid.")
		return
	}
	o, _, err := st.PutDAVObject(r.Context(), b.coll, name, buf.Bytes(), info, cond)
	switch {
	case errors.Is(err, storage.ErrPrecondition):
		writeCoded(w, http.StatusConflict, "contact_changed", "This contact was changed meanwhile. Open it again to see the changes.")
		return
	case errors.Is(err, storage.ErrOverQuota):
		writeCoded(w, http.StatusInsufficientStorage, "mailbox_full", "Your mailbox is full.")
		return
	case errors.Is(err, storage.ErrTooManyObjects):
		writeCoded(w, http.StatusInsufficientStorage, "address_book_full", "This address book holds as many contacts as it can.")
		return
	case err != nil:
		h.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewOf(b.view.ID, o, card))
}

func (h *Handler) deleteContact(w http.ResponseWriter, r *http.Request, s *session) {
	b, ok := h.bookOf(w, r, s, true)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !contactNameRe.MatchString(id) {
		writeCoded(w, http.StatusNotFound, "contact_gone", "That contact doesn't exist (anymore).")
		return
	}
	cond := storage.PutCondition{}
	if m := strings.Trim(r.Header.Get("If-Match"), `"`); m != "" {
		cond.IfMatch = []string{m}
	}
	err := h.opts.Backend.Store().DeleteDAVObject(r.Context(), b.coll, id, cond)
	switch {
	case errors.Is(err, storage.ErrNoObject):
		writeCoded(w, http.StatusNotFound, "contact_gone", "That contact doesn't exist (anymore).")
	case errors.Is(err, storage.ErrPrecondition):
		writeCoded(w, http.StatusConflict, "contact_changed", "This contact was changed meanwhile. Open it again to see the changes.")
	case err != nil:
		h.fail(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

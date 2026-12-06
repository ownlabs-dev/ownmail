package jmap

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/emersion/go-vcard"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/davobj"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// JMAP for Contacts (RFC 9610) on the address books of the calendar tree:
// AddressBook (the address books of an account's mailbox) and ContactCard
// (each vCard, as a JSContact card, jscontact.go). An account's address
// books are its mailbox's own; writing needs the right to write in it.
// Changes are told by the address books' change counters: the state of
// the cards is the counter of each address book.

const capContacts = "urn:ietf:params:jmap:contacts"

func bookJID(collID string) string { return "b" + collID }
func cardJID(objID string) string  { return "k" + objID }

type book struct {
	coll  storage.DAVCollection
	write bool
}

func (c *call) books(a account) ([]book, error) { return c.h.booksOf(c.ctx, a) }

func (h *Handler) booksOf(ctx context.Context, a account) ([]book, error) {
	st := h.o.Backend.Store()
	if err := st.EnsureDefaultDAVCollections(ctx, a.sid()); err != nil {
		return nil, err
	}
	colls, err := st.DAVCollections(ctx, a.sid(), davobj.AddressBook)
	if err != nil {
		return nil, err
	}
	sort.Slice(colls, func(i, j int) bool { return colls[i].ID < colls[j].ID })
	out := make([]book, 0, len(colls))
	for _, coll := range colls {
		out = append(out, book{coll: coll, write: a.rights.Has(config.Write)})
	}
	return out, nil
}

func bookObject(b book) map[string]any {
	name := b.coll.DisplayName
	if name == "" {
		name = b.coll.Name
	}
	return map[string]any{"id": bookJID(b.coll.ID), "name": name, "description": nil, "sortOrder": 0,
		"isDefault": b.coll.Name == storage.DefaultAddressBook, "isSubscribed": true, "shareWith": nil,
		"myRights": map[string]any{"mayRead": true, "mayWrite": b.write, "mayShare": false, "mayDelete": false}}
}

func booksState(list []book) string {
	var sb strings.Builder
	for _, b := range list {
		sb.WriteString(b.coll.ID + "\x00" + b.coll.Name + "\x00" + b.coll.DisplayName + "\x01")
	}
	return hashState(sb.String())
}

func addressBookGet(c *call, raw json.RawMessage) (any, error) {
	var args getArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.books(a)
	if err != nil {
		return nil, err
	}
	out, notFound := []any{}, []string{}
	if args.IDs == nil {
		for _, b := range list {
			out = append(out, props(bookObject(b), args.Properties))
		}
	} else {
		for _, id := range *args.IDs {
			i := indexOfBook(list, id)
			if i < 0 {
				notFound = append(notFound, id)
				continue
			}
			out = append(out, props(bookObject(list[i]), args.Properties))
		}
	}
	return map[string]any{"accountId": a.id(), "state": booksState(list), "list": out, "notFound": notFound}, nil
}

func indexOfBook(list []book, id string) int {
	for i, b := range list {
		if bookJID(b.coll.ID) == id {
			return i
		}
	}
	return -1
}

func addressBookChanges(c *call, raw json.RawMessage) (any, error) {
	var args changesArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.books(a)
	if err != nil {
		return nil, err
	}
	now := booksState(list)
	if args.SinceState != now {
		// Which address books came and went isn't kept: programs read them
		// again (there are few).
		return nil, errCannotCalc
	}
	return changesResponse{AccountID: a.id(), OldState: now, NewState: now, Created: []string{}, Updated: []string{}, Destroyed: []string{}}, nil
}

func addressBookSet(c *call, raw json.RawMessage) (any, error) {
	var args setArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	if err := args.check(); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.books(a)
	if err != nil {
		return nil, err
	}
	state := booksState(list)
	if args.IfInState != nil && *args.IfInState != state {
		return nil, &methodError{Type: "stateMismatch"}
	}
	r := newSetResponse(a.id(), state)
	r.NewState = state
	no := forbidden("Address books are added and removed in the mailbox's settings or a contacts program.")
	for cid := range args.Create {
		r.NotCreated[cid] = no
	}
	for id := range args.Update {
		r.NotUpdated[id] = no
	}
	for _, id := range args.Destroy {
		r.NotDestroyed[id] = no
	}
	return r, nil
}

// cardsState is the state of an account's cards: the epoch, then each
// address book's id and change counter.
func cardsState(list []book) string {
	if len(list) == 0 {
		return "c0"
	}
	parts := []string{"c" + strconv.FormatInt(list[0].coll.Epoch, 36)}
	for _, b := range list {
		parts = append(parts, b.coll.ID+":"+strconv.FormatInt(b.coll.Seq, 36))
	}
	return strings.Join(parts, ".")
}

func parseCardsState(s string) (epoch int64, seqs map[string]int64, ok bool) {
	parts := strings.Split(s, ".")
	if len(parts) == 0 || !strings.HasPrefix(parts[0], "c") {
		return 0, nil, false
	}
	epoch, err := strconv.ParseInt(parts[0][1:], 36, 64)
	if err != nil {
		return 0, nil, false
	}
	seqs = map[string]int64{}
	for _, p := range parts[1:] {
		id, n, found := strings.Cut(p, ":")
		v, err := strconv.ParseInt(n, 36, 64)
		if !found || err != nil {
			return 0, nil, false
		}
		seqs[id] = v
	}
	return epoch, seqs, true
}

// aCard is a card with what it was read from.
type aCard struct {
	obj  storage.DAVObject
	book book
	card vcard.Card
	js   map[string]any
}

func (c *call) readCard(b book, o storage.DAVObject) (aCard, bool) {
	data, err := c.h.o.Backend.Store().ReadDAVObject(o)
	if err != nil {
		return aCard{}, false
	}
	card, err := davobj.DecodeCard(data)
	if err != nil {
		return aCard{}, false
	}
	js := cardToJS(card)
	js["id"] = cardJID(o.ID)
	js["addressBookIds"] = map[string]any{bookJID(b.coll.ID): true}
	if _, ok := js["updated"]; !ok {
		js["updated"] = o.Modified.UTC().Format("2006-01-02T15:04:05Z")
	}
	return aCard{obj: o, book: b, card: card, js: js}, true
}

// cards lists the cards of the books (all when ids is nil).
func (c *call) cards(list []book, ids map[string]bool) ([]aCard, error) {
	st := c.h.o.Backend.Store()
	var out []aCard
	for _, b := range list {
		objs, err := st.DAVObjects(c.ctx, b.coll, 0, 0)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if o.Component != davobj.CompCard || ids != nil && !ids[cardJID(o.ID)] {
				continue
			}
			if card, ok := c.readCard(b, o); ok {
				out = append(out, card)
			}
		}
	}
	return out, nil
}

func contactCardGet(c *call, raw json.RawMessage) (any, error) {
	var args getArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.books(a)
	if err != nil {
		return nil, err
	}
	var want map[string]bool
	if args.IDs != nil {
		if len(*args.IDs) > maxObjectsInGet {
			return nil, &methodError{Type: "requestTooLarge", Description: "at most " + strconv.Itoa(maxObjectsInGet) + " ids in one /get"}
		}
		want = map[string]bool{}
		for _, id := range *args.IDs {
			want[c.resolveID(id)] = true
		}
	}
	found, err := c.cards(list, want)
	if err != nil {
		return nil, err
	}
	out, notFound := []any{}, []string{}
	seen := map[string]bool{}
	for _, k := range found {
		out = append(out, props(k.js, args.Properties))
		seen[cardJID(k.obj.ID)] = true
	}
	if args.IDs != nil {
		for _, id := range *args.IDs {
			if !seen[c.resolveID(id)] {
				notFound = append(notFound, id)
			}
		}
	}
	return map[string]any{"accountId": a.id(), "state": cardsState(list), "list": out, "notFound": notFound}, nil
}

func contactCardChanges(c *call, raw json.RawMessage) (any, error) {
	var args changesArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.books(a)
	if err != nil {
		return nil, err
	}
	now := cardsState(list)
	epoch, seqs, ok := parseCardsState(args.SinceState)
	if !ok {
		return nil, errCannotCalc
	}
	if len(list) > 0 && epoch != list[0].coll.Epoch {
		return nil, errCannotCalc
	}
	current := map[string]bool{}
	for _, b := range list {
		current[b.coll.ID] = true
	}
	for id := range seqs {
		if !current[id] {
			// An address book is gone: which cards were in it isn't kept.
			return nil, errCannotCalc
		}
	}
	resp := changesResponse{AccountID: a.id(), OldState: args.SinceState, NewState: now, Created: []string{}, Updated: []string{}, Destroyed: []string{}}
	st := c.h.o.Backend.Store()
	for _, b := range list {
		since := seqs[b.coll.ID] // 0 for an address book that is new
		changed, deleted, err := st.DAVObjectChanges(c.ctx, b.coll, since)
		if errors.Is(err, storage.ErrInvalidSyncToken) {
			return nil, errCannotCalc
		} else if err != nil {
			return nil, err
		}
		for _, o := range changed {
			if o.Component != davobj.CompCard {
				continue
			}
			if o.CreatedSeq > since {
				resp.Created = append(resp.Created, cardJID(o.ID))
			} else {
				resp.Updated = append(resp.Updated, cardJID(o.ID))
			}
		}
		for _, id := range deleted {
			resp.Destroyed = append(resp.Destroyed, cardJID(id))
		}
	}
	if args.MaxChanges != nil && *args.MaxChanges > 0 && len(resp.Created)+len(resp.Updated)+len(resp.Destroyed) > *args.MaxChanges {
		return nil, errCannotCalc
	}
	return resp, nil
}

// searchText is what a text filter looks in: names, nicknames,
// organisations, titles, addresses, numbers and notes.
func searchText(js map[string]any) string {
	var sb strings.Builder
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			sb.WriteString(strings.ToLower(x))
			sb.WriteByte(' ')
		case map[string]any:
			for k, y := range x {
				if k != "@type" && k != "kind" && k != "contexts" && k != "features" {
					walk(y)
				}
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		}
	}
	for _, k := range []string{"name", "nicknames", "organizations", "titles", "emails", "phones", "addresses", "notes"} {
		walk(js[k])
	}
	return sb.String()
}

func nameText(js map[string]any) string {
	var sb strings.Builder
	n := obj(js["name"])
	sb.WriteString(strings.ToLower(str(n["full"])) + " ")
	comps, _ := n["components"].([]any)
	for _, c := range comps {
		sb.WriteString(strings.ToLower(str(obj(c)["value"])) + " ")
	}
	for _, v := range obj(js["nicknames"]) {
		sb.WriteString(strings.ToLower(str(obj(v)["name"])) + " ")
	}
	return sb.String()
}

func listText(js map[string]any, key, field string) string {
	var sb strings.Builder
	for _, v := range obj(js[key]) {
		sb.WriteString(strings.ToLower(str(obj(v)[field])) + " ")
	}
	return sb.String()
}

func nameComponent(js map[string]any, kind string) string {
	comps, _ := obj(js["name"])["components"].([]any)
	for _, c := range comps {
		if str(obj(c)["kind"]) == kind {
			return strings.ToLower(str(obj(c)["value"]))
		}
	}
	return ""
}

type cardFilter struct {
	Operator      string       `json:"operator"`
	Conditions    []cardFilter `json:"conditions"`
	InAddressBook *string      `json:"inAddressBook"`
	UID           *string      `json:"uid"`
	Text          *string      `json:"text"`
	Name          *string      `json:"name"`
	Email         *string      `json:"email"`
	Phone         *string      `json:"phone"`
	Kind          *string      `json:"kind"`
}

func (f cardFilter) match(k aCard) bool {
	if f.Operator != "" {
		switch f.Operator {
		case "AND":
			for _, c := range f.Conditions {
				if !c.match(k) {
					return false
				}
			}
			return true
		case "OR":
			for _, c := range f.Conditions {
				if c.match(k) {
					return true
				}
			}
			return false
		case "NOT":
			for _, c := range f.Conditions {
				if c.match(k) {
					return false
				}
			}
			return true
		}
		return false
	}
	has := func(text string, q *string) bool {
		return q == nil || strings.Contains(text, strings.ToLower(strings.TrimSpace(*q)))
	}
	if f.InAddressBook != nil && bookJID(k.book.coll.ID) != *f.InAddressBook {
		return false
	}
	if f.UID != nil && str(k.js["uid"]) != *f.UID {
		return false
	}
	if f.Kind != nil && str(k.js["kind"]) != *f.Kind {
		return false
	}
	return has(searchText(k.js), f.Text) && has(nameText(k.js), f.Name) && has(listText(k.js, "emails", "address"), f.Email) &&
		has(listText(k.js, "phones", "number"), f.Phone)
}

type cardSort struct {
	Property    string `json:"property"`
	IsAscending *bool  `json:"isAscending"`
}

func contactCardQuery(c *call, raw json.RawMessage) (any, error) {
	var args struct {
		AccountID      string      `json:"accountId"`
		Filter         *cardFilter `json:"filter"`
		Sort           []cardSort  `json:"sort"`
		Position       int         `json:"position"`
		Anchor         *string     `json:"anchor"`
		AnchorOffset   int         `json:"anchorOffset"`
		Limit          *int        `json:"limit"`
		CalculateTotal bool        `json:"calculateTotal"`
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	for _, s := range args.Sort {
		switch s.Property {
		case "created", "updated", "name/given", "name/surname", "name/surname2":
		default:
			return nil, &methodError{Type: "unsupportedSort", Description: "sorting by " + cut(s.Property, 50) + " is not supported"}
		}
	}
	list, err := c.books(a)
	if err != nil {
		return nil, err
	}
	all, err := c.cards(list, nil)
	if err != nil {
		return nil, err
	}
	var hits []aCard
	for _, k := range all {
		if args.Filter == nil || args.Filter.match(k) {
			hits = append(hits, k)
		}
	}
	key := func(k aCard, prop string) string {
		switch prop {
		case "created":
			return strconv.FormatInt(k.obj.CreatedSeq, 36) + k.obj.ID
		case "updated":
			return str(k.js["updated"])
		case "name/given":
			return nameComponent(k.js, "given")
		case "name/surname":
			return nameComponent(k.js, "surname")
		case "name/surname2":
			return nameComponent(k.js, "surname2")
		}
		return ""
	}
	sort.SliceStable(hits, func(i, j int) bool {
		for _, s := range args.Sort {
			ki, kj := key(hits[i], s.Property), key(hits[j], s.Property)
			if ki == kj {
				continue
			}
			if s.IsAscending != nil && !*s.IsAscending {
				return ki > kj
			}
			return ki < kj
		}
		return hits[i].obj.ID < hits[j].obj.ID
	})
	ids := make([]string, len(hits))
	for i, k := range hits {
		ids[i] = cardJID(k.obj.ID)
	}
	pos := args.Position
	if args.Anchor != nil {
		found := -1
		for i, id := range ids {
			if id == *args.Anchor {
				found = i
			}
		}
		if found < 0 {
			return nil, &methodError{Type: "anchorNotFound"}
		}
		pos = max(found+args.AnchorOffset, 0)
	} else if pos < 0 {
		pos = max(len(ids)+pos, 0)
	}
	pos = min(pos, len(ids))
	end := len(ids)
	if args.Limit != nil && *args.Limit >= 0 && pos+*args.Limit < end {
		end = pos + *args.Limit
	}
	out := map[string]any{"accountId": a.id(), "queryState": cardsState(list), "canCalculateChanges": false,
		"position": pos, "ids": ids[pos:end]}
	if args.CalculateTotal {
		out["total"] = len(ids)
	}
	return out, nil
}

// applyPatch applies a JMAP PatchObject (RFC 8620 section 5.3): each key a
// path of properties ("/" between them, ~1 for "/" and ~0 for "~" within
// one), each value set there, or null to remove it.
func applyPatch(target map[string]any, patch map[string]json.RawMessage) string {
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		var v any
		if err := json.Unmarshal(patch[k], &v); err != nil {
			return k
		}
		path := strings.Split(k, "/")
		for i := range path {
			path[i] = strings.ReplaceAll(strings.ReplaceAll(path[i], "~1", "/"), "~0", "~")
		}
		m := target
		for _, p := range path[:len(path)-1] {
			next, ok := m[p].(map[string]any)
			if !ok {
				return k
			}
			m = next
		}
		last := path[len(path)-1]
		if v == nil {
			delete(m, last)
		} else {
			m[last] = v
		}
	}
	return ""
}

var cardNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,200}$`)

func newCardUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b) + "@ownmail"
}

func encodeCard(card vcard.Card) ([]byte, davobj.Info, error) {
	if card.Value(vcard.FieldVersion) == "4.0" {
		vcard.ToV4(card)
	}
	var buf bytes.Buffer
	if err := vcard.NewEncoder(&buf).Encode(card); err != nil {
		return nil, davobj.Info{}, err
	}
	info, _, err := davobj.ParseCard(buf.Bytes())
	return buf.Bytes(), info, err
}

func storeError(err error) *setError {
	switch {
	case errors.Is(err, storage.ErrOverQuota):
		return &setError{Type: "overQuota", Description: "The mailbox is full."}
	case errors.Is(err, storage.ErrTooManyObjects):
		return &setError{Type: "overQuota", Description: "The address book holds as many contacts as it can."}
	case errors.Is(err, storage.ErrPrecondition):
		return &setError{Type: "stateMismatch", Description: "The contact was changed meanwhile."}
	}
	var uc *storage.UIDConflictError
	if errors.As(err, &uc) {
		return invalidProps("another contact in the address book has this uid", "uid")
	}
	return nil
}

// targetBook reads the addressBookIds of a card: exactly one writable
// address book of the account.
func targetBook(c *call, list []book, v any) (book, *setError) {
	ids := obj(v)
	if len(ids) != 1 {
		return book{}, invalidProps("a contact is in exactly one address book", "addressBookIds")
	}
	for id, on := range ids {
		i := indexOfBook(list, c.resolveID(id))
		if on != true || i < 0 {
			return book{}, invalidProps("there is no such address book", "addressBookIds")
		}
		if !list[i].write {
			return book{}, forbidden("This address book may only be read.")
		}
		return list[i], nil
	}
	return book{}, invalidProps("a contact is in exactly one address book", "addressBookIds")
}

func contactCardSet(c *call, raw json.RawMessage) (any, error) {
	var args setArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	if err := args.check(); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	list, err := c.books(a)
	if err != nil {
		return nil, err
	}
	old := cardsState(list)
	if args.IfInState != nil && *args.IfInState != old {
		return nil, &methodError{Type: "stateMismatch"}
	}
	r := newSetResponse(a.id(), old)
	st := c.h.o.Backend.Store()
	defaultBook := -1
	for i, b := range list {
		if b.coll.Name == storage.DefaultAddressBook || defaultBook < 0 {
			defaultBook = i
		}
	}

	for cid, rawCard := range args.Create {
		var js map[string]any
		if err := json.Unmarshal(rawCard, &js); err != nil || js == nil {
			r.NotCreated[cid] = invalidProps("the contact is not a JSON object")
			continue
		}
		if _, ok := js["id"]; ok {
			r.NotCreated[cid] = invalidProps("id is given by the server", "id")
			continue
		}
		var b book
		if v, ok := js["addressBookIds"]; ok {
			var se *setError
			if b, se = targetBook(c, list, v); se != nil {
				r.NotCreated[cid] = se
				continue
			}
		} else if defaultBook >= 0 && list[defaultBook].write {
			b = list[defaultBook]
		} else {
			r.NotCreated[cid] = forbidden("This account's address books may only be read.")
			continue
		}
		delete(js, "addressBookIds")
		uid := str(js["uid"])
		if uid == "" {
			uid = newCardUID()
			js["uid"] = uid
		}
		card := vcard.Card{}
		card.SetValue(vcard.FieldVersion, "3.0")
		card.SetValue(vcard.FieldUID, uid)
		if msg := jsToCard(js, card); msg != "" {
			r.NotCreated[cid] = invalidProps(msg)
			continue
		}
		data, info, err := encodeCard(card)
		if err != nil {
			r.NotCreated[cid] = invalidProps("the contact can't be stored: " + cut(err.Error(), 100))
			continue
		}
		name := uid + ".vcf"
		if !cardNameRe.MatchString(name) {
			name = newCardUID() + ".vcf"
		}
		o, _, err := st.PutDAVObject(c.ctx, b.coll, name, data, info, storage.PutCondition{IfNoneMatch: []string{"*"}})
		if err != nil {
			if se := storeError(err); se != nil {
				r.NotCreated[cid] = se
				continue
			}
			return nil, err
		}
		id := cardJID(o.ID)
		c.created[cid] = id
		r.Created[cid] = map[string]any{"id": id, "uid": uid}
	}

	var existing map[string]aCard
	load := func() error {
		if existing != nil {
			return nil
		}
		all, err := c.cards(list, nil)
		if err != nil {
			return err
		}
		existing = map[string]aCard{}
		for _, k := range all {
			existing[cardJID(k.obj.ID)] = k
		}
		return nil
	}

	for rawID, patch := range args.Update {
		id := c.resolveID(rawID)
		if err := load(); err != nil {
			return nil, err
		}
		k, ok := existing[id]
		if !ok {
			r.NotUpdated[rawID] = notFound()
			continue
		}
		if !k.book.write {
			r.NotUpdated[rawID] = forbidden("This address book may only be read.")
			continue
		}
		js := k.js
		if bad := applyPatch(js, patch); bad != "" {
			r.NotUpdated[rawID] = invalidProps("the change can't be applied", bad)
			continue
		}
		if str(js["id"]) != id {
			r.NotUpdated[rawID] = invalidProps("id can't be changed", "id")
			continue
		}
		if str(js["uid"]) != k.card.Value(vcard.FieldUID) {
			r.NotUpdated[rawID] = invalidProps("uid can't be changed", "uid")
			continue
		}
		to, se := targetBook(c, list, js["addressBookIds"])
		if se != nil {
			r.NotUpdated[rawID] = se
			continue
		}
		delete(js, "id")
		delete(js, "addressBookIds")
		card := k.card
		if msg := jsToCard(js, card); msg != "" {
			r.NotUpdated[rawID] = invalidProps(msg)
			continue
		}
		card.SetValue(vcard.FieldRevision, c.h.o.Now().UTC().Format("20060102T150405Z"))
		data, info, err := encodeCard(card)
		if err != nil {
			r.NotUpdated[rawID] = invalidProps("the contact can't be stored: " + cut(err.Error(), 100))
			continue
		}
		if to.coll.ID == k.book.coll.ID {
			_, _, err = st.PutDAVObject(c.ctx, to.coll, k.obj.Name, data, info, storage.PutCondition{IfMatch: []string{k.obj.ETag()}})
		} else {
			// Moving to another address book: stored there, then removed
			// here. The card gets the id of its new place.
			var moved storage.DAVObject
			moved, _, err = st.PutDAVObject(c.ctx, to.coll, k.obj.Name, data, info, storage.PutCondition{IfNoneMatch: []string{"*"}})
			if err == nil {
				err = st.DeleteDAVObject(c.ctx, k.book.coll, k.obj.Name, storage.PutCondition{IfMatch: []string{k.obj.ETag()}})
				if err == nil {
					r.Updated[rawID] = map[string]any{"id": cardJID(moved.ID)}
					continue
				}
			}
		}
		if err != nil {
			if se := storeError(err); se != nil {
				r.NotUpdated[rawID] = se
				continue
			}
			return nil, err
		}
		r.Updated[rawID] = nil
	}

	for _, rawID := range args.Destroy {
		id := c.resolveID(rawID)
		if err := load(); err != nil {
			return nil, err
		}
		k, ok := existing[id]
		if !ok {
			r.NotDestroyed[rawID] = notFound()
			continue
		}
		if !k.book.write {
			r.NotDestroyed[rawID] = forbidden("This address book may only be read.")
			continue
		}
		if err := st.DeleteDAVObject(c.ctx, k.book.coll, k.obj.Name, storage.PutCondition{}); err != nil {
			if errors.Is(err, storage.ErrNoObject) {
				r.NotDestroyed[rawID] = notFound()
				continue
			}
			return nil, err
		}
		r.Destroyed = append(r.Destroyed, rawID)
	}

	after, err := c.books(a)
	if err != nil {
		return nil, err
	}
	r.NewState = cardsState(after)
	return r, nil
}

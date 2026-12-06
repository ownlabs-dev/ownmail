package jmap

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Mailboxes are the folders of a mailbox. Folder names are paths ("a/b");
// a folder whose parent path is a folder too is its child, others are at
// the top with their whole name.

func roleOf(f storage.Folder) string {
	if f.Name == storage.Inbox {
		return "inbox"
	}
	switch f.SpecialUse {
	case storage.SpecialSent:
		return "sent"
	case storage.SpecialDrafts:
		return "drafts"
	case storage.SpecialTrash:
		return "trash"
	case storage.SpecialJunk:
		return "junk"
	case storage.SpecialArchive:
		return "archive"
	}
	return ""
}

var roleOrder = map[string]int{"inbox": 1, "drafts": 2, "sent": 3, "archive": 4, "junk": 5, "trash": 6}

// folderView is a folder with its place in the tree.
type folderView struct {
	storage.MailFolder
	parent string // folder row id, "" at the top
	name   string // the last part, or the whole name at the top
}

func folderTree(list []storage.MailFolder) []folderView {
	byName := map[string]string{}
	for _, f := range list {
		byName[f.Name] = f.ID
	}
	out := make([]folderView, len(list))
	for i, f := range list {
		v := folderView{MailFolder: f, name: f.Name}
		if j := strings.LastIndex(f.Name, storage.Separator); j > 0 {
			if p, ok := byName[f.Name[:j]]; ok {
				v.parent, v.name = p, f.Name[j+1:]
			}
		}
		out[i] = v
	}
	return out
}

func (c *call) folders(a account) ([]folderView, error) {
	list, err := c.h.o.Backend.Store().MailFolders(c.ctx, a.sid(), a.reader)
	if err != nil {
		return nil, err
	}
	return folderTree(list), nil
}

func findFolder(list []folderView, jid string) (folderView, bool) {
	row, ok := folderRow(jid)
	if !ok {
		return folderView{}, false
	}
	for _, f := range list {
		if f.ID == row {
			return f, true
		}
	}
	return folderView{}, false
}

// threadCounts counts the conversations per folder (all, unread).
func (c *call) threadCounts(a account) (map[string][2]int, error) {
	items, err := c.h.o.Backend.Store().QueryMail(c.ctx, a.sid(), storage.MailFilter{}, a.reader)
	if err != nil {
		return nil, err
	}
	type key struct{ folder, thread string }
	seen, unread := map[key]bool{}, map[key]bool{}
	for _, it := range items {
		k := key{it.FolderID, it.Thread}
		seen[k] = true
		if !it.HasFlag(storage.FlagSeen) {
			unread[k] = true
		}
	}
	out := map[string][2]int{}
	for k := range seen {
		v := out[k.folder]
		v[0]++
		if unread[k] {
			v[1]++
		}
		out[k.folder] = v
	}
	return out, nil
}

func (c *call) mailboxObject(a account, f folderView, threads map[string][2]int) map[string]any {
	role := roleOf(f.Folder)
	w := a.mayWrite()
	var parent any
	if f.parent != "" {
		parent = folderJID(f.parent)
	}
	var roleV any
	if role != "" {
		roleV = role
	}
	order := roleOrder[role]
	if order == 0 {
		order = 10
	}
	obj := map[string]any{
		"id":           folderJID(f.ID),
		"name":         f.name,
		"parentId":     parent,
		"role":         roleV,
		"sortOrder":    order,
		"totalEmails":  f.Messages,
		"unreadEmails": f.UnreadCount,
		"isSubscribed": f.Subscribed,
		"myRights": map[string]bool{
			"mayReadItems":   true,
			"mayAddItems":    w,
			"mayRemoveItems": w,
			"maySetSeen":     a.maySeen(),
			"maySetKeywords": w,
			"mayCreateChild": w,
			"mayRename":      w && f.Name != storage.Inbox,
			"mayDelete":      w && f.Name != storage.Inbox,
			"maySubmit":      a.own || a.rights.Has(config.SendAs) || a.rights.Has(config.SendOnBehalf),
		},
	}
	if threads != nil {
		t := threads[f.ID]
		obj["totalThreads"], obj["unreadThreads"] = t[0], t[1]
	}
	return obj
}

func wants(p *[]string, names ...string) bool {
	if p == nil {
		return true
	}
	for _, n := range names {
		if slices.Contains(*p, n) {
			return true
		}
	}
	return false
}

func mailboxGet(c *call, raw json.RawMessage) (any, error) {
	var args getArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	st, err := c.mailStateOf(a)
	if err != nil {
		return nil, err
	}
	list, err := c.folders(a)
	if err != nil {
		return nil, err
	}
	var threads map[string][2]int
	if wants(args.Properties, "totalThreads", "unreadThreads") {
		if threads, err = c.threadCounts(a); err != nil {
			return nil, err
		}
	}
	out := []any{}
	notFound := []string{}
	if args.IDs == nil {
		for _, f := range list {
			out = append(out, props(c.mailboxObject(a, f, threads), args.Properties))
		}
	} else {
		if len(*args.IDs) > maxObjectsInGet {
			return nil, errTooLarge
		}
		for _, id := range *args.IDs {
			id = c.resolveID(id)
			if f, ok := findFolder(list, id); ok {
				out = append(out, props(c.mailboxObject(a, f, threads), args.Properties))
			} else {
				notFound = append(notFound, id)
			}
		}
	}
	return map[string]any{"accountId": a.id(), "state": mailState(st), "list": out, "notFound": notFound}, nil
}

func mailboxChanges(c *call, raw json.RawMessage) (any, error) {
	var args changesArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	_, folders, res, err := c.changes(a, args)
	if err != nil {
		return nil, err
	}
	folders, more, seq, err := limitChanges(folders, args.MaxChanges)
	if err != nil {
		return nil, err
	}
	if more {
		st, _ := c.mailStateOf(a)
		st.ModSeq = seq
		res.NewState = mailState(st)
	}
	created, updated, destroyed := splitChanges(folders, folderJID)
	res.Created, res.Updated, res.Destroyed = created, updated, destroyed
	return map[string]any{"accountId": res.AccountID, "oldState": res.OldState, "newState": res.NewState,
		"hasMoreChanges": more, "created": created, "updated": updated, "destroyed": destroyed,
		"updatedProperties": nil}, nil
}

// changes reads the changes of an account's mail since a state.
func (c *call) changes(a account, args changesArgs) (msgs, folders []storage.MailChange, res changesResponse, err error) {
	st, err := c.mailStateOf(a)
	if err != nil {
		return nil, nil, res, err
	}
	since, ok := parseMailState(st, args.SinceState)
	if !ok {
		return nil, nil, res, errCannotCalc
	}
	msgs, folders, ok, err = c.h.o.Backend.Store().MailChanges(c.ctx, a.sid(), since)
	if err != nil {
		return nil, nil, res, err
	}
	if !ok {
		return nil, nil, res, errCannotCalc
	}
	res = changesResponse{AccountID: a.id(), OldState: args.SinceState, NewState: mailState(st)}
	return msgs, folders, res, nil
}

// splitChanges sorts changes into created, updated and destroyed ids.
func splitChanges(list []storage.MailChange, jid func(string) string) (created, updated, destroyed []string) {
	created, updated, destroyed = []string{}, []string{}, []string{}
	for _, ch := range list {
		switch {
		case ch.ThreadOnly:
		case ch.Gone:
			destroyed = append(destroyed, jid(ch.ID))
		case ch.Created:
			created = append(created, jid(ch.ID))
		default:
			updated = append(updated, jid(ch.ID))
		}
	}
	return created, updated, destroyed
}

type mailboxFilter struct {
	ParentID     *string `json:"parentId"`
	Name         *string `json:"name"`
	Role         *string `json:"role"`
	HasAnyRole   *bool   `json:"hasAnyRole"`
	IsSubscribed *bool   `json:"isSubscribed"`
	// operators
	Operator   string          `json:"operator"`
	Conditions []mailboxFilter `json:"conditions"`
}

func (f *mailboxFilter) match(v folderView) bool {
	if f.Operator != "" {
		switch f.Operator {
		case "AND":
			for i := range f.Conditions {
				if !f.Conditions[i].match(v) {
					return false
				}
			}
			return true
		case "OR":
			for i := range f.Conditions {
				if f.Conditions[i].match(v) {
					return true
				}
			}
			return false
		case "NOT":
			for i := range f.Conditions {
				if f.Conditions[i].match(v) {
					return false
				}
			}
			return true
		}
		return false
	}
	if f.ParentID != nil {
		want := ""
		if r, ok := folderRow(*f.ParentID); ok {
			want = r
		} else if *f.ParentID != "" {
			return false
		}
		if v.parent != want {
			return false
		}
	}
	if f.Name != nil && !strings.Contains(strings.ToLower(v.name), strings.ToLower(*f.Name)) {
		return false
	}
	role := roleOf(v.Folder)
	if f.Role != nil && role != *f.Role {
		return false
	}
	if f.HasAnyRole != nil && (role != "") != *f.HasAnyRole {
		return false
	}
	if f.IsSubscribed != nil && v.Subscribed != *f.IsSubscribed {
		return false
	}
	return true
}

type comparator struct {
	Property    string `json:"property"`
	IsAscending *bool  `json:"isAscending"`
	Collation   string `json:"collation"`
	Keyword     string `json:"keyword"`
}

func (cmp comparator) asc() bool { return cmp.IsAscending == nil || *cmp.IsAscending }

type queryArgs struct {
	AccountID      string          `json:"accountId"`
	Filter         json.RawMessage `json:"filter"`
	Sort           []comparator    `json:"sort"`
	Position       int             `json:"position"`
	Anchor         *string         `json:"anchor"`
	AnchorOffset   int             `json:"anchorOffset"`
	Limit          *int            `json:"limit"`
	CalculateTotal bool            `json:"calculateTotal"`
	// Email/query
	CollapseThreads bool `json:"collapseThreads"`
}

// window applies position, anchor and limit to ids.
func window(ids []string, args queryArgs) (out []string, position int, err error) {
	limit := defaultQueryLimit
	if args.Limit != nil {
		if *args.Limit < 0 {
			return nil, 0, errInvalidArgs("limit must not be negative")
		}
		limit = min(*args.Limit, maxQueryLimit)
	}
	pos := args.Position
	if args.Anchor != nil {
		i := slices.Index(ids, *args.Anchor)
		if i < 0 {
			return nil, 0, &methodError{Type: "anchorNotFound"}
		}
		pos = max(i+args.AnchorOffset, 0)
	} else if pos < 0 {
		pos = max(len(ids)+pos, 0)
	}
	if pos > len(ids) {
		pos = len(ids)
	}
	end := min(pos+limit, len(ids))
	return ids[pos:end], pos, nil
}

func mailboxQuery(c *call, raw json.RawMessage) (any, error) {
	var args queryArgs
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	var filter mailboxFilter
	if len(args.Filter) > 0 && string(args.Filter) != "null" {
		if err := json.Unmarshal(args.Filter, &filter); err != nil {
			return nil, &methodError{Type: "unsupportedFilter", Description: cut(err.Error(), 200)}
		}
	}
	st, err := c.mailStateOf(a)
	if err != nil {
		return nil, err
	}
	list, err := c.folders(a)
	if err != nil {
		return nil, err
	}
	var match []folderView
	for _, f := range list {
		if filter.match(f) {
			match = append(match, f)
		}
	}
	for _, s := range args.Sort {
		if s.Property != "sortOrder" && s.Property != "name" {
			return nil, &methodError{Type: "unsupportedSort", Description: s.Property}
		}
	}
	slices.SortStableFunc(match, func(x, y folderView) int {
		for _, s := range args.Sort {
			var d int
			switch s.Property {
			case "sortOrder":
				d = orderOf(x) - orderOf(y)
			case "name":
				d = strings.Compare(strings.ToLower(x.name), strings.ToLower(y.name))
			}
			if !s.asc() {
				d = -d
			}
			if d != 0 {
				return d
			}
		}
		return 0
	})
	ids := make([]string, len(match))
	for i, f := range match {
		ids[i] = folderJID(f.ID)
	}
	page, pos, err := window(ids, args)
	if err != nil {
		return nil, err
	}
	res := map[string]any{"accountId": a.id(), "queryState": mailState(st), "canCalculateChanges": false,
		"position": pos, "ids": page}
	if args.CalculateTotal {
		res["total"] = len(ids)
	}
	return res, nil
}

func orderOf(f folderView) int {
	if o := roleOrder[roleOf(f.Folder)]; o > 0 {
		return o
	}
	return 10
}

// mailboxProps are what Mailbox/set takes.
type mailboxProps struct {
	Name         *string          `json:"name"`
	ParentID     *json.RawMessage `json:"parentId"`
	Role         *json.RawMessage `json:"role"`
	SortOrder    *json.RawMessage `json:"sortOrder"`
	IsSubscribed *bool            `json:"isSubscribed"`
}

func mailboxSet(c *call, raw json.RawMessage) (any, error) {
	var args setArgs
	var extra struct {
		OnDestroyRemoveEmails bool `json:"onDestroyRemoveEmails"`
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	if err := decode(raw, &extra); err != nil {
		return nil, err
	}
	if err := args.check(); err != nil {
		return nil, err
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	store := c.h.o.Backend.Store()
	st, err := c.mailStateOf(a)
	if err != nil {
		return nil, err
	}
	old := mailState(st)
	if args.IfInState != nil && *args.IfInState != old {
		return nil, &methodError{Type: "stateMismatch"}
	}
	res := newSetResponse(a.id(), old)
	if (len(args.Create) > 0 || len(args.Update) > 0 || len(args.Destroy) > 0) && !a.mayWrite() {
		return nil, errAccountReadOnly
	}
	// parent resolves a parentId value to a folder name ("" for the top).
	parent := func(rawID *json.RawMessage, list []folderView) (string, *setError) {
		if rawID == nil || string(*rawID) == "null" {
			return "", nil
		}
		var id string
		if json.Unmarshal(*rawID, &id) != nil {
			return "", invalidProps("parentId must be an id or null", "parentId")
		}
		f, ok := findFolder(list, c.resolveID(id))
		if !ok {
			return "", invalidProps("there is no such parent", "parentId")
		}
		return f.Name, nil
	}
	checkName := func(n string) *setError {
		if n == "" || strings.Contains(n, storage.Separator) || len(n) > 255 {
			return invalidProps("the name must not be empty or contain /", "name")
		}
		return nil
	}
	// Parents created in the same request come first.
	order := createOrder(args.Create, func(raw json.RawMessage) string {
		var p struct {
			ParentID *string `json:"parentId"`
		}
		json.Unmarshal(raw, &p)
		if p.ParentID == nil {
			return ""
		}
		return *p.ParentID
	})
	for _, cid := range order {
		rawObj := args.Create[cid]
		var p mailboxProps
		if json.Unmarshal(rawObj, &p) != nil || p.Name == nil {
			res.NotCreated[cid] = invalidProps("name is required", "name")
			continue
		}
		if p.Role != nil && string(*p.Role) != "null" {
			res.NotCreated[cid] = invalidProps("roles cannot be given here", "role")
			continue
		}
		if e := checkName(*p.Name); e != nil {
			res.NotCreated[cid] = e
			continue
		}
		list, err := c.folders(a)
		if err != nil {
			return nil, err
		}
		pname, e := parent(p.ParentID, list)
		if e != nil {
			res.NotCreated[cid] = e
			continue
		}
		full := *p.Name
		if pname != "" {
			full = pname + storage.Separator + full
		}
		if a.own && reserved(full) {
			res.NotCreated[cid] = invalidProps("names under Shared/ with an address are kept for shared mailboxes", "name")
			continue
		}
		if err := store.CreateFolder(c.ctx, a.sid(), full); err != nil {
			res.NotCreated[cid] = folderSetError(err)
			continue
		}
		if p.IsSubscribed != nil && *p.IsSubscribed {
			store.SetSubscribed(c.ctx, a.sid(), full, true)
		}
		list, err = c.folders(a)
		if err != nil {
			return nil, err
		}
		for _, f := range list {
			if f.Name == full {
				c.created[cid] = folderJID(f.ID)
				res.Created[cid] = map[string]any{"id": folderJID(f.ID), "sortOrder": orderOf(f), "totalEmails": 0,
					"unreadEmails": 0, "totalThreads": 0, "unreadThreads": 0, "isSubscribed": f.Subscribed,
					"myRights": c.mailboxObject(a, f, nil)["myRights"]}
			}
		}
	}
	for id, patch := range args.Update {
		id = c.resolveID(id)
		list, err := c.folders(a)
		if err != nil {
			return nil, err
		}
		f, ok := findFolder(list, id)
		if !ok {
			res.NotUpdated[id] = notFound()
			continue
		}
		b, _ := json.Marshal(patch)
		var p mailboxProps
		if json.Unmarshal(b, &p) != nil {
			res.NotUpdated[id] = invalidProps("the changes are not valid")
			continue
		}
		if p.Role != nil {
			var r *string
			json.Unmarshal(*p.Role, &r)
			cur := roleOf(f.Folder)
			if (r == nil && cur != "") || (r != nil && *r != cur) {
				res.NotUpdated[id] = invalidProps("roles cannot be changed", "role")
				continue
			}
		}
		if p.Name != nil || p.ParentID != nil {
			name := f.name
			if p.Name != nil {
				if e := checkName(*p.Name); e != nil {
					res.NotUpdated[id] = e
					continue
				}
				name = *p.Name
			}
			pname := ""
			if p.ParentID != nil {
				var e *setError
				if pname, e = parent(p.ParentID, list); e != nil {
					res.NotUpdated[id] = e
					continue
				}
			} else if f.parent != "" {
				pf, _ := findFolder(list, folderJID(f.parent))
				pname = pf.Name
			}
			full := name
			if pname != "" {
				full = pname + storage.Separator + name
			}
			if full != f.Name {
				if f.Name == storage.Inbox {
					res.NotUpdated[id] = forbidden("the inbox cannot be renamed")
					continue
				}
				if a.own && reserved(full) {
					res.NotUpdated[id] = invalidProps("names under Shared/ with an address are kept for shared mailboxes", "name")
					continue
				}
				if err := store.RenameFolder(c.ctx, a.sid(), f.Name, full); err != nil {
					res.NotUpdated[id] = folderSetError(err)
					continue
				}
				f.Name = full
			}
		}
		if p.IsSubscribed != nil {
			if err := store.SetSubscribed(c.ctx, a.sid(), f.Name, *p.IsSubscribed); err != nil {
				res.NotUpdated[id] = folderSetError(err)
				continue
			}
		}
		res.Updated[id] = nil
	}
	for _, id := range args.Destroy {
		id = c.resolveID(id)
		list, err := c.folders(a)
		if err != nil {
			return nil, err
		}
		f, ok := findFolder(list, id)
		if !ok {
			res.NotDestroyed[id] = notFound()
			continue
		}
		if f.Name == storage.Inbox {
			res.NotDestroyed[id] = forbidden("the inbox cannot be deleted")
			continue
		}
		if slices.ContainsFunc(list, func(x folderView) bool { return x.parent == f.ID }) {
			res.NotDestroyed[id] = &setError{Type: "mailboxHasChild"}
			continue
		}
		if f.Messages > 0 && !extra.OnDestroyRemoveEmails {
			res.NotDestroyed[id] = &setError{Type: "mailboxHasEmail"}
			continue
		}
		if err := store.DeleteFolder(c.ctx, a.sid(), f.Name); err != nil {
			res.NotDestroyed[id] = folderSetError(err)
			continue
		}
		res.Destroyed = append(res.Destroyed, id)
	}
	if st, err = c.mailStateOf(a); err != nil {
		return nil, err
	}
	res.NewState = mailState(st)
	return res, nil
}

func folderSetError(err error) *setError {
	switch {
	case errors.Is(err, storage.ErrFolderExists):
		return invalidProps("a mailbox of that name exists already", "name")
	case errors.Is(err, storage.ErrInvalidName):
		return invalidProps("this name is not allowed", "name")
	case errors.Is(err, storage.ErrNoFolder):
		return notFound()
	}
	return &setError{Type: "serverFail"}
}

// reserved: own folders cannot be named like the folders IMAP shows for
// other mailboxes ("Shared/<address>/…").
func reserved(name string) bool {
	first, after, has := strings.Cut(name, "/")
	if !has || !strings.EqualFold(first, "Shared") {
		return false
	}
	addr, _, _ := strings.Cut(after, "/")
	return strings.Contains(addr, "@")
}

// createOrder sorts creation ids so that one referring to another
// ("#id", via ref) comes after it.
func createOrder(create map[string]json.RawMessage, ref func(json.RawMessage) string) []string {
	ids := slices.Sorted(maps.Keys(create))
	var out []string
	done := map[string]bool{}
	var visit func(id string, depth int)
	visit = func(id string, depth int) {
		if done[id] || depth > len(ids) {
			return
		}
		if r, ok := strings.CutPrefix(ref(create[id]), "#"); ok {
			if _, in := create[r]; in && r != id {
				visit(r, depth+1)
			}
		}
		if !done[id] {
			done[id] = true
			out = append(out, id)
		}
	}
	for _, id := range ids {
		visit(id, 0)
	}
	return out
}

package jmap

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/client"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Changing mail: keywords and the mailbox of Emails, new Emails written by
// the program (built by the server), imported messages, copies.

func storeSetError(err error) *setError {
	switch {
	case errors.Is(err, storage.ErrOverQuota):
		return &setError{Type: "overQuota", Description: "The mailbox is full."}
	case errors.Is(err, storage.ErrTooLarge):
		return &setError{Type: "tooLarge", Description: "The message is too large."}
	case errors.Is(err, storage.ErrInvalidFlag):
		return invalidProps("a keyword is not valid: use letters, digits and $_-. only", "keywords")
	case errors.Is(err, storage.ErrNoFolder), errors.Is(err, storage.ErrNoMessage):
		return notFound()
	}
	return &setError{Type: "serverFail", Description: "Something went wrong on the server."}
}

// diskFull tells whether the server is short of storage (nothing new is
// stored then, as IMAP APPEND).
func (c *call) diskFull() bool {
	free, err := c.h.o.Backend.Store().FreeBytes()
	return err == nil && free < 1<<30
}

func emailSet(c *call, raw json.RawMessage) (any, error) {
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
	return c.emailSetIn(a, args)
}

func (c *call) emailSetIn(a account, args setArgs) (*setResponse, error) {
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
	if (len(args.Create) > 0 || len(args.Destroy) > 0) && !a.mayWrite() {
		return nil, errAccountReadOnly
	}
	if len(args.Update) > 0 && !a.maySeen() {
		return nil, errAccountReadOnly
	}
	folders, err := c.folders(a)
	if err != nil {
		return nil, err
	}
	folderByRow := map[string]folderView{}
	for _, f := range folders {
		folderByRow[f.ID] = f
	}

	for _, cid := range slices.Sorted(maps.Keys(args.Create)) {
		rawObj := args.Create[cid]
		id, obj, e := c.createEmail(a, folders, rawObj)
		if e != nil {
			res.NotCreated[cid] = e
			continue
		}
		c.created[cid] = id
		res.Created[cid] = obj
	}

	// Updates.
	var rows []string
	for id := range args.Update {
		if r, ok := emailRow(c.resolveID(id)); ok {
			rows = append(rows, r)
		}
	}
	items, err := store.MailItems(c.ctx, a.sid(), rows, a.reader)
	if err != nil {
		return nil, err
	}
	byRow := map[string]storage.MailItem{}
	for _, it := range items {
		byRow[it.ID] = it
	}
	for _, id := range slices.Sorted(maps.Keys(args.Update)) {
		patch := args.Update[id]
		jid := c.resolveID(id)
		r, _ := emailRow(jid)
		it, ok := byRow[r]
		if !ok {
			res.NotUpdated[id] = notFound()
			continue
		}
		if e := c.updateEmail(a, it, folderByRow, patch); e != nil {
			res.NotUpdated[id] = e
			continue
		}
		res.Updated[jid] = nil
	}

	// Destroying.
	rows = rows[:0]
	for _, id := range args.Destroy {
		if r, ok := emailRow(c.resolveID(id)); ok {
			rows = append(rows, r)
		}
	}
	items, err = store.MailItems(c.ctx, a.sid(), rows, a.reader)
	if err != nil {
		return nil, err
	}
	byRow = map[string]storage.MailItem{}
	for _, it := range items {
		byRow[it.ID] = it
	}
	for _, id := range args.Destroy {
		jid := c.resolveID(id)
		r, _ := emailRow(jid)
		it, ok := byRow[r]
		if !ok {
			res.NotDestroyed[id] = notFound()
			continue
		}
		f, ok := folderByRow[it.FolderID]
		if !ok {
			res.NotDestroyed[id] = notFound()
			continue
		}
		removed, err := store.Remove(c.ctx, a.sid(), f.Name, []uint32{it.UID})
		if err != nil {
			res.NotDestroyed[id] = storeSetError(err)
			continue
		}
		if len(removed) == 0 {
			res.NotDestroyed[id] = notFound()
			continue
		}
		res.Destroyed = append(res.Destroyed, jid)
	}
	if st, err = c.mailStateOf(a); err != nil {
		return nil, err
	}
	res.NewState = mailState(st)
	return res, nil
}

// updateEmail changes an Email's keywords and mailbox.
func (c *call) updateEmail(a account, it storage.MailItem, folderByRow map[string]folderView, patch map[string]json.RawMessage) *setError {
	store := c.h.o.Backend.Store()
	kw := keywordsOf(it.Flags)
	boxes := map[string]bool{folderJID(it.FolderID): true}
	kwChanged, boxChanged := false, false
	for k, v := range patch {
		switch {
		case k == "keywords":
			var m map[string]bool
			if json.Unmarshal(v, &m) != nil {
				return invalidProps("keywords must be an object of true values", "keywords")
			}
			kw = map[string]bool{}
			for x, on := range m {
				if on {
					kw[strings.ToLower(x)] = true
				}
			}
			kwChanged = true
		case strings.HasPrefix(k, "keywords/"):
			x := strings.ToLower(unescapePointer(strings.TrimPrefix(k, "keywords/")))
			var on *bool
			if json.Unmarshal(v, &on) != nil || (on != nil && !*on) {
				return invalidProps("a keyword is set with true and removed with null", k)
			}
			if on == nil {
				delete(kw, x)
			} else {
				kw[x] = true
			}
			kwChanged = true
		case k == "mailboxIds":
			var m map[string]bool
			if json.Unmarshal(v, &m) != nil {
				return invalidProps("mailboxIds must be an object of true values", "mailboxIds")
			}
			boxes = map[string]bool{}
			for x, on := range m {
				if on {
					boxes[c.resolveID(x)] = true
				}
			}
			boxChanged = true
		case strings.HasPrefix(k, "mailboxIds/"):
			x := c.resolveID(unescapePointer(strings.TrimPrefix(k, "mailboxIds/")))
			var on *bool
			if json.Unmarshal(v, &on) != nil || (on != nil && !*on) {
				return invalidProps("a mailbox is added with true and removed with null", k)
			}
			if on == nil {
				delete(boxes, x)
			} else {
				boxes[x] = true
			}
			boxChanged = true
		default:
			return invalidProps("only keywords and mailboxIds can be changed", k)
		}
	}
	cur := folderByRow[it.FolderID]
	if kwChanged {
		next := flagsOf(kw, it.Flags)
		if !a.mayWrite() {
			// Read only in a shared mailbox: the own read state alone.
			before, after := keywordsOf(it.Flags), keywordsOf(next)
			delete(before, "$seen")
			delete(after, "$seen")
			if !maps.Equal(before, after) {
				return forbidden("you may only mark messages read or unread in this mailbox")
			}
		}
		if _, err := store.SetFlagsAs(c.ctx, a.sid(), cur.Name, []uint32{it.UID}, storage.FlagsReplace, next, a.reader); err != nil {
			return storeSetError(err)
		}
	}
	if boxChanged {
		if !a.mayWrite() {
			return forbidden("this mailbox is read only")
		}
		if len(boxes) == 0 {
			return invalidProps("an Email must be in a mailbox", "mailboxIds")
		}
		if len(boxes) > 1 {
			return &setError{Type: "tooManyMailboxes", Description: "an Email is in exactly one mailbox here"}
		}
		var to string
		for x := range boxes {
			to = x
		}
		if to != folderJID(it.FolderID) {
			r, _ := folderRow(to)
			dst, ok := folderByRow[r]
			if !ok {
				return invalidProps("there is no such mailbox", "mailboxIds")
			}
			if _, err := store.Move(c.ctx, a.sid(), cur.Name, []uint32{it.UID}, dst.Name); err != nil {
				return storeSetError(err)
			}
		}
	}
	return nil
}

func unescapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
}

// emailCreate are the properties a new Email takes.
type emailCreate struct {
	MailboxIDs map[string]bool `json:"mailboxIds"`
	Keywords   map[string]bool `json:"keywords"`
	ReceivedAt *string         `json:"receivedAt"`
	From       []emailAddress  `json:"from"`
	To         []emailAddress  `json:"to"`
	Cc         []emailAddress  `json:"cc"`
	Bcc        []emailAddress  `json:"bcc"`
	ReplyTo    []emailAddress  `json:"replyTo"`
	Subject    *string         `json:"subject"`
	InReplyTo  []string        `json:"inReplyTo"`
	References []string        `json:"references"`
	BodyValues map[string]struct {
		Value string `json:"value"`
	} `json:"bodyValues"`
	TextBody      []createPart    `json:"textBody"`
	HTMLBody      []createPart    `json:"htmlBody"`
	Attachments   []createPart    `json:"attachments"`
	BodyStructure json.RawMessage `json:"bodyStructure"`
}

type createPart struct {
	PartID      *string `json:"partId"`
	BlobID      *string `json:"blobId"`
	Type        string  `json:"type"`
	Name        *string `json:"name"`
	Disposition *string `json:"disposition"`
	Cid         *string `json:"cid"`
}

// allowedCreate are the properties Email/set create accepts.
var allowedCreate = map[string]bool{"mailboxIds": true, "keywords": true, "receivedAt": true, "from": true,
	"to": true, "cc": true, "bcc": true, "replyTo": true, "subject": true, "inReplyTo": true, "references": true,
	"bodyValues": true, "textBody": true, "htmlBody": true, "attachments": true, "sentAt": true,
	"messageId": true, "sender": true}

func addrList(list []emailAddress) []string {
	var out []string
	for _, a := range list {
		s := a.Email
		if a.Name != nil && *a.Name != "" {
			s = (&mailAddr{Name: *a.Name, Address: a.Email}).String()
		}
		out = append(out, s)
	}
	return out
}

// createEmail writes a new Email (a draft, usually) into a mailbox.
func (c *call) createEmail(a account, folders []folderView, raw json.RawMessage) (string, map[string]any, *setError) {
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil {
		return "", nil, invalidProps("the Email is not an object")
	}
	for k, v := range keys {
		if !allowedCreate[k] && string(v) != "null" {
			if k == "bodyStructure" {
				return "", nil, invalidProps("give textBody, htmlBody and attachments instead of bodyStructure", k)
			}
			return "", nil, invalidProps("this property cannot be set here", k)
		}
	}
	for _, k := range []string{"messageId", "sender", "sentAt"} {
		if v, ok := keys[k]; ok && string(v) != "null" {
			return "", nil, invalidProps("the server sets this itself", k)
		}
	}
	var e emailCreate
	if err := json.Unmarshal(raw, &e); err != nil {
		return "", nil, invalidProps("the Email is not valid: " + cut(err.Error(), 200))
	}
	var target folderView
	n := 0
	for id, on := range e.MailboxIDs {
		if !on {
			continue
		}
		n++
		f, ok := findFolder(folders, c.resolveID(id))
		if !ok {
			return "", nil, invalidProps("there is no such mailbox", "mailboxIds")
		}
		target = f
	}
	if n == 0 {
		return "", nil, invalidProps("an Email must be in a mailbox", "mailboxIds")
	}
	if n > 1 {
		return "", nil, &setError{Type: "tooManyMailboxes"}
	}
	d := client.Draft{To: addrList(e.To), Cc: addrList(e.Cc), Bcc: addrList(e.Bcc), ReplyTo: addrList(e.ReplyTo)}
	if e.Subject != nil {
		d.Subject = *e.Subject
	}
	if len(e.InReplyTo) > 0 {
		d.InReplyTo = e.InReplyTo[len(e.InReplyTo)-1]
	}
	d.References = e.References
	text := func(list []createPart, field string) (string, *setError) {
		var b strings.Builder
		for _, p := range list {
			if p.PartID == nil {
				return "", invalidProps("body parts name their value with partId", field)
			}
			v, ok := e.BodyValues[*p.PartID]
			if !ok {
				return "", invalidProps("there is no body value "+cut(*p.PartID, 50), field)
			}
			b.WriteString(v.Value)
		}
		return b.String(), nil
	}
	var se *setError
	if d.Text, se = text(e.TextBody, "textBody"); se != nil {
		return "", nil, se
	}
	if d.HTML, se = text(e.HTMLBody, "htmlBody"); se != nil {
		return "", nil, se
	}
	if d.Text == "" && d.HTML != "" {
		d.Text = client.HTMLText(d.HTML)
	}
	var atts []client.OutAttachment
	var total int64
	for _, p := range e.Attachments {
		if p.BlobID == nil {
			return "", nil, invalidProps("attachments name their content with blobId", "attachments")
		}
		b, err := c.h.readBlob(c.ctx, a, c.resolveID(*p.BlobID), client.MaxSendAttachmentBytes)
		if errors.Is(err, errTooBig) {
			return "", nil, &setError{Type: "tooLarge", Description: "The attachments are too large."}
		} else if err != nil {
			return "", nil, &setError{Type: "blobNotFound", Description: "There is no such file: " + cut(*p.BlobID, 50)}
		}
		total += int64(len(b.data))
		if total > client.MaxSendAttachmentBytes {
			return "", nil, &setError{Type: "tooLarge", Description: "The attachments are too large."}
		}
		att := client.OutAttachment{Filename: b.name, ContentType: b.typ, Data: b.data}
		if p.Name != nil {
			att.Filename = *p.Name
		}
		if p.Type != "" {
			att.ContentType = p.Type
		}
		atts = append(atts, att)
	}
	dir := c.s.dir
	from, sender, se := c.sender(a, e.From)
	if se != nil {
		return "", nil, se
	}
	msg, err := client.Compose(d, from, sender, atts, true, c.h.o.Now(), dir.Hostname(), dir.Limits().MaxRecipients)
	if err != nil {
		var ie *client.InvalidError
		if errors.As(err, &ie) {
			return "", nil, invalidProps(ie.Msg)
		}
		return "", nil, &setError{Type: "serverFail"}
	}
	if c.diskFull() {
		return "", nil, &setError{Type: "overQuota", Description: "The server is short of storage; try again later."}
	}
	flags := flagsOf(e.Keywords, nil)
	if _, err := storage.NormalizeFlags(flags); err != nil {
		return "", nil, invalidProps("a keyword is not valid", "keywords")
	}
	date := time.Time{}
	if e.ReceivedAt != nil {
		t, err := time.Parse(time.RFC3339, *e.ReceivedAt)
		if err != nil {
			return "", nil, invalidProps("receivedAt is a date in RFC 3339 form", "receivedAt")
		}
		date = t
	}
	return c.store(a, target, msg, flags, date)
}

// store appends a message and returns the Email's id and its created
// properties.
func (c *call) store(a account, f folderView, msg []byte, flags []string, date time.Time) (string, map[string]any, *setError) {
	store := c.h.o.Backend.Store()
	res, err := store.Append(c.ctx, a.sid(), f.Name, bytes.NewReader(msg), storage.AppendOptions{
		Flags: flags, Date: date, MaxSize: c.s.dir.Limits().MaxMessageBytes, Reader: a.reader,
	})
	if err != nil {
		return "", nil, storeSetError(err)
	}
	items, err := store.MailItemsByUID(c.ctx, a.sid(), f.Name, []uint32{res.UID}, a.reader)
	if err != nil || len(items) != 1 {
		return "", nil, &setError{Type: "serverFail"}
	}
	it := items[0]
	return emailJID(it.ID), map[string]any{"id": emailJID(it.ID), "blobId": blobOf(it.ID), "threadId": it.Thread, "size": it.Size}, nil
}

// sender decides the From of a new message for an account: the address
// given (one the signed-in mailbox may send as or on behalf of), else the
// account's own address when it may, else the signed-in one's. sender is
// the Sender field when sending on behalf.
func (c *call) sender(a account, from []emailAddress) (string, string, *setError) {
	dir, me := c.s.dir, c.s.me
	addr := ""
	switch len(from) {
	case 0:
		addr = a.box.Address
		if mode, _ := dir.SendMode(me, addr); mode == directory.SendDenied {
			addr = me.Address
		}
	case 1:
		addr = directory.Normalize(from[0].Email)
	default:
		return "", "", invalidProps("give one sender", "from")
	}
	mode, _ := dir.SendMode(me, addr)
	if mode == directory.SendDenied || !config.ValidAddress(addr) {
		return "", "", invalidProps("you may not send as this address", "from")
	}
	full := addr
	if len(from) == 1 && from[0].Name != nil && *from[0].Name != "" {
		full = (&mailAddr{Name: *from[0].Name, Address: addr}).String()
	}
	sender := ""
	if mode == directory.SendOnBehalfGrant {
		sender = me.Address
	}
	return full, sender, nil
}

// ---- import, copy, parse ----

func emailImport(c *call, raw json.RawMessage) (any, error) {
	var args struct {
		AccountID string  `json:"accountId"`
		IfInState *string `json:"ifInState"`
		Emails    map[string]struct {
			BlobID     string          `json:"blobId"`
			MailboxIDs map[string]bool `json:"mailboxIds"`
			Keywords   map[string]bool `json:"keywords"`
			ReceivedAt *string         `json:"receivedAt"`
		} `json:"emails"`
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	if len(args.Emails) > maxObjectsInSet {
		return nil, errTooLarge
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	if !a.mayWrite() {
		return nil, errAccountReadOnly
	}
	st, err := c.mailStateOf(a)
	if err != nil {
		return nil, err
	}
	old := mailState(st)
	if args.IfInState != nil && *args.IfInState != old {
		return nil, &methodError{Type: "stateMismatch"}
	}
	folders, err := c.folders(a)
	if err != nil {
		return nil, err
	}
	created, notCreated := map[string]any{}, map[string]*setError{}
	limit := c.s.dir.Limits().MaxMessageBytes
	if limit <= 0 {
		limit = maxUploadBytes
	}
	for _, cid := range slices.Sorted(maps.Keys(args.Emails)) {
		e := args.Emails[cid]
		var target folderView
		n := 0
		for id, on := range e.MailboxIDs {
			if on {
				n++
				f, ok := findFolder(folders, c.resolveID(id))
				if !ok {
					notCreated[cid] = invalidProps("there is no such mailbox", "mailboxIds")
				}
				target = f
			}
		}
		if notCreated[cid] != nil {
			continue
		}
		if n != 1 {
			notCreated[cid] = invalidProps("an Email is in exactly one mailbox here", "mailboxIds")
			continue
		}
		b, err := c.h.readBlob(c.ctx, a, c.resolveID(e.BlobID), limit)
		if errors.Is(err, errTooBig) {
			notCreated[cid] = &setError{Type: "tooLarge"}
			continue
		} else if err != nil {
			notCreated[cid] = &setError{Type: "blobNotFound"}
			continue
		}
		date := time.Time{}
		if e.ReceivedAt != nil {
			t, err := time.Parse(time.RFC3339, *e.ReceivedAt)
			if err != nil {
				notCreated[cid] = invalidProps("receivedAt is a date in RFC 3339 form", "receivedAt")
				continue
			}
			date = t
		}
		if c.diskFull() {
			notCreated[cid] = &setError{Type: "overQuota", Description: "The server is short of storage; try again later."}
			continue
		}
		id, obj, se := c.store(a, target, b.data, flagsOf(e.Keywords, nil), date)
		if se != nil {
			notCreated[cid] = se
			continue
		}
		c.created[cid] = id
		created[cid] = obj
	}
	if st, err = c.mailStateOf(a); err != nil {
		return nil, err
	}
	out := map[string]any{"accountId": a.id(), "oldState": old, "newState": mailState(st), "created": nil, "notCreated": nil}
	if len(created) > 0 {
		out["created"] = created
	}
	if len(notCreated) > 0 {
		out["notCreated"] = notCreated
	}
	return out, nil
}

func emailCopy(c *call, raw json.RawMessage) (any, error) {
	var args struct {
		FromAccountID            string  `json:"fromAccountId"`
		AccountID                string  `json:"accountId"`
		IfInState                *string `json:"ifInState"`
		OnSuccessDestroyOriginal bool    `json:"onSuccessDestroyOriginal"`
		Create                   map[string]struct {
			ID         string          `json:"id"`
			MailboxIDs map[string]bool `json:"mailboxIds"`
			Keywords   map[string]bool `json:"keywords"`
		} `json:"create"`
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	if len(args.Create) > maxObjectsInSet {
		return nil, errTooLarge
	}
	src, err := c.account(args.FromAccountID)
	if err != nil {
		return nil, err
	}
	dst, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	if src.id() == dst.id() {
		return nil, errInvalidArgs("fromAccountId and accountId must differ; use Email/set to move within an account")
	}
	if !dst.mayWrite() || (args.OnSuccessDestroyOriginal && !src.mayWrite()) {
		return nil, errAccountReadOnly
	}
	store := c.h.o.Backend.Store()
	st, err := c.mailStateOf(dst)
	if err != nil {
		return nil, err
	}
	old := mailState(st)
	if args.IfInState != nil && *args.IfInState != old {
		return nil, &methodError{Type: "stateMismatch"}
	}
	srcFolders, err := c.folders(src)
	if err != nil {
		return nil, err
	}
	dstFolders, err := c.folders(dst)
	if err != nil {
		return nil, err
	}
	created, notCreated := map[string]any{}, map[string]*setError{}
	var destroyed []string
	for _, cid := range slices.Sorted(maps.Keys(args.Create)) {
		e := args.Create[cid]
		row, ok := emailRow(c.resolveID(e.ID))
		var items []storage.MailItem
		if ok {
			items, err = store.MailItems(c.ctx, src.sid(), []string{row}, src.reader)
			if err != nil {
				return nil, err
			}
		}
		if len(items) != 1 {
			notCreated[cid] = notFound()
			continue
		}
		it := items[0]
		var target folderView
		n := 0
		for id, on := range e.MailboxIDs {
			if on {
				n++
				target, ok = findFolder(dstFolders, c.resolveID(id))
			}
		}
		if n != 1 || !ok {
			notCreated[cid] = invalidProps("an Email is in exactly one existing mailbox here", "mailboxIds")
			continue
		}
		from := ""
		for _, f := range srcFolders {
			if f.ID == it.FolderID {
				from = f.Name
			}
		}
		res, err := store.CopyAcross(c.ctx, src.sid(), from, []uint32{it.UID}, dst.sid(), target.Name,
			storage.CrossOptions{Move: args.OnSuccessDestroyOriginal, SrcReader: src.reader, DstReader: dst.reader})
		if err != nil {
			notCreated[cid] = storeSetError(err)
			continue
		}
		if len(res.Dest) != 1 {
			notCreated[cid] = notFound()
			continue
		}
		copies, err := store.MailItemsByUID(c.ctx, dst.sid(), target.Name, res.Dest, dst.reader)
		if err != nil || len(copies) != 1 {
			notCreated[cid] = &setError{Type: "serverFail"}
			continue
		}
		cp := copies[0]
		if e.Keywords != nil {
			store.SetFlagsAs(c.ctx, dst.sid(), target.Name, res.Dest, storage.FlagsReplace, flagsOf(e.Keywords, nil), dst.reader)
		}
		c.created[cid] = emailJID(cp.ID)
		created[cid] = map[string]any{"id": emailJID(cp.ID), "blobId": blobOf(cp.ID), "threadId": cp.Thread, "size": cp.Size}
		if args.OnSuccessDestroyOriginal {
			destroyed = append(destroyed, emailJID(it.ID))
		}
	}
	if st, err = c.mailStateOf(dst); err != nil {
		return nil, err
	}
	out := map[string]any{"fromAccountId": src.id(), "accountId": dst.id(), "oldState": old, "newState": mailState(st),
		"created": nil, "notCreated": nil}
	if len(created) > 0 {
		out["created"] = created
	}
	if len(notCreated) > 0 {
		out["notCreated"] = notCreated
	}
	if args.OnSuccessDestroyOriginal {
		sst, _ := c.mailStateOf(src)
		resp := newSetResponse(src.id(), mailState(sst))
		resp.NewState = mailState(sst)
		resp.OldState = nil
		resp.Destroyed = append(resp.Destroyed, destroyed...)
		b, _ := json.Marshal(resp)
		c.out = append(c.out, invocation{Name: "Email/set", Args: b, ID: c.id})
	}
	return out, nil
}

func emailParse(c *call, raw json.RawMessage) (any, error) {
	var args struct {
		emailGetArgs
		BlobIDs []string `json:"blobIds"`
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	if len(args.BlobIDs) > maxObjectsInGet {
		return nil, errTooLarge
	}
	a, err := c.account(args.AccountID)
	if err != nil {
		return nil, err
	}
	properties := []string{"messageId", "inReplyTo", "references", "sender", "from", "to", "cc", "bcc",
		"replyTo", "subject", "sentAt", "hasAttachment", "preview", "bodyValues", "textBody", "htmlBody", "attachments"}
	if args.Properties != nil {
		properties = *args.Properties
	}
	bodyProperties := defaultBodyProps
	if args.BodyProperties != nil {
		bodyProperties = *args.BodyProperties
	}
	valueLimit := maxBodyValueBytes
	if args.MaxBodyValueBytes > 0 {
		valueLimit = min(valueLimit, args.MaxBodyValueBytes)
	}
	parsed, notParsable, notFound := map[string]any{}, []string{}, []string{}
	for _, id := range args.BlobIDs {
		b, err := c.h.readBlob(c.ctx, a, id, maxScanBytes)
		if err != nil {
			notFound = append(notFound, id)
			continue
		}
		pm := parseMessage(bytes.NewReader(b.data), parseOpts{body: true, valueLimit: valueLimit})
		if !pm.headerOK {
			notParsable = append(notParsable, id)
			continue
		}
		obj := map[string]any{}
		for _, p := range properties {
			switch p {
			case "id", "mailboxIds", "keywords", "receivedAt", "threadId":
				obj[p] = nil
			case "blobId":
				obj[p] = id
			case "size":
				obj[p] = len(b.data)
			default:
				obj[p] = parsedProp("", pm, p, bodyProperties, args.emailGetArgs)
			}
		}
		parsed[id] = obj
	}
	return map[string]any{"accountId": a.id(), "parsed": parsed, "notParsable": notParsable, "notFound": notFound}, nil
}

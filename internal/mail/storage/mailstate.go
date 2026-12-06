package storage

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	gomessage "github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"

	"github.com/ownlabs-dev/ablage"

	"github.com/ownlabs-dev/ownmail/internal/mail/msgtext"
)

// Mail state for mail programs that keep a copy and ask what changed
// (JMAP, package jmap). Every mailbox has a counter, ModSeq, raised once by
// every write that changes its messages or folders; the rows the write
// changed carry the new value (and CreatedSeq when they were made), and
// deleted ones leave a mailGoneRec with it. "What changed since N" is then
// a plain query. The stamps are collected in changes while a write runs
// and applied in the same transaction (applyStamps), so every path that
// changes mail (SMTP, IMAP, the MCP endpoint, imports) is counted.
//
// Message and folder ids for mail programs are the row ids: moving a
// message keeps its row, so its id stays.
//
// Messages also keep a few header fields (sender, recipients, subject,
// date, Message-ID) and the id of their conversation (Thread), read once
// when they are stored. Rows from before are read by FillHeaders.

// Kinds of mailGoneRec.
const (
	goneEmail  = "email"
	goneFolder = "folder"
	// goneThread: a conversation ended while its messages stay (they were
	// shown alone until their header fields were read).
	goneThread = "thread"
)

// GoneRetention is how long deletions are remembered; a mail program that
// asks about an older state starts over.
const GoneRetention = 60 * 24 * time.Hour

// Bounds of the header fields kept.
const (
	maxKeptHeader = 998
	maxKeptList   = 2000
	maxRefs       = 50
)

// stamps of one mailbox in a write.
type stamps struct {
	msgs, newMsgs       map[string]bool
	folders, newFolders map[string]bool
	goneMsgs            map[string]string // id → thread
	goneFolders         map[string]bool
	goneThreads         []string // conversations that ended without a message going
}

func (ch *changes) stampsOf(sid string) *stamps {
	if ch.stamps == nil {
		ch.stamps = map[string]*stamps{}
	}
	st := ch.stamps[sid]
	if st == nil {
		st = &stamps{msgs: map[string]bool{}, newMsgs: map[string]bool{}, folders: map[string]bool{},
			newFolders: map[string]bool{}, goneMsgs: map[string]string{}, goneFolders: map[string]bool{}}
		ch.stamps[sid] = st
	}
	return st
}

// changedMsgs records messages (row ids) whose state changed.
func (ch *changes) changedMsgs(sid string, ids ...string) {
	st := ch.stampsOf(sid)
	for _, id := range ids {
		st.msgs[id] = true
	}
}

// newMsg records a message row that was made.
func (ch *changes) newMsg(sid, id string) {
	st := ch.stampsOf(sid)
	st.msgs[id], st.newMsgs[id] = true, true
}

// changedFolders records folders (row ids) whose state or counts changed.
func (ch *changes) changedFolders(sid string, ids ...string) {
	st := ch.stampsOf(sid)
	for _, id := range ids {
		st.folders[id] = true
	}
}

func (ch *changes) newFolder(sid, id string) {
	st := ch.stampsOf(sid)
	st.folders[id], st.newFolders[id] = true, true
}

func (ch *changes) goneMsg(sid, id, thread string) {
	if thread == "" {
		thread = "M" + id // as MailItem shows it
	}
	st := ch.stampsOf(sid)
	delete(st.msgs, id)
	if st.newMsgs[id] {
		// Made and removed in the same write: nobody saw it.
		delete(st.newMsgs, id)
		return
	}
	st.goneMsgs[id] = thread
}

func (ch *changes) goneFolderRow(sid, id string) {
	st := ch.stampsOf(sid)
	delete(st.folders, id)
	if st.newFolders[id] {
		delete(st.newFolders, id)
		return
	}
	st.goneFolders[id] = true
}

// applyStamps raises the ModSeq of every mailbox the write changed and
// stamps the rows, in the write's transaction.
func (s *Store) applyStamps(ctx context.Context, tx *repos, ch *changes) error {
	for _, sid := range slices.Sorted(maps.Keys(ch.stamps)) {
		st := ch.stamps[sid]
		if len(st.msgs)+len(st.folders)+len(st.goneMsgs)+len(st.goneFolders)+len(st.goneThreads) == 0 {
			continue
		}
		box, err := tx.mailboxes.Get(ctx, sid)
		if errors.Is(err, ablage.ErrNotFound) {
			continue // the mailbox was deleted in this write
		} else if err != nil {
			return err
		}
		if !slices.ContainsFunc(ch.list, func(c struct {
			storageID string
			Change
		}) bool {
			return c.storageID == sid
		}) {
			ch.add(sid, Change{Kind: StateChanged})
		}
		seq := box.ModSeq + 1
		if err := tx.mailboxes.Patch(ctx, sid, ablage.Row{"modseq": seq}); err != nil {
			return err
		}
		if err := stampRows(ctx, tx.messages, st.msgs, st.newMsgs, seq); err != nil {
			return err
		}
		if err := stampRows(ctx, tx.folders, st.folders, st.newFolders, seq); err != nil {
			return err
		}
		at := sec(s.now())
		for _, id := range slices.Sorted(maps.Keys(st.goneMsgs)) {
			if err := tx.mailGone.Create(ctx, &mailGoneRec{StorageID: sid, Kind: goneEmail, ItemID: id,
				Thread: st.goneMsgs[id], ModSeq: seq, At: at}); err != nil {
				return err
			}
		}
		for _, t := range st.goneThreads {
			if err := tx.mailGone.Create(ctx, &mailGoneRec{StorageID: sid, Kind: goneThread, Thread: t, ModSeq: seq, At: at}); err != nil {
				return err
			}
		}
		for _, id := range slices.Sorted(maps.Keys(st.goneFolders)) {
			if err := tx.mailGone.Create(ctx, &mailGoneRec{StorageID: sid, Kind: goneFolder, ItemID: id, ModSeq: seq, At: at}); err != nil {
				return err
			}
		}
	}
	return nil
}

// stampRows sets modseq of rows (and created_seq of new ones) to seq.
func stampRows[T any](ctx context.Context, repo *ablage.Repository[T], ids, created map[string]bool, seq int64) error {
	if len(ids) == 0 {
		return nil
	}
	list := slices.Sorted(maps.Keys(ids))
	for chunk := range slices.Chunk(list, 500) {
		if _, err := repo.UpdateWhere(ctx, ablage.In("id", chunk...), ablage.Row{"modseq": seq}); err != nil {
			return err
		}
	}
	if len(created) == 0 {
		return nil
	}
	list = slices.Sorted(maps.Keys(created))
	for chunk := range slices.Chunk(list, 500) {
		if _, err := repo.UpdateWhere(ctx, ablage.In("id", chunk...), ablage.Row{"created_seq": seq}); err != nil {
			return err
		}
	}
	return nil
}

// ---- header fields ----

// headerCols are the header fields a message row keeps.
type headerCols struct {
	Parsed  bool
	HdrID   string
	Thread  string
	Subject string
	FromHdr string
	ToHdr   string
	SentAt  time.Time
}

func hdrOf(r messageRec) headerCols {
	return headerCols{Parsed: r.Parsed, HdrID: r.HdrID, Thread: r.Thread, Subject: r.Subject, FromHdr: r.FromHdr, ToHdr: r.ToHdr, SentAt: r.SentAt}
}

func (h headerCols) set(r *messageRec) {
	r.Parsed, r.HdrID, r.Thread, r.Subject, r.FromHdr, r.ToHdr, r.SentAt = h.Parsed, h.HdrID, h.Thread, h.Subject, h.FromHdr, h.ToHdr, h.SentAt
}

func (h headerCols) row() ablage.Row {
	return ablage.Row{"parsed": h.Parsed, "hdr_id": h.HdrID, "thread": h.Thread, "subject": h.Subject,
		"from_hdr": h.FromHdr, "to_hdr": h.ToHdr, "sent_at": h.SentAt}
}

// parsedHeader is what readHeaderCols found, with the ids the message
// refers to (to find its conversation).
type parsedHeader struct {
	cols headerCols
	refs []string
}

// readHeaderFile reads the header fields of a stored message file.
func readHeaderFile(path string) parsedHeader {
	f, err := os.Open(path)
	if err != nil {
		return parsedHeader{cols: headerCols{Parsed: true}}
	}
	defer f.Close()
	return readHeaderCols(f)
}

// readHeaderCols reads the header of a message (untrusted: bounded by
// msgtext.ReadHeader, values cut).
func readHeaderCols(r io.Reader) parsedHeader {
	out := parsedHeader{cols: headerCols{Parsed: true}}
	th, _, err := msgtext.ReadHeader(r)
	if err != nil {
		return out
	}
	h := mail.Header{Header: gomessage.Header{Header: th}}
	if ids, err := h.MsgIDList("Message-Id"); err == nil && len(ids) > 0 && len(ids[0]) <= maxKeptHeader {
		out.cols.HdrID = ids[0]
	}
	out.cols.Subject = keptText(h, "Subject", maxKeptHeader)
	out.cols.FromHdr = keptText(h, "From", maxKeptList)
	to := keptText(h, "To", maxKeptList)
	if cc := keptText(h, "Cc", maxKeptList); cc != "" {
		to = cutText(strings.TrimPrefix(to+", "+cc, ", "), maxKeptList)
	}
	out.cols.ToHdr = to
	if t, err := h.Date(); err == nil && !t.IsZero() {
		out.cols.SentAt = t.UTC()
	}
	var refs []string
	if ids, err := h.MsgIDList("References"); err == nil {
		refs = ids
	}
	if ids, err := h.MsgIDList("In-Reply-To"); err == nil {
		refs = append(refs, ids...)
	}
	refs = slices.DeleteFunc(refs, func(s string) bool { return s == "" || len(s) > maxKeptHeader || s == out.cols.HdrID })
	if len(refs) > maxRefs {
		refs = refs[len(refs)-maxRefs:]
	}
	out.refs = refs
	return out
}

// keptText is a header field decoded to one line of valid UTF-8, cut.
func keptText(h mail.Header, key string, max int) string {
	v, err := h.Text(key)
	if err != nil {
		v = h.Get(key)
	}
	return cutText(strings.Join(strings.Fields(strings.ToValidUTF8(v, "�")), " "), max)
}

func cutText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// threadFor finds the conversation of a message in a mailbox: that of a
// message it refers to (References, In-Reply-To), else "" (a new one). A
// reply stored before the message it answers starts a conversation of its
// own.
func threadFor(ctx context.Context, tx *repos, sid string, p parsedHeader) (string, error) {
	if len(p.refs) > 0 {
		list, err := tx.messages.Find(ctx, ablage.Query{Where: ablage.And(ablage.Eq("storage_id", sid),
			ablage.In("hdr_id", p.refs...), ablage.Ne("thread", "")), Limit: 1})
		if err != nil {
			return "", err
		}
		if len(list) > 0 {
			return list[0].Thread, nil
		}
	}
	return "", nil
}

// newThreadID is the id of a new conversation.
func newThreadID() string { return "T" + randHex(12) }

// withHeader parses the header of a spooled message and finds its
// conversation, in a write.
func withHeader(ctx context.Context, tx *repos, sid string, p parsedHeader) (headerCols, error) {
	h := p.cols
	t, err := threadFor(ctx, tx, sid, p)
	if err != nil {
		return h, err
	}
	if t == "" {
		t = newThreadID()
	}
	h.Thread = t
	return h, nil
}

// FillHeaders reads the header fields of up to max messages stored before
// they were kept, oldest first (so replies find their conversation), and
// returns how many it read. Run it until it returns 0.
func (s *Store) FillHeaders(ctx context.Context, max int) (int, error) {
	recs, err := s.r.messages.Find(ctx, ablage.Query{Where: ablage.Eq("parsed", false),
		OrderBy: []ablage.Order{ablage.Asc("internal_date")}, Limit: max})
	if err != nil || len(recs) == 0 {
		return 0, err
	}
	type done struct {
		id, sid string
		p       parsedHeader
	}
	var list []done
	for _, r := range recs {
		list = append(list, done{r.ID, r.StorageID, readHeaderFile(s.messagePath(r.StorageID, r.File))})
	}
	err = s.write(ctx, func(tx *repos, ch *changes) error {
		for _, d := range list {
			cur, err := tx.messages.Get(ctx, d.id)
			if errors.Is(err, ablage.ErrNotFound) || (err == nil && cur.Parsed) {
				continue
			} else if err != nil {
				return err
			}
			h, err := withHeader(ctx, tx, d.sid, d.p)
			if err != nil {
				return err
			}
			if err := tx.messages.Patch(ctx, d.id, h.row()); err != nil {
				return err
			}
			ch.changedMsgs(d.sid, d.id)
			// The conversation it was shown in until now ends.
			st := ch.stampsOf(d.sid)
			st.goneThreads = append(st.goneThreads, "M"+d.id)
		}
		return nil
	})
	return len(list), err
}

func (s *Store) messagePath(sid, file string) string {
	return s.mailboxDir(sid) + string(os.PathSeparator) + file
}

// PruneMailGone forgets deletions older than GoneRetention and raises the
// mailboxes' GoneFloor accordingly.
func (s *Store) PruneMailGone(ctx context.Context) error {
	before := sec(s.now().Add(-GoneRetention))
	old, err := s.r.mailGone.Find(ctx, ablage.Query{Where: ablage.Lt("at", before), Limit: 10000})
	if err != nil || len(old) == 0 {
		return err
	}
	floor := map[string]int64{}
	var ids []string
	for _, g := range old {
		floor[g.StorageID] = max(floor[g.StorageID], g.ModSeq)
		ids = append(ids, g.ID)
	}
	return s.write(ctx, func(tx *repos, _ *changes) error {
		for sid, f := range floor {
			box, err := tx.mailboxes.Get(ctx, sid)
			if errors.Is(err, ablage.ErrNotFound) {
				continue
			} else if err != nil {
				return err
			}
			if f > box.GoneFloor {
				if err := tx.mailboxes.Patch(ctx, sid, ablage.Row{"gone_floor": f}); err != nil {
					return err
				}
			}
		}
		for chunk := range slices.Chunk(ids, 500) {
			if _, err := tx.mailGone.DeleteWhere(ctx, ablage.In("id", chunk...)); err != nil {
				return err
			}
		}
		return nil
	})
}

// ---- reading ----

// MailState is where a mailbox's changes stand.
type MailState struct {
	// Created tells this mailbox's mail apart from an earlier one with the
	// same storage id (deleted and made again).
	Created time.Time
	// ModSeq is the current change counter, GoneFloor the oldest one
	// changes can be told since.
	ModSeq    int64
	GoneFloor int64
	Epoch     int64
}

// MailStateOf returns where a mailbox's changes stand.
func (s *Store) MailStateOf(ctx context.Context, sid string) (MailState, error) {
	if err := s.ensure(ctx, sid); err != nil {
		return MailState{}, err
	}
	b, err := s.r.mailboxes.Get(ctx, sid)
	if err != nil {
		return MailState{}, err
	}
	return MailState{Created: b.Created, ModSeq: b.ModSeq, GoneFloor: b.GoneFloor, Epoch: b.Epoch}, nil
}

// MailItem is a message addressed by its id (its row), as mail programs
// that keep a copy see it.
type MailItem struct {
	Message
	ID         string
	FolderID   string
	Thread     string
	ModSeq     int64
	CreatedSeq int64
	// Header fields (HeaderKnown false: not read yet, see FillHeaders).
	HeaderKnown bool
	MessageID   string
	Subject     string
	From        string
	To          string // To and Cc
	SentAt      time.Time
}

func mailItems(ctx context.Context, tx *repos, sid, reader string, recs []messageRec) ([]MailItem, error) {
	msgs, err := loadMessages(ctx, tx, sid, reader, recs)
	if err != nil {
		return nil, err
	}
	out := make([]MailItem, len(recs))
	for i, r := range recs {
		thread := r.Thread
		if thread == "" {
			thread = "M" + r.ID // not read yet: a conversation of its own
		}
		out[i] = MailItem{Message: msgs[i], ID: r.ID, FolderID: r.FolderID, Thread: thread, ModSeq: r.ModSeq,
			CreatedSeq: r.CreatedSeq, HeaderKnown: r.Parsed, MessageID: r.HdrID, Subject: r.Subject, From: r.FromHdr,
			To: r.ToHdr, SentAt: r.SentAt}
	}
	return out, nil
}

// MailItems returns the messages of a mailbox with the given ids (those
// that exist), for reader (see SelectAs).
func (s *Store) MailItems(ctx context.Context, sid string, ids []string, reader string) ([]MailItem, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var out []MailItem
	err := s.read(ctx, func(tx *repos) error {
		for chunk := range slices.Chunk(ids, 500) {
			recs, err := tx.messages.Find(ctx, ablage.Query{Where: ablage.And(ablage.Eq("storage_id", sid), ablage.In("id", chunk...))})
			if err != nil {
				return err
			}
			items, err := mailItems(ctx, tx, sid, reader, recs)
			if err != nil {
				return err
			}
			out = append(out, items...)
		}
		return nil
	})
	return out, err
}

// MailFilter narrows QueryMail; zero values do not narrow.
type MailFilter struct {
	FolderIDs        []string // in one of these folders
	NotFolderIDs     []string // in none of these
	Before, After    time.Time
	MinSize, MaxSize int64
	Threads          []string
}

// QueryMail returns the messages of a mailbox that match f, newest first
// (internal date, then id).
func (s *Store) QueryMail(ctx context.Context, sid string, f MailFilter, reader string) ([]MailItem, error) {
	if err := s.ensure(ctx, sid); err != nil {
		return nil, err
	}
	conds := []ablage.Cond{ablage.Eq("storage_id", sid)}
	if len(f.FolderIDs) > 0 {
		conds = append(conds, ablage.In("folder_id", f.FolderIDs...))
	}
	if len(f.NotFolderIDs) > 0 {
		conds = append(conds, ablage.Not(ablage.In("folder_id", f.NotFolderIDs...)))
	}
	if !f.Before.IsZero() {
		conds = append(conds, ablage.Lt("internal_date", sec(f.Before)))
	}
	if !f.After.IsZero() {
		conds = append(conds, ablage.Gte("internal_date", sec(f.After)))
	}
	if f.MinSize > 0 {
		conds = append(conds, ablage.Gte("size", f.MinSize))
	}
	if f.MaxSize > 0 {
		conds = append(conds, ablage.Lt("size", f.MaxSize))
	}
	var threads, unread []string
	for _, t := range f.Threads {
		if id, ok := strings.CutPrefix(t, "M"); ok {
			unread = append(unread, id)
		} else {
			threads = append(threads, t)
		}
	}
	if len(f.Threads) > 0 {
		var or []ablage.Cond
		if len(threads) > 0 {
			or = append(or, ablage.In("thread", threads...))
		}
		if len(unread) > 0 {
			or = append(or, ablage.And(ablage.In("id", unread...), ablage.Eq("thread", "")))
		}
		conds = append(conds, ablage.Or(or...))
	}
	var out []MailItem
	err := s.read(ctx, func(tx *repos) error {
		recs, err := tx.messages.Find(ctx, ablage.Query{Where: ablage.And(conds...),
			OrderBy: []ablage.Order{ablage.Desc("internal_date"), ablage.Desc("id")}})
		if err != nil {
			return err
		}
		out, err = mailItems(ctx, tx, sid, reader, recs)
		return err
	})
	return out, err
}

// MailFolder is a folder with its id and counts, for reader.
type MailFolder struct {
	FolderStatus
	ID          string
	ModSeq      int64
	CreatedSeq  int64
	UnreadCount int
}

// MailFolders returns the folders of a mailbox with their counts, INBOX
// first, in one read.
func (s *Store) MailFolders(ctx context.Context, sid, reader string) ([]MailFolder, error) {
	if err := s.ensure(ctx, sid); err != nil {
		return nil, err
	}
	var out []MailFolder
	err := s.read(ctx, func(tx *repos) error {
		list, err := tx.folders.Find(ctx, ablage.Query{Where: ablage.Eq("storage_id", sid), OrderBy: []ablage.Order{ablage.Asc("name")}})
		if err != nil {
			return err
		}
		rows, err := tx.messages.Aggregate(ctx, ablage.Aggregation{
			Where:   ablage.Eq("storage_id", sid),
			GroupBy: []string{"folder_id", "seen"},
			Values:  []ablage.Agg{ablage.CountAll("n"), ablage.Sum("size", "bytes")},
		})
		if err != nil {
			return err
		}
		type count struct {
			n, unseen int
			size      int64
		}
		counts := map[string]*count{}
		for _, r := range rows {
			fid, _ := r["folder_id"].(string)
			c := counts[fid]
			if c == nil {
				c = &count{}
				counts[fid] = c
			}
			n := int(r["n"].(int64))
			c.n += n
			if b, ok := r["bytes"].(int64); ok {
				c.size += b
			}
			if r["seen"] == false {
				c.unseen += n
			}
		}
		seenBy := map[string]int{}
		if reader != "" {
			recs, err := tx.messages.Find(ctx, ablage.Query{Where: ablage.Eq("storage_id", sid)})
			if err != nil {
				return err
			}
			folderOf := map[string]string{}
			ids := make([]string, 0, len(recs))
			for _, r := range recs {
				folderOf[r.ID] = r.FolderID
				ids = append(ids, r.ID)
			}
			for chunk := range slices.Chunk(ids, 500) {
				seen, err := tx.sharedSeen.Find(ctx, ablage.Query{Where: ablage.And(ablage.Eq("reader", reader), ablage.In("message_id", chunk...))})
				if err != nil {
					return err
				}
				for _, r := range seen {
					seenBy[folderOf[r.MessageID]]++
				}
			}
		}
		for _, f := range list {
			mf := MailFolder{FolderStatus: FolderStatus{Folder: f.folder()}, ID: f.ID, ModSeq: f.ModSeq, CreatedSeq: f.CreatedSeq}
			if c := counts[f.ID]; c != nil {
				mf.Messages, mf.Unseen, mf.Size = c.n, c.unseen, c.size
			}
			if reader != "" {
				mf.Unseen = mf.Messages - seenBy[f.ID]
			}
			mf.UnreadCount = mf.Unseen
			if f.Name == Inbox {
				out = append([]MailFolder{mf}, out...)
			} else {
				out = append(out, mf)
			}
		}
		return nil
	})
	return out, err
}

// MailChange is one message or folder changed since a ModSeq.
type MailChange struct {
	ID      string
	Thread  string // messages only
	ModSeq  int64
	Created bool // made after the ModSeq asked about
	Gone    bool
	// ThreadOnly: no message changed, only Thread ended (Gone).
	ThreadOnly bool
}

// MailChanges returns the messages and the folders of a mailbox changed
// after since, in ModSeq order. ok is false when since is too old (or not
// from this mailbox): the program has to start over.
func (s *Store) MailChanges(ctx context.Context, sid string, since int64) (msgs, folders []MailChange, ok bool, err error) {
	st, err := s.MailStateOf(ctx, sid)
	if err != nil {
		return nil, nil, false, err
	}
	if since < st.GoneFloor || since > st.ModSeq {
		return nil, nil, false, nil
	}
	if since == st.ModSeq {
		return nil, nil, true, nil
	}
	err = s.read(ctx, func(tx *repos) error {
		recs, err := tx.messages.Find(ctx, ablage.Query{Where: ablage.And(ablage.Eq("storage_id", sid), ablage.Gt("modseq", since))})
		if err != nil {
			return err
		}
		for _, r := range recs {
			thread := r.Thread
			if thread == "" {
				thread = "M" + r.ID
			}
			msgs = append(msgs, MailChange{ID: r.ID, Thread: thread, ModSeq: r.ModSeq, Created: r.CreatedSeq > since})
		}
		fl, err := tx.folders.Find(ctx, ablage.Query{Where: ablage.And(ablage.Eq("storage_id", sid), ablage.Gt("modseq", since))})
		if err != nil {
			return err
		}
		for _, f := range fl {
			folders = append(folders, MailChange{ID: f.ID, ModSeq: f.ModSeq, Created: f.CreatedSeq > since})
		}
		gone, err := tx.mailGone.Find(ctx, ablage.Query{Where: ablage.And(ablage.Eq("storage_id", sid), ablage.Gt("modseq", since))})
		if err != nil {
			return err
		}
		for _, g := range gone {
			c := MailChange{ID: g.ItemID, Thread: g.Thread, ModSeq: g.ModSeq, Gone: true, ThreadOnly: g.Kind == goneThread}
			if g.Kind == goneFolder {
				folders = append(folders, c)
			} else {
				msgs = append(msgs, c)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, false, err
	}
	byseq := func(a, b MailChange) int {
		if a.ModSeq != b.ModSeq {
			return int(a.ModSeq - b.ModSeq)
		}
		return strings.Compare(a.ID, b.ID)
	}
	slices.SortFunc(msgs, byseq)
	slices.SortFunc(folders, byseq)
	return msgs, folders, true, nil
}

// Remove deletes messages of a folder for good, whatever their flags, and
// returns the UIDs removed.
func (s *Store) Remove(ctx context.Context, sid, folder string, uids []uint32) ([]uint32, error) {
	folder, err := NormalizeFolderName(folder)
	if err != nil {
		return nil, err
	}
	if err := s.ensure(ctx, sid); err != nil {
		return nil, err
	}
	var removed []uint32
	err = s.write(ctx, func(tx *repos, ch *changes) error {
		f, err := folderByName(ctx, tx, sid, folder)
		if err != nil {
			return err
		}
		if removed, err = s.removeMessages(ctx, tx, ch, sid, f.ID, sortedUnique(uids)); err != nil {
			return err
		}
		if len(removed) > 0 {
			ch.add(sid, Change{Kind: Expunged, Folder: folder, UIDs: removed})
		}
		return nil
	})
	return removed, err
}

// MailItemsByUID returns the messages of a folder with the given UIDs
// (those that exist), for reader.
func (s *Store) MailItemsByUID(ctx context.Context, sid, folder string, uids []uint32, reader string) ([]MailItem, error) {
	folder, err := NormalizeFolderName(folder)
	if err != nil {
		return nil, err
	}
	if len(uids) == 0 {
		return nil, nil
	}
	var out []MailItem
	err = s.read(ctx, func(tx *repos) error {
		f, err := folderByName(ctx, tx, sid, folder)
		if err != nil {
			return err
		}
		recs, err := tx.messages.Find(ctx, ablage.Query{
			Where:   ablage.And(ablage.Eq("folder_id", f.ID), ablage.In("uid", sortedUnique(uids)...)),
			OrderBy: []ablage.Order{ablage.Asc("uid")},
		})
		if err != nil {
			return err
		}
		out, err = mailItems(ctx, tx, sid, reader, recs)
		return err
	})
	return out, err
}

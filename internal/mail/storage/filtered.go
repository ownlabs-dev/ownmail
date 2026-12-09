package storage

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// The record of filtered mail (#157): what was refused at the door
// (blocklists, dangerous attachments, DMARC, forged own domains) and what
// went to a mailbox's Junk, per domain and mailbox: when, from whom, the
// subject and why. Never the content. Administrators look into it when
// someone says a message never arrived, and move mail out of Junk.
// Dangerous mail from a trusted relay is held in the quarantine
// (quarantine.go). FilteredFor days are kept.

// Outcomes of filtered mail.
const (
	FilteredRefused = "refused"
	FilteredJunk    = "junk"
	// FilteredHeld: kept in the quarantine (#180), in no mailbox.
	FilteredHeld = "held"
)

// FilteredFor is how long the record keeps an entry.
const FilteredFor = 30 * 24 * time.Hour

// maxFilteredPage bounds one page of the record.
const maxFilteredPage = 200

type filteredRec struct {
	ID        string    `db:"id,id"`
	At        time.Time `db:"at"`
	Domain    string    `db:"domain"`
	StorageID string    `db:"storage_id"`
	Recipient string    `db:"recipient"`
	Sender    string    `db:"sender"`
	From      string    `db:"from_header"`
	Subject   string    `db:"subject"`
	MsgID     string    `db:"msgid"`
	Outcome   string    `db:"outcome"`
	Reasons   string    `db:"reasons"`
	// Moved is when an administrator moved it out of Junk.
	Moved *time.Time `db:"moved"`
	// Search is the lowercase text a search looks in.
	Search string `db:"search"`
	// Held is the name of the message's file in the quarantine while it is
	// there (outcome FilteredHeld); "" once released or for other outcomes.
	Held string `db:"held"`
}

// Filtered is one entry of the record.
type Filtered struct {
	ID        string     `json:"id"`
	At        time.Time  `json:"at"`
	Domain    string     `json:"domain"`
	Recipient string     `json:"recipient"`
	Sender    string     `json:"sender"`
	From      string     `json:"from"`
	Subject   string     `json:"subject"`
	Outcome   string     `json:"outcome"`
	Reasons   string     `json:"reasons"`
	Moved     *time.Time `json:"moved,omitempty"`
	// Movable: it went to Junk and can still be moved to the inbox.
	Movable bool `json:"movable"`
	// Releasable: it is held in the quarantine and can be released into
	// its mailbox's Junk (Moved is when it was).
	Releasable bool   `json:"releasable"`
	StorageID  string `json:"-"`
	MsgID      string `json:"-"`
}

func filteredOf(r filteredRec) Filtered {
	return Filtered{ID: r.ID, At: r.At, Domain: r.Domain, Recipient: r.Recipient, Sender: r.Sender, From: r.From, Subject: r.Subject,
		Outcome: r.Outcome, Reasons: r.Reasons, Moved: r.Moved, Movable: r.Outcome == FilteredJunk && r.Moved == nil && r.MsgID != "",
		Releasable: releasable(r), StorageID: r.StorageID, MsgID: r.MsgID}
}

// RecordFiltered adds an entry to the record. Failing is only logged by
// callers: the mail itself is handled.
func (s *Store) RecordFiltered(ctx context.Context, f Filtered) error {
	rec := filteredRec{At: s.now(), Domain: f.Domain, StorageID: f.StorageID, Recipient: cut(f.Recipient), Sender: cut(f.Sender),
		From: cut(f.From), Subject: cut(f.Subject), MsgID: cut(strings.Trim(f.MsgID, "<> ")), Outcome: f.Outcome, Reasons: cut(f.Reasons)}
	rec.Search = strings.ToLower(rec.Recipient + "\n" + rec.Sender + "\n" + rec.From + "\n" + rec.Subject)
	return s.write(ctx, func(tx *repos, _ *changes) error { return tx.filtered.Create(ctx, &rec) })
}

// FilteredQuery is a search of the record of a domain.
type FilteredQuery struct {
	Domain string
	Text   string
	Cursor string
	Limit  int
}

// FilteredPage is a page of the record, newest first.
type FilteredPage struct {
	Entries []Filtered `json:"entries"`
	Next    string     `json:"next,omitempty"`
}

// SearchFiltered returns entries of a domain, newest first, those whose
// recipient, sender or subject hold q.Text (any case). It looks at most at
// maxArchiveScan rows per call; Next tells where to go on.
func (s *Store) SearchFiltered(ctx context.Context, q FilteredQuery) (FilteredPage, error) {
	page := FilteredPage{Entries: []Filtered{}}
	limit := q.Limit
	if limit <= 0 || limit > maxFilteredPage {
		limit = maxFilteredPage
	}
	text := strings.ToLower(strings.TrimSpace(q.Text))
	var before time.Time
	cursorID := ""
	if q.Cursor != "" {
		ns, id, ok := strings.Cut(q.Cursor, "_")
		n, err := strconv.ParseInt(ns, 10, 64)
		if !ok || err != nil {
			return page, ErrInvalidName
		}
		before, cursorID = time.Unix(0, n), id
	}
	scanned := 0
	err := s.read(ctx, func(tx *repos) error {
		for scanned < maxArchiveScan {
			where := ablage.Eq("domain", q.Domain)
			if cursorID != "" {
				where = ablage.And(where, ablage.Or(ablage.Lt("at", before), ablage.And(ablage.Eq("at", before), ablage.Lt("id", cursorID))))
			}
			rows, err := tx.filtered.Find(ctx, ablage.Query{Where: where, OrderBy: []ablage.Order{ablage.Desc("at"), ablage.Desc("id")}, Limit: archivePage})
			if err != nil {
				return err
			}
			for _, r := range rows {
				scanned++
				before, cursorID = r.At, r.ID
				if text == "" || strings.Contains(r.Search, text) {
					page.Entries = append(page.Entries, filteredOf(r))
					if len(page.Entries) == limit {
						page.Next = fmt.Sprintf("%d_%s", r.At.UnixNano(), r.ID)
						return nil
					}
				}
			}
			if len(rows) < archivePage {
				return nil
			}
		}
		page.Next = fmt.Sprintf("%d_%s", before.UnixNano(), cursorID)
		return nil
	})
	return page, err
}

// ErrNotMovable: the entry is not mail in Junk that can still be moved.
var ErrNotMovable = errors.New("this message is no longer in Junk")

// MoveFilteredToInbox moves the message of a Junk entry of domain from the
// mailbox's Junk folder to its inbox (which teaches the filter that it is
// wanted, see learn.go) and marks the entry. It returns the entry.
func (s *Store) MoveFilteredToInbox(ctx context.Context, domain, id string) (Filtered, error) {
	var rec filteredRec
	err := s.read(ctx, func(tx *repos) error {
		var err error
		rec, err = tx.filtered.First(ctx, ablage.Query{Where: ablage.And(ablage.Eq("id", id), ablage.Eq("domain", domain))})
		return err
	})
	if errors.Is(err, ablage.ErrNotFound) {
		return Filtered{}, ErrNotMovable
	}
	if err != nil {
		return Filtered{}, err
	}
	if !filteredOf(rec).Movable {
		return Filtered{}, ErrNotMovable
	}
	junk, err := s.junkFolder(ctx, rec.StorageID)
	if err != nil {
		return Filtered{}, err
	}
	if junk == "" {
		return Filtered{}, ErrNotMovable
	}
	var uids []uint32
	err = s.read(ctx, func(tx *repos) error {
		f, err := folderByName(ctx, tx, rec.StorageID, junk)
		if err != nil {
			return err
		}
		rows, err := tx.messages.Find(ctx, ablage.Query{Where: ablage.And(ablage.Eq("folder_id", f.ID), ablage.Eq("hdr_id", rec.MsgID))})
		for _, m := range rows {
			uids = append(uids, uint32(m.UID))
		}
		return err
	})
	if err != nil {
		return Filtered{}, err
	}
	if len(uids) == 0 {
		return Filtered{}, ErrNotMovable
	}
	if _, err := s.Move(ctx, rec.StorageID, junk, uids, Inbox); err != nil {
		return Filtered{}, err
	}
	now := s.now()
	rec.Moved = &now
	err = s.write(ctx, func(tx *repos, _ *changes) error { return tx.filtered.Patch(ctx, rec.ID, ablage.Row{"moved": now}) })
	return filteredOf(rec), err
}

// SweepFiltered removes entries older than FilteredFor, and the messages
// of the quarantine no entry names any more.
func (s *Store) SweepFiltered(ctx context.Context) (int64, error) {
	var n int64
	err := s.write(ctx, func(tx *repos, _ *changes) error {
		var err error
		n, err = tx.filtered.DeleteWhere(ctx, ablage.Lt("at", s.now().Add(-FilteredFor)))
		return err
	})
	if err != nil {
		return n, err
	}
	return n, s.sweepQuarantine(ctx)
}

// ForgetLearned removes what the spam filter learned for one mailbox
// (what it taught the server's model stays).
func (s *Store) ForgetLearned(ctx context.Context, storageID string) error {
	return s.write(ctx, func(tx *repos, _ *changes) error { return deleteLearned(ctx, tx, storageID) })
}

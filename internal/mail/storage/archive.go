package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ownlabs-dev/ablage"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/msgtext"
)

// The archive (#41) keeps a copy of every message that reaches or leaves a
// mailbox of a domain with archiving on, for as many years as the domain
// says, apart from the mailboxes: deleting a message, a folder or the
// mailbox does not touch it. Its files are below archive/<domain>/ in the
// data directory (so backups have them), its index in the table archive
// of mail.db. SweepArchive removes what is past its time, unless the
// domain is on hold.

// archiveDir holds the archive's files.
const archiveDir = "archive"

// Bounds of the archive's search.
const (
	maxArchiveScan = 20_000 // rows looked at per search
	archivePage    = 500
	// MaxArchiveResults is the most entries one search returns.
	MaxArchiveResults = 200
	maxArchiveField   = 1000
)

// Directions of an archived message.
const (
	ArchiveIn  = config.ArchiveIn
	ArchiveOut = config.ArchiveOut
)

type archiveRec struct {
	ID         string    `db:"id,id"`
	Domain     string    `db:"domain"`
	StorageID  string    `db:"storage_id"`
	Mailbox    string    `db:"mailbox"`
	Direction  string    `db:"direction"`
	Sender     string    `db:"sender"`
	Recipients string    `db:"recipients"`
	Subject    string    `db:"subject"`
	Date       time.Time `db:"date"`
	MsgID      string    `db:"msgid"`
	Size       int64     `db:"size"`
	File       string    `db:"file"`
	Archived   time.Time `db:"archived"`
	// Until is when it may go, by the domain's years when it was archived;
	// it counts once the domain keeps no archive any more.
	Until time.Time `db:"until"`
	// Search is the lowercase text a search looks in: sender, recipients,
	// subject and mailbox.
	Search string `db:"search"`
}

// ArchiveItem is what is archived: the mailbox, the way the message went
// and its envelope recipients (for mail that left: all of them).
type ArchiveItem struct {
	Domain string
	// Years the domain keeps its archive now.
	Years      int
	StorageID  string
	Mailbox    string
	Direction  string
	Recipients []string
}

// Archive stores a copy of the message in r for item.
func (s *Store) Archive(ctx context.Context, item ArchiveItem, r io.Reader) error {
	if strings.ContainsAny(item.Domain, "/\\") || item.Domain == "" || strings.HasPrefix(item.Domain, ".") {
		return fmt.Errorf("archive: domain %q", item.Domain)
	}
	now := s.now()
	dir := filepath.Join(s.dir, archiveDir, item.Domain, now.UTC().Format("2006"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Join(s.dir, tmpDir), "archive-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	var head bytes.Buffer
	n, err := io.Copy(tmp, io.TeeReader(r, &limitedBuffer{b: &head, max: 256 << 10}))
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%d.%s.eml", now.UnixNano(), randHex(8))
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	rec := archiveRec{Domain: item.Domain, StorageID: item.StorageID, Mailbox: item.Mailbox, Direction: item.Direction,
		Recipients: cut(strings.Join(item.Recipients, ", ")), Size: n,
		File: now.UTC().Format("2006") + "/" + name, Archived: now, Date: now, Until: now.AddDate(max(item.Years, 1), 0, 0)}
	if h, _, err := msgtext.ReadHeader(bytes.NewReader(head.Bytes())); err == nil || h.Len() > 0 {
		rec.Sender = cut(decodeHeader(h.Get("From")))
		rec.Subject = cut(decodeHeader(h.Get("Subject")))
		rec.MsgID = cut(strings.Trim(strings.TrimSpace(h.Get("Message-Id")), "<>"))
		if d, err := mail.ParseDate(h.Get("Date")); err == nil {
			rec.Date = d
		}
	}
	rec.Search = strings.ToLower(rec.Sender + "\n" + rec.Recipients + "\n" + rec.Subject + "\n" + rec.Mailbox)
	err = s.write(ctx, func(tx *repos, _ *changes) error { return tx.archive.Create(ctx, &rec) })
	if err != nil {
		os.Remove(filepath.Join(dir, name))
	}
	return err
}

// limitedBuffer keeps the first max bytes written to it.
type limitedBuffer struct {
	b   *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.max - l.b.Len(); room > 0 {
		l.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func cut(s string) string {
	if len(s) > maxArchiveField {
		return strings.ToValidUTF8(s[:maxArchiveField], "")
	}
	return s
}

var wordDecoder = &mime.WordDecoder{CharsetReader: func(_ string, r io.Reader) (io.Reader, error) { return r, nil }}

func decodeHeader(v string) string {
	if d, err := wordDecoder.DecodeHeader(v); err == nil {
		v = d
	}
	return strings.TrimSpace(strings.Join(strings.Fields(v), " "))
}

// ArchiveQuery says what to look for in a domain's archive. Text matches
// sender, recipients, subject and mailbox (without case); After and
// Before bound when it was archived; Cursor continues a search (its
// Next).
type ArchiveQuery struct {
	Domain string
	Text   string
	After  time.Time
	Before time.Time
	Limit  int
	Cursor string
}

// SearchArchive lists a domain's archived messages that match q, newest
// first. It looks at most at maxArchiveScan rows per call; Next tells
// where to go on.
func (s *Store) SearchArchive(ctx context.Context, q ArchiveQuery) (config.ArchiveResult, error) {
	res := config.ArchiveResult{Entries: []config.ArchiveEntry{}}
	limit := q.Limit
	if limit <= 0 || limit > MaxArchiveResults {
		limit = MaxArchiveResults
	}
	text := strings.ToLower(strings.TrimSpace(q.Text))
	before := q.Before
	cursorID := ""
	if q.Cursor != "" {
		t, id, ok := strings.Cut(q.Cursor, "_")
		var ns int64
		if _, err := fmt.Sscan(t, &ns); !ok || err != nil {
			return res, ErrInvalidName
		}
		before, cursorID = time.Unix(0, ns), id
	}
	scanned := 0
	err := s.read(ctx, func(tx *repos) error {
		for scanned < maxArchiveScan {
			conds := []ablage.Cond{ablage.Eq("domain", q.Domain)}
			if !q.After.IsZero() {
				conds = append(conds, ablage.Gte("archived", q.After))
			}
			if !before.IsZero() {
				if cursorID != "" {
					conds = append(conds, ablage.Or(ablage.Lt("archived", before), ablage.And(ablage.Eq("archived", before), ablage.Lt("id", cursorID))))
				} else {
					conds = append(conds, ablage.Lt("archived", before))
				}
			}
			rows, err := tx.archive.Find(ctx, ablage.Query{Where: ablage.And(conds...),
				OrderBy: []ablage.Order{ablage.Desc("archived"), ablage.Desc("id")}, Limit: archivePage})
			if err != nil {
				return err
			}
			for _, r := range rows {
				scanned++
				before, cursorID = r.Archived, r.ID
				if text == "" || strings.Contains(r.Search, text) {
					res.Entries = append(res.Entries, archiveEntry(r))
					if len(res.Entries) == limit {
						res.Next = cursorOf(r)
						return nil
					}
				}
			}
			if len(rows) < archivePage {
				return nil
			}
		}
		res.Next = fmt.Sprintf("%d_%s", before.UnixNano(), cursorID)
		return nil
	})
	return res, err
}

func cursorOf(r archiveRec) string { return fmt.Sprintf("%d_%s", r.Archived.UnixNano(), r.ID) }

func archiveEntry(r archiveRec) config.ArchiveEntry {
	e := config.ArchiveEntry{ID: r.ID, Mailbox: r.Mailbox, Direction: r.Direction, Sender: r.Sender, Subject: r.Subject,
		Date: r.Date, MessageID: r.MsgID, Size: r.Size, Archived: r.Archived, Recipients: []string{}}
	for _, a := range strings.Split(r.Recipients, ", ") {
		if a != "" {
			e.Recipients = append(e.Recipients, a)
		}
	}
	return e
}

// ErrNotArchived: the domain's archive has no such message.
var ErrNotArchived = errors.New("no such archived message")

// OpenArchived opens an archived message of the domain, with its entry.
func (s *Store) OpenArchived(ctx context.Context, domain, id string) (config.ArchiveEntry, *os.File, error) {
	var rec archiveRec
	err := s.read(ctx, func(tx *repos) error {
		var err error
		rec, err = tx.archive.First(ctx, ablage.Query{Where: ablage.And(ablage.Eq("id", id), ablage.Eq("domain", domain))})
		return err
	})
	if errors.Is(err, ablage.ErrNotFound) {
		return config.ArchiveEntry{}, nil, ErrNotArchived
	}
	if err != nil {
		return config.ArchiveEntry{}, nil, err
	}
	f, err := os.Open(filepath.Join(s.dir, archiveDir, rec.Domain, filepath.FromSlash(rec.File)))
	if errors.Is(err, os.ErrNotExist) {
		return config.ArchiveEntry{}, nil, ErrNotArchived
	}
	return archiveEntry(rec), f, err
}

// ArchiveKeep says how a domain keeps its archive now: its years (0: it
// keeps none any more) and whether it is on hold (nothing is removed).
// known is false for a domain that is gone.
type ArchiveKeep func(domain string) (years int, hold, known bool)

// SweepArchive removes up to max archived messages that are past their
// time: of a domain that keeps an archive, those archived longer ago than
// its years now; of one on hold none; of one that keeps none any more, or
// is gone, those past the time they were archived for. It returns how
// many it removed.
func (s *Store) SweepArchive(ctx context.Context, keep ArchiveKeep, max int) (int, error) {
	var domains []string
	err := s.read(ctx, func(tx *repos) error {
		rows, err := tx.archive.Aggregate(ctx, ablage.Aggregation{GroupBy: []string{"domain"}, Values: []ablage.Agg{ablage.CountAll("n")}})
		if err != nil {
			return err
		}
		for _, r := range rows {
			if d, ok := r["domain"].(string); ok {
				domains = append(domains, d)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	removed := 0
	now := s.now()
	for _, d := range domains {
		years, hold, known := keep(d)
		if known && hold {
			continue
		}
		past := ablage.And(ablage.Eq("domain", d), ablage.Lt("until", now))
		if known && years > 0 {
			past = ablage.And(ablage.Eq("domain", d), ablage.Lt("archived", now.AddDate(-years, 0, 0)))
		}
		for removed < max {
			var old []archiveRec
			err := s.write(ctx, func(tx *repos, _ *changes) error {
				var err error
				old, err = tx.archive.Find(ctx, ablage.Query{Where: past,
					OrderBy: []ablage.Order{ablage.Asc("archived")}, Limit: min(archivePage, max-removed)})
				if err != nil || len(old) == 0 {
					return err
				}
				ids := make([]any, len(old))
				for i, r := range old {
					ids[i] = r.ID
				}
				_, err = tx.archive.DeleteWhere(ctx, ablage.In("id", ids...))
				return err
			})
			if err != nil {
				return removed, err
			}
			for _, r := range old {
				os.Remove(filepath.Join(s.dir, archiveDir, r.Domain, filepath.FromSlash(r.File)))
			}
			removed += len(old)
			if len(old) < archivePage {
				break
			}
		}
	}
	return removed, nil
}

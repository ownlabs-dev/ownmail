package storage

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"github.com/ownlabs-dev/ablage"

	"github.com/ownlabs-dev/ownmail/internal/mail/msgtext"
)

// The full-text index: an SQLite FTS5 table in search.db, next to mail.db
// but apart from it. It is derived data: it holds nothing that is not in
// the messages, is left out of backups, and is made again from scratch
// when it is missing, broken or after a restore. It is therefore not an
// ablage repository (ablage has no full-text tables).
//
// One document per message file of a mailbox (copies in other folders
// share their file): its search header fields with attachment names
// (head) and its text (body), plus the storage id (box) so that a search
// never leaves its mailbox. IndexText adds what is new, in the order the
// rows were made (created_seq, then row id), remembering per mailbox how
// far it got; SweepText removes documents of files that are gone.
//
// It finds words and the beginnings of words, without case and without
// accents ("munchen" finds "München"): not any part of a word as reading
// the messages does.

// TextFileName is the index's file in the mail data directory.
const TextFileName = "search.db"

// textVersion changes when the index's tables or tokenizer change: an
// index of another version is made again.
const textVersion = 1

// Bounds of what is indexed per message.
const (
	maxTextScan = 32 << 20
	maxTextBody = 1 << 20
	maxWords    = 20
)

type textIndex struct {
	db *sql.DB
	mu sync.Mutex // one indexer at a time
}

func openTextIndex(dir string) (*textIndex, error) {
	file := filepath.Join(dir, TextFileName)
	if _, err := os.Stat(filepath.Join(dir, RestoredFile)); err == nil {
		removeTextFiles(file)
	}
	t, err := tryOpenText(file)
	if err != nil {
		// Derived data: start over rather than fail.
		removeTextFiles(file)
		t, err = tryOpenText(file)
	}
	return t, err
}

func removeTextFiles(file string) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		os.Remove(file + suffix)
	}
}

func tryOpenText(file string) (*textIndex, error) {
	f, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite", file+"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	fail := func(err error) (*textIndex, error) {
		db.Close()
		return nil, err
	}
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return fail(err)
	}
	if v != 0 && v != textVersion {
		return fail(errors.New("search index of another version"))
	}
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS docs (id INTEGER PRIMARY KEY, sid TEXT NOT NULL, file TEXT NOT NULL, UNIQUE (sid, file))`,
		`CREATE TABLE IF NOT EXISTS progress (sid TEXT PRIMARY KEY, seq INTEGER NOT NULL, last TEXT NOT NULL)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS text USING fts5(box, head, body, content='', contentless_delete=1,
			tokenize='unicode61 remove_diacritics 2')`,
		`PRAGMA user_version = 1`,
	} {
		if _, err := db.Exec(q); err != nil {
			return fail(err)
		}
	}
	if err := db.QueryRow(`SELECT count(*) FROM text WHERE text MATCH 'box:x'`).Scan(new(int)); err != nil {
		return fail(err)
	}
	return &textIndex{db: db}, nil
}

func (t *textIndex) close() { t.db.Close() }

// TextWake is signalled after a write that stored new messages.
func (s *Store) TextWake() <-chan struct{} { return s.textWake }

// indexText tells whether a write made message rows.
func (ch *changes) indexText() bool {
	for _, st := range ch.stamps {
		if len(st.newMsgs) > 0 {
			return true
		}
	}
	return false
}

type textCursor struct {
	seq  int64
	last string
	seen bool // the mailbox was indexed at all
}

func (t *textIndex) cursor(ctx context.Context, sid string) (textCursor, error) {
	var c textCursor
	err := t.db.QueryRowContext(ctx, `SELECT seq, last FROM progress WHERE sid = ?`, sid).Scan(&c.seq, &c.last)
	if errors.Is(err, sql.ErrNoRows) {
		return textCursor{seq: -1}, nil
	}
	c.seen = err == nil
	return c, err
}

// IndexText indexes up to max new messages and returns how many it
// looked at; run it until it returns 0.
func (s *Store) IndexText(ctx context.Context, max int) (int, error) {
	t := s.text
	t.mu.Lock()
	defer t.mu.Unlock()
	sids, err := s.StorageIDs(ctx)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, sid := range sids {
		if done >= max || ctx.Err() != nil {
			break
		}
		cur, err := t.cursor(ctx, sid)
		if err != nil {
			return done, err
		}
		recs, err := s.r.messages.Find(ctx, ablage.Query{
			Where: ablage.And(ablage.Eq("storage_id", sid), ablage.Or(ablage.Gt("created_seq", cur.seq),
				ablage.And(ablage.Eq("created_seq", cur.seq), ablage.Gt("id", cur.last)))),
			OrderBy: []ablage.Order{ablage.Asc("created_seq"), ablage.Asc("id")},
			Limit:   max - done,
		})
		if err != nil {
			return done, err
		}
		if len(recs) == 0 {
			if !cur.seen {
				// An empty mailbox: remember that it was looked at.
				if _, err := t.db.ExecContext(ctx, `INSERT OR REPLACE INTO progress (sid, seq, last) VALUES (?, -1, '')`, sid); err != nil {
					return done, err
				}
			}
			continue
		}
		for _, r := range recs {
			if err := t.add(ctx, sid, r.File, s.messagePath(sid, r.File)); err != nil {
				return done, err
			}
			if _, err := t.db.ExecContext(ctx, `INSERT OR REPLACE INTO progress (sid, seq, last) VALUES (?, ?, ?)`,
				sid, r.CreatedSeq, r.ID); err != nil {
				return done, err
			}
			done++
		}
	}
	return done, nil
}

// add indexes one message file unless it is indexed already.
func (t *textIndex) add(ctx context.Context, sid, file, path string) error {
	var id int64
	err := t.db.QueryRowContext(ctx, `SELECT id FROM docs WHERE sid = ? AND file = ?`, sid, file).Scan(&id)
	if err == nil {
		return nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var x msgtext.Extracted
	if f, err := os.Open(path); err == nil {
		x = msgtext.Extract(io.LimitReader(f, maxTextScan), maxTextBody)
		f.Close()
	}
	tx, err := t.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO docs (sid, file) VALUES (?, ?)`, sid, file)
	if err != nil {
		return err
	}
	if id, err = res.LastInsertId(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO text (rowid, box, head, body) VALUES (?, ?, ?, ?)`, id, sid, x.Head, x.Body); err != nil {
		return err
	}
	return tx.Commit()
}

// SweepText removes the documents of message files that are gone and of
// mailboxes that are gone.
func (s *Store) SweepText(ctx context.Context) error {
	t := s.text
	t.mu.Lock()
	defer t.mu.Unlock()
	rows, err := t.db.QueryContext(ctx, `SELECT DISTINCT sid FROM docs UNION SELECT sid FROM progress`)
	if err != nil {
		return err
	}
	var sids []string
	for rows.Next() {
		var sid string
		if err := rows.Scan(&sid); err != nil {
			rows.Close()
			return err
		}
		sids = append(sids, sid)
	}
	rows.Close()
	for _, sid := range sids {
		live := map[string]bool{}
		exists, err := s.r.mailboxes.Exists(ctx, sid)
		if err != nil {
			return err
		}
		if exists {
			recs, err := s.r.messages.Find(ctx, ablage.Query{Where: ablage.Eq("storage_id", sid)})
			if err != nil {
				return err
			}
			for _, r := range recs {
				live[r.File] = true
			}
		}
		drows, err := t.db.QueryContext(ctx, `SELECT id, file FROM docs WHERE sid = ?`, sid)
		if err != nil {
			return err
		}
		var gone []int64
		for drows.Next() {
			var id int64
			var file string
			if err := drows.Scan(&id, &file); err != nil {
				drows.Close()
				return err
			}
			if !live[file] {
				gone = append(gone, id)
			}
		}
		drows.Close()
		for _, id := range gone {
			if _, err := t.db.ExecContext(ctx, `DELETE FROM text WHERE rowid = ?`, id); err != nil {
				return err
			}
			if _, err := t.db.ExecContext(ctx, `DELETE FROM docs WHERE id = ?`, id); err != nil {
				return err
			}
		}
		if !exists {
			if _, err := t.db.ExecContext(ctx, `DELETE FROM progress WHERE sid = ?`, sid); err != nil {
				return err
			}
		}
	}
	return nil
}

// TextField is what a text search looks at.
type TextField int

const (
	// TextAll: the search header fields, attachment names and the text.
	TextAll TextField = iota
	// TextBody: the text alone.
	TextBody
)

// TextMatch is the result of a search in the index: which messages of a
// mailbox contain all words, as far as they were indexed.
type TextMatch struct {
	files map[string]bool
	cur   textCursor
}

// Has tells whether m matched; known is false when m was not indexed yet
// (the caller then reads it).
func (t *TextMatch) Has(m Message) (match, known bool) {
	if t == nil || !t.cur.seen || m.createdSeq > t.cur.seq || (m.createdSeq == t.cur.seq && m.rowID > t.cur.last) {
		return false, false
	}
	return t.files[m.file], true
}

// Words splits text into the words the index knows (letters and digits),
// at most maxWords.
func Words(text string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		if len(out) == maxWords {
			break
		}
		if len(w) > 200 {
			w = w[:200]
		}
		out = append(out, strings.ToValidUTF8(w, ""))
	}
	return out
}

// SearchText searches a mailbox's index for messages with every word of
// text (words and beginnings of words). nil without an error means the
// index cannot answer (no words in text): read the messages instead.
func (s *Store) SearchText(ctx context.Context, sid, text string, field TextField) (*TextMatch, error) {
	words := Words(text)
	if len(words) == 0 {
		return nil, nil
	}
	t := s.text
	cur, err := t.cursor(ctx, sid)
	if err != nil {
		return nil, err
	}
	var q strings.Builder
	q.WriteString(`box:"` + sid + `" AND `)
	if field == TextBody {
		q.WriteString(`body : (`)
	} else {
		q.WriteString(`{head body} : (`)
	}
	for i, w := range words {
		if i > 0 {
			q.WriteByte(' ')
		}
		q.WriteString(`"` + w + `"*`)
	}
	q.WriteByte(')')
	rows, err := t.db.QueryContext(ctx, `SELECT d.file FROM text JOIN docs d ON d.id = text.rowid WHERE text MATCH ? AND d.sid = ?`, q.String(), sid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := &TextMatch{files: map[string]bool{}, cur: cur}
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		m.files[f] = true
	}
	return m, rows.Err()
}

// TextStatus is how far a mailbox's index is.
type TextStatus struct {
	Indexed int64 // documents
	Behind  int64 // messages not looked at yet
}

// TextStatusOf tells how far a mailbox is indexed.
func (s *Store) TextStatusOf(ctx context.Context, sid string) (TextStatus, error) {
	var st TextStatus
	if err := s.text.db.QueryRowContext(ctx, `SELECT count(*) FROM docs WHERE sid = ?`, sid).Scan(&st.Indexed); err != nil {
		return st, err
	}
	cur, err := s.text.cursor(ctx, sid)
	if err != nil {
		return st, err
	}
	st.Behind, err = s.r.messages.Count(ctx, ablage.And(ablage.Eq("storage_id", sid), ablage.Or(ablage.Gt("created_seq", cur.seq),
		ablage.And(ablage.Eq("created_seq", cur.seq), ablage.Gt("id", cur.last)))))
	return st, err
}

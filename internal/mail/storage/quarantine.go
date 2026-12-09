package storage

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ownlabs-dev/ablage"
)

// The quarantine (#180): a message from a trusted incoming relay with a
// dangerous attachment or known malware cannot be refused (the relay
// accepted it already and would bounce it to a sender who is usually
// forged), and dropping it means nobody learns a real message was lost.
// It is kept here instead, in no mailbox: the file below quarantine/ in
// the data directory (backups have it, like held/), the entries in the
// record of filtered mail with the outcome FilteredHeld and the file's
// name. One file serves every recipient of the message; it goes once no
// entry names it. An administrator releases it into a recipient's Junk
// folder (with a warning in front of the subject) or deletes it, and it
// goes with its entries after FilteredFor.

const quarantineDir = "quarantine"

// maxHeldPerDomain bounds what the quarantine keeps for one domain, so a
// relay passing on a flood of malware cannot fill the disk for a month.
// Beyond it, ErrQuarantineFull (the relay is asked to try again later). A
// variable for tests.
var maxHeldPerDomain int64 = 1000

// ErrQuarantineFull: a recipient's domain has maxHeldPerDomain messages in
// the quarantine already.
var ErrQuarantineFull = errors.New("the quarantine of this domain is full")

// ErrNotQuarantined: the entry is not a message in the quarantine (any more).
var ErrNotQuarantined = errors.New("this message is no longer held")

// releasable tells whether the entry still has its message in the quarantine
// and can be released into its mailbox's Junk.
func releasable(r filteredRec) bool {
	return r.Outcome == FilteredHeld && r.Held != "" && r.Moved == nil && r.StorageID != ""
}

func (s *Store) quarantineRoot() (*os.Root, error) {
	dir := filepath.Join(s.dir, quarantineDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
}

// Quarantine keeps the message in r and adds an entry with the outcome
// FilteredHeld for each of entries (their Outcome is ignored). Entries
// without a StorageID (forwarding, groups) are noted but cannot be
// released. When a domain of entries is full, nothing is kept and
// ErrQuarantineFull returned.
func (s *Store) Quarantine(ctx context.Context, r io.Reader, entries []Filtered) error {
	if len(entries) == 0 {
		return nil
	}
	domains := map[string]bool{}
	for _, e := range entries {
		domains[e.Domain] = true
	}
	full := false
	err := s.read(ctx, func(tx *repos) error {
		for d := range domains {
			n, err := tx.filtered.Count(ctx, ablage.And(ablage.Eq("domain", d), ablage.Ne("held", "")))
			if err != nil {
				return err
			}
			full = full || n >= maxHeldPerDomain
		}
		return nil
	})
	if err != nil {
		return err
	}
	if full {
		return ErrQuarantineFull
	}
	root, err := s.quarantineRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	tmp, err := os.CreateTemp(filepath.Join(s.dir, tmpDir), "quarantine-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, r)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	now := s.now()
	name := fmt.Sprintf("%d.%s.eml", now.UnixNano(), randHex(8))
	dir := filepath.Join(s.dir, quarantineDir)
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		root.Remove(name)
		return err
	}
	err = s.write(ctx, func(tx *repos, _ *changes) error {
		for _, f := range entries {
			rec := filteredRec{At: now, Domain: f.Domain, StorageID: f.StorageID, Recipient: cut(f.Recipient), Sender: cut(f.Sender),
				From: cut(f.From), Subject: cut(f.Subject), MsgID: cut(strings.Trim(f.MsgID, "<> ")), Outcome: FilteredHeld,
				Reasons: cut(f.Reasons), Held: name}
			rec.Search = strings.ToLower(rec.Recipient + "\n" + rec.Sender + "\n" + rec.From + "\n" + rec.Subject)
			if err := tx.filtered.Create(ctx, &rec); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		root.Remove(name)
	}
	return err
}

// heldEntry returns the entry id of domain if it is held mail (released
// or not).
func (s *Store) heldEntry(ctx context.Context, domain, id string) (filteredRec, error) {
	var rec filteredRec
	err := s.read(ctx, func(tx *repos) error {
		var err error
		rec, err = tx.filtered.First(ctx, ablage.Query{Where: ablage.And(ablage.Eq("id", id), ablage.Eq("domain", domain))})
		return err
	})
	if errors.Is(err, ablage.ErrNotFound) || err == nil && rec.Outcome != FilteredHeld {
		return filteredRec{}, ErrNotQuarantined
	}
	return rec, err
}

// ReleaseQuarantined puts the message of a held entry of domain into the
// Junk folder of the entry's mailbox, with warning(the mailbox's storage
// id) in front of its subject, and marks the entry (Moved). The message leaves the quarantine
// once no other recipient's entry names it. A message released or deleted
// already gives ErrNotQuarantined; a full mailbox ErrOverQuota (it stays held).
func (s *Store) ReleaseQuarantined(ctx context.Context, domain, id string, warning func(storageID string) string) (Filtered, error) {
	rec, err := s.heldEntry(ctx, domain, id)
	if err != nil {
		return Filtered{}, err
	}
	if !releasable(rec) {
		return Filtered{}, ErrNotQuarantined
	}
	junk, err := s.junkFolder(ctx, rec.StorageID)
	if err != nil {
		return Filtered{}, err
	}
	if junk == "" {
		return Filtered{}, ErrNotQuarantined
	}
	root, err := s.quarantineRoot()
	if err != nil {
		return Filtered{}, err
	}
	defer root.Close()
	// Opened first: another recipient's entry deleted meanwhile may remove
	// the file, the open one stays readable.
	f, err := root.Open(rec.Held)
	if errors.Is(err, fs.ErrNotExist) {
		return Filtered{}, ErrNotQuarantined
	}
	if err != nil {
		return Filtered{}, err
	}
	defer f.Close()
	// Claimed before it is stored: two administrators releasing it at once
	// put it into Junk once.
	now := s.now()
	err = s.write(ctx, func(tx *repos, _ *changes) error {
		cur, err := tx.filtered.Get(ctx, rec.ID)
		if err != nil {
			return err
		}
		if !releasable(cur) || cur.Held != rec.Held {
			return ErrNotQuarantined
		}
		return tx.filtered.Patch(ctx, rec.ID, ablage.Row{"moved": now, "held": ""})
	})
	if errors.Is(err, ablage.ErrNotFound) {
		return Filtered{}, ErrNotQuarantined
	}
	if err != nil {
		return Filtered{}, err
	}
	if _, err := s.Append(ctx, rec.StorageID, junk, withWarning(f, warning(rec.StorageID)), AppendOptions{}); err != nil {
		// Back into the quarantine.
		if perr := s.write(ctx, func(tx *repos, _ *changes) error {
			_, err := tx.filtered.Update(ctx, rec.ID, func(r *filteredRec) error {
				r.Moved, r.Held = nil, rec.Held
				return nil
			})
			return err
		}); perr != nil {
			err = errors.Join(err, perr)
		}
		return Filtered{}, err
	}
	s.removeUnheld(ctx, root, rec.Held)
	rec.Moved, rec.Held = &now, ""
	return filteredOf(rec), nil
}

// DeleteQuarantined removes a held entry of domain; its message leaves the
// quarantine once no other recipient's entry names it. It returns the
// entry as it was.
func (s *Store) DeleteQuarantined(ctx context.Context, domain, id string) (Filtered, error) {
	rec, err := s.heldEntry(ctx, domain, id)
	if err != nil {
		return Filtered{}, err
	}
	err = s.write(ctx, func(tx *repos, _ *changes) error { return tx.filtered.Delete(ctx, rec.ID) })
	if errors.Is(err, ablage.ErrNotFound) {
		return Filtered{}, ErrNotQuarantined
	}
	if err != nil {
		return Filtered{}, err
	}
	if rec.Held != "" {
		if root, err := s.quarantineRoot(); err == nil {
			s.removeUnheld(ctx, root, rec.Held)
			root.Close()
		}
	}
	return filteredOf(rec), nil
}

// removeUnheld removes the quarantined file name once no entry names it.
func (s *Store) removeUnheld(ctx context.Context, root *os.Root, name string) {
	var n int64
	err := s.read(ctx, func(tx *repos) error {
		var err error
		n, err = tx.filtered.Count(ctx, ablage.Eq("held", name))
		return err
	})
	if err == nil && n == 0 {
		root.Remove(name)
	}
}

// sweepQuarantine removes files of the quarantine older than FilteredFor
// that no entry names (their entries were swept, or a crash came between
// the file and its entries). File names start with when they were kept.
func (s *Store) sweepQuarantine(ctx context.Context) error {
	dir := filepath.Join(s.dir, quarantineDir)
	files, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	cutoff := s.now().Add(-FilteredFor).UnixNano()
	for _, f := range files {
		ns, _, _ := strings.Cut(f.Name(), ".")
		if n, err := strconv.ParseInt(ns, 10, 64); err != nil || n >= cutoff || !f.Type().IsRegular() {
			continue
		}
		s.removeUnheld(ctx, root, f.Name())
	}
	return nil
}

// junkFolder is the name of the mailbox's Junk folder; "" when it has none.
func (s *Store) junkFolder(ctx context.Context, storageID string) (string, error) {
	folders, err := s.ListFolders(ctx, storageID)
	if err != nil {
		return "", err
	}
	for _, f := range folders {
		if f.SpecialUse == SpecialJunk {
			return f.Name, nil
		}
	}
	return "", nil
}

// maxWarnHeader bounds the header withWarning looks at; the mail service
// refuses larger headers at the door.
const maxWarnHeader = 1 << 20

// withWarning is the message in r with warning put in front of its
// subject (a Subject field of its own when it has none).
func withWarning(r io.Reader, warning string) io.Reader {
	if warning == "" {
		return r
	}
	enc := warning
	for i := 0; i < len(warning); i++ {
		if warning[i] >= 0x80 || warning[i] < 0x20 {
			enc = mime.QEncoding.Encode("utf-8", warning)
			break
		}
	}
	br := bufio.NewReaderSize(r, 64<<10)
	var head bytes.Buffer
	done := false
	for head.Len() < maxWarnHeader {
		line, err := br.ReadSlice('\n')
		if len(line) > 0 && len(line) <= 2 && strings.TrimRight(string(line), "\r\n") == "" {
			// The empty line before the body.
			return io.MultiReader(bytes.NewReader(subjectWarned(head.Bytes(), enc)), bytes.NewReader(line), br)
		}
		head.Write(line)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			done = true
			break
		}
	}
	if done {
		return bytes.NewReader(subjectWarned(head.Bytes(), enc))
	}
	return io.MultiReader(bytes.NewReader(subjectWarned(head.Bytes(), enc)), br)
}

// subjectWarned puts enc in front of the first Subject field of head, or
// adds a Subject field at its end.
func subjectWarned(head []byte, enc string) []byte {
	start := 0
	for start < len(head) {
		end := bytes.IndexByte(head[start:], '\n')
		if end < 0 {
			end = len(head)
		} else {
			end += start + 1
		}
		line := head[start:end]
		if len(line) > 8 && strings.EqualFold(string(line[:8]), "subject:") {
			var b bytes.Buffer
			b.Write(head[:start])
			b.WriteString("Subject: " + enc)
			rest := bytes.TrimLeft(line[8:], " \t")
			if len(bytes.TrimRight(rest, "\r\n")) > 0 {
				b.WriteByte(' ')
			}
			b.Write(rest)
			b.Write(head[end:])
			return b.Bytes()
		}
		start = end
	}
	out := bytes.Clone(head)
	if len(out) > 0 && !bytes.HasSuffix(out, []byte("\n")) {
		out = append(out, "\r\n"...)
	}
	return append(out, "Subject: "+enc+"\r\n"...)
}

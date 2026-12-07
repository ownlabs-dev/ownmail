package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"time"

	"github.com/ownlabs-dev/ablage"

	"github.com/ownlabs-dev/ownmail/internal/mail/msgtext"
)

// Messages held for a moderator (#154): mail to a moderated distribution
// group from a sender the group does not take waits here until a moderator
// lets it through or discards it, or until HeldFor is over. The files are
// below held/ in the data directory (backups have them), the index is the
// table held of mail.db. The sender is not told either way.

const heldDir = "held"

// Bounds of what waits.
const (
	// HeldFor is how long a message waits before it is removed.
	HeldFor = 7 * 24 * time.Hour
	// MaxHeldPerGroup and MaxHeldPerSender bound what waits for one group,
	// and from one sender for it, so nobody can flood the moderators.
	MaxHeldPerGroup  = 100
	MaxHeldPerSender = 10
)

// ErrHeldFull: the group, or the sender for it, has as many messages
// waiting as allowed.
var ErrHeldFull = errors.New("too many messages wait for this group")

// ErrNotHeld: no such waiting message.
var ErrNotHeld = errors.New("no such waiting message")

type heldRec struct {
	ID string `db:"id,id"`
	// Group is the address of the group (column grp: GROUP is a keyword).
	Group    string    `db:"grp"`
	Sender   string    `db:"sender"` // envelope sender
	From     string    `db:"from_header"`
	Subject  string    `db:"subject"`
	Size     int64     `db:"size"`
	File     string    `db:"file"`
	Received time.Time `db:"received"`
	// Flags are what the checks found that delivery needs later (JSON, see
	// the caller).
	Flags string `db:"flags"`
}

// Held is a message waiting for a moderator.
type Held struct {
	ID       string    `json:"id"`
	Group    string    `json:"group"`
	Sender   string    `json:"sender"`
	From     string    `json:"from"`
	Subject  string    `json:"subject"`
	Size     int64     `json:"size"`
	Received time.Time `json:"received"`
	// Until is when it is removed unless a moderator decides before.
	Until time.Time `json:"until"`
	Flags string    `json:"-"`
}

func heldOf(r heldRec) Held {
	return Held{ID: r.ID, Group: r.Group, Sender: r.Sender, From: r.From, Subject: r.Subject, Size: r.Size,
		Received: r.Received, Until: r.Received.Add(HeldFor), Flags: r.Flags}
}

// Hold keeps the message in r for a moderator of group. sender is the
// envelope sender, flags what delivery needs later.
func (s *Store) Hold(ctx context.Context, group, sender, flags string, r io.Reader) (Held, error) {
	var full bool
	err := s.read(ctx, func(tx *repos) error {
		n, err := tx.held.Count(ctx, ablage.Eq("grp", group))
		if err != nil {
			return err
		}
		m, err := tx.held.Count(ctx, ablage.And(ablage.Eq("grp", group), ablage.Eq("sender", sender)))
		full = n >= MaxHeldPerGroup || m >= MaxHeldPerSender
		return err
	})
	if err != nil {
		return Held{}, err
	}
	if full {
		return Held{}, ErrHeldFull
	}
	now := s.now()
	dir := filepath.Join(s.dir, heldDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Held{}, err
	}
	tmp, err := os.CreateTemp(filepath.Join(s.dir, tmpDir), "held-*")
	if err != nil {
		return Held{}, err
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
		return Held{}, err
	}
	name := fmt.Sprintf("%d.%s.eml", now.UnixNano(), randHex(8))
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return Held{}, err
	}
	if err := syncDir(dir); err != nil {
		return Held{}, err
	}
	rec := heldRec{Group: group, Sender: cut(sender), Size: n, File: name, Received: now, Flags: flags}
	if h, _, err := msgtext.ReadHeader(bytes.NewReader(head.Bytes())); err == nil || h.Len() > 0 {
		rec.From = cut(decodeHeader(h.Get("From")))
		rec.Subject = cut(decodeHeader(h.Get("Subject")))
	}
	err = s.write(ctx, func(tx *repos, _ *changes) error { return tx.held.Create(ctx, &rec) })
	if err != nil {
		os.Remove(filepath.Join(dir, name))
		return Held{}, err
	}
	return heldOf(rec), nil
}

// HeldMessages lists the messages waiting for the groups (addresses), oldest
// first.
func (s *Store) HeldMessages(ctx context.Context, groups []string) ([]Held, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	var out []Held
	err := s.read(ctx, func(tx *repos) error {
		rows, err := tx.held.Find(ctx, ablage.Query{Where: ablage.In("grp", groups...),
			OrderBy: []ablage.Order{ablage.Asc("received"), ablage.Asc("id")}})
		for _, r := range rows {
			out = append(out, heldOf(r))
		}
		return err
	})
	return out, err
}

// OpenHeld opens a waiting message.
func (s *Store) OpenHeld(ctx context.Context, id string) (Held, *os.File, error) {
	var rec heldRec
	err := s.read(ctx, func(tx *repos) error {
		var err error
		rec, err = tx.held.Get(ctx, id)
		return err
	})
	if errors.Is(err, ablage.ErrNotFound) || id == "" {
		return Held{}, nil, ErrNotHeld
	}
	if err != nil {
		return Held{}, nil, err
	}
	f, err := os.Open(filepath.Join(s.dir, heldDir, filepath.Base(rec.File)))
	if errors.Is(err, os.ErrNotExist) {
		return Held{}, nil, ErrNotHeld
	}
	return heldOf(rec), f, err
}

// DropHeld removes a waiting message (let through or discarded). Removing
// it twice gives ErrNotHeld, so two moderators deciding at once decide
// only once.
func (s *Store) DropHeld(ctx context.Context, id string) error {
	var file string
	err := s.write(ctx, func(tx *repos, _ *changes) error {
		r, err := tx.held.Get(ctx, id)
		if err != nil {
			return err
		}
		file = r.File
		return tx.held.Delete(ctx, id)
	})
	if errors.Is(err, ablage.ErrNotFound) {
		return ErrNotHeld
	}
	if err != nil {
		return err
	}
	os.Remove(filepath.Join(s.dir, heldDir, filepath.Base(file)))
	return nil
}

// SweepHeld removes the messages that waited longer than HeldFor, and
// those of groups keep says are no longer moderated; it returns how many.
func (s *Store) SweepHeld(ctx context.Context, keep func(group string) bool) (int, error) {
	var gone []heldRec
	cutoff := s.now().Add(-HeldFor)
	err := s.read(ctx, func(tx *repos) error {
		rows, err := tx.held.Find(ctx, ablage.Query{})
		for _, r := range rows {
			if r.Received.Before(cutoff) || !keep(r.Group) {
				gone = append(gone, r)
			}
		}
		return err
	})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range gone {
		if err := s.DropHeld(ctx, r.ID); err != nil && !errors.Is(err, ErrNotHeld) {
			return n, err
		}
		n++
	}
	return n, nil
}

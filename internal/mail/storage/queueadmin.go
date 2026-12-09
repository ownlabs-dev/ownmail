package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// What administrators do with the outbound queue (#176): list what waits,
// make it due now, take a message out. The queue package decides around
// deliveries running at the time.

// QueueList returns every message with recipients still pending, the
// oldest first; each carries only its pending recipients.
func (s *Store) QueueList(ctx context.Context) ([]QueuedMessage, error) {
	var out []QueuedMessage
	err := s.read(ctx, func(tx *repos) error {
		rcpts, err := tx.queueRcpts.Find(ctx, ablage.Query{Where: ablage.Eq("state", int64(RcptPending)), OrderBy: []ablage.Order{ablage.Asc("pos")}})
		if err != nil || len(rcpts) == 0 {
			return err
		}
		seen := map[string]bool{}
		var ids []string
		for _, r := range rcpts {
			if !seen[r.MessageID] {
				seen[r.MessageID] = true
				ids = append(ids, r.MessageID)
			}
		}
		msgs, err := tx.queue.Find(ctx, ablage.Query{Where: ablage.In("id", ids...), OrderBy: []ablage.Order{ablage.Asc("created")}})
		if err != nil {
			return err
		}
		out = joinRcpts(msgs, rcpts)
		return nil
	})
	return out, err
}

// QueueRetryAt makes the pending recipients of a message due at at; with
// domain set only those of that recipient domain. It returns how many it
// changed.
func (s *Store) QueueRetryAt(ctx context.Context, id, domain string, at time.Time) (int, error) {
	var n int64
	err := s.write(ctx, func(tx *repos, _ *changes) error {
		where := ablage.And(ablage.Eq("message_id", id), ablage.Eq("state", int64(RcptPending)))
		if domain != "" {
			where = ablage.And(where, ablage.Eq("domain", domain))
		}
		var err error
		n, err = tx.queueRcpts.UpdateWhere(ctx, where, ablage.Row{"next_try": sec(at)})
		return err
	})
	return int(n), err
}

// QueueRemove deletes a message with all its recipients, whatever their
// state, and its file. ErrNoMessage when it is not queued.
func (s *Store) QueueRemove(ctx context.Context, id string) error {
	var file string
	err := s.write(ctx, func(tx *repos, _ *changes) error {
		m, err := tx.queue.Get(ctx, id)
		if errors.Is(err, ablage.ErrNotFound) {
			return ErrNoMessage
		}
		if err != nil {
			return err
		}
		file = m.File
		return tx.queue.Delete(ctx, id) // the recipients go with it (cascade)
	})
	if err != nil {
		return err
	}
	// After the commit, as in QueueRemoveIfDone.
	if queueFileRe.MatchString(file) {
		os.Remove(filepath.Join(s.QueueDir(), file))
	}
	return nil
}

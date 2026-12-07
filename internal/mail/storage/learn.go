package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/ownlabs-dev/ablage"

	"github.com/ownlabs-dev/ownmail/internal/mail/bayes"
)

// The spam filter that learns (package bayes) keeps its models here: one
// per mailbox and one for the whole server (ServerModel), each a count of
// spam and ham messages and, per token, how many of them it was seen in.
//
// People teach it by moving or copying messages into Junk (spam) or out of
// Junk into another folder than Trash (ham). Copy and Move write a learning
// job in the same transaction, so none is lost; LearnPending works the jobs
// off, reading each message once and counting it in its mailbox's model
// and the server's. A message is learned once per model (by its file:
// copies share it); moving it the other way later takes the earlier
// lesson back first.

// ServerModel is the scope of the server's model.
const ServerModel = "*"

// Bounds of learning.
const (
	// maxLearnPerMove: of one move, only this many messages are learned.
	maxLearnPerMove = 500
	// Tokens a model keeps; beyond, the ones seen longest ago go.
	maxModelTokens  = 150_000
	maxServerTokens = 500_000
	learnChunk      = 500
)

// learnTokenRec: the id is scope ":" token (16 hex digits).
type learnTokenRec struct {
	ID    string `db:"id,id"`
	Scope string `db:"scope"`
	Spam  int64  `db:"spam"`
	Ham   int64  `db:"ham"`
	// Seen is the day (Unix days) the token was last learned.
	Seen int64 `db:"seen"`
}

// learnModelRec: the id is the scope; Spam and Ham count messages, Tokens
// the model's token rows.
type learnModelRec struct {
	ID     string `db:"id,id"`
	Spam   int64  `db:"spam"`
	Ham    int64  `db:"ham"`
	Tokens int64  `db:"tokens"`
}

// learnedRec: a message file learned in a model; the id is scope ":" file.
type learnedRec struct {
	ID    string `db:"id,id"`
	Scope string `db:"scope"`
	Spam  bool   `db:"spam"`
}

// learnJobRec: a message to learn.
type learnJobRec struct {
	ID        string    `db:"id,id"`
	StorageID string    `db:"storage_id"`
	File      string    `db:"file"`
	Spam      bool      `db:"spam"`
	Created   time.Time `db:"created,index"`
}

// learnClass tells what moving or copying from folder src to dst teaches:
// into Junk spam, out of Junk (not into Trash) ham.
func learnClass(src, dst folderRec) (spam, learn bool) {
	switch {
	case dst.SpecialUse == SpecialJunk && src.SpecialUse != SpecialJunk:
		return true, true
	case src.SpecialUse == SpecialJunk && dst.SpecialUse != SpecialJunk && dst.SpecialUse != SpecialTrash:
		return false, true
	}
	return false, false
}

// addLearnJobs records the files of messages to learn as spam or ham.
func (s *Store) addLearnJobs(ctx context.Context, tx *repos, ch *changes, id string, files []string, spam bool) error {
	if len(files) > maxLearnPerMove {
		files = files[:maxLearnPerMove]
	}
	now := s.now()
	for _, f := range files {
		if err := tx.learnJobs.Create(ctx, &learnJobRec{StorageID: id, File: f, Spam: spam, Created: now}); err != nil {
			return err
		}
	}
	if len(files) > 0 {
		ch.learn = true
	}
	return nil
}

// LearnWake is signalled after a write that added learning jobs.
func (s *Store) LearnWake() <-chan struct{} { return s.learnWake }

// LearnPending learns up to max waiting messages and returns how many
// jobs it took off (messages whose file is gone are dropped).
func (s *Store) LearnPending(ctx context.Context, max int) (int, error) {
	var jobs []learnJobRec
	err := s.read(ctx, func(tx *repos) error {
		var err error
		jobs, err = tx.learnJobs.Find(ctx, ablage.Query{OrderBy: []ablage.Order{ablage.Asc("created")}, Limit: max})
		return err
	})
	if err != nil {
		return 0, err
	}
	for _, j := range jobs {
		var tokens []uint64
		if f, err := s.Open(Message{storageID: j.StorageID, file: j.File}); err == nil {
			tokens = bayes.Tokens(f)
			f.Close()
		}
		err := s.write(ctx, func(tx *repos, _ *changes) error {
			if len(tokens) > 0 {
				for _, scope := range []string{j.StorageID, ServerModel} {
					if err := s.learn(ctx, tx, scope, j.File, tokens, j.Spam); err != nil {
						return err
					}
				}
			}
			return tx.learnJobs.Delete(ctx, j.ID)
		})
		if err != nil {
			return 0, err
		}
	}
	return len(jobs), nil
}

// learn counts tokens of message file in the model scope as spam or ham,
// taking back an earlier lesson of the other kind; a message learned the
// same way already is left alone.
func (s *Store) learn(ctx context.Context, tx *repos, scope, file string, tokens []uint64, spam bool) error {
	key := scope + ":" + file
	prev, err := tx.learned.Find(ctx, ablage.Query{Where: ablage.Eq("id", key)})
	if err != nil {
		return err
	}
	model, err := tx.learnModels.Find(ctx, ablage.Query{Where: ablage.Eq("id", scope)})
	if err != nil {
		return err
	}
	m := learnModelRec{ID: scope}
	if len(model) > 0 {
		m = model[0]
	}
	undo := false
	if len(prev) > 0 {
		if prev[0].Spam == spam {
			return nil
		}
		undo = true
	}
	day := s.now().Unix() / 86400
	for start := 0; start < len(tokens); start += learnChunk {
		chunk := tokens[start:min(start+learnChunk, len(tokens))]
		ids := make([]any, len(chunk))
		for i, t := range chunk {
			ids[i] = tokenID(scope, t)
		}
		rows, err := tx.learnTokens.Find(ctx, ablage.Query{Where: ablage.In("id", ids...)})
		if err != nil {
			return err
		}
		have := make(map[string]learnTokenRec, len(rows))
		for _, r := range rows {
			have[r.ID] = r
		}
		for _, idv := range ids {
			id := idv.(string)
			r, ok := have[id]
			if !ok {
				r = learnTokenRec{ID: id, Scope: scope}
			}
			if undo {
				if spam {
					r.Ham = max(r.Ham-1, 0)
				} else {
					r.Spam = max(r.Spam-1, 0)
				}
			}
			if spam {
				r.Spam++
			} else {
				r.Ham++
			}
			r.Seen = day
			if ok {
				err = tx.learnTokens.Patch(ctx, id, ablage.Row{"spam": r.Spam, "ham": r.Ham, "seen": r.Seen})
			} else {
				err = tx.learnTokens.Create(ctx, &r)
				m.Tokens++
			}
			if err != nil {
				return err
			}
		}
	}
	if undo {
		if spam {
			m.Ham = max(m.Ham-1, 0)
		} else {
			m.Spam = max(m.Spam-1, 0)
		}
		if err := tx.learned.Patch(ctx, key, ablage.Row{"spam": spam}); err != nil {
			return err
		}
	} else if err := tx.learned.Create(ctx, &learnedRec{ID: key, Scope: scope, Spam: spam}); err != nil {
		return err
	}
	if spam {
		m.Spam++
	} else {
		m.Ham++
	}
	limit := int64(maxModelTokens)
	if scope == ServerModel {
		limit = maxServerTokens
	}
	if over := m.Tokens - limit; over > 0 {
		// Forget the tokens seen longest ago, a tenth more than needed so
		// this does not happen on every message.
		old, err := tx.learnTokens.Find(ctx, ablage.Query{Where: ablage.Eq("scope", scope),
			OrderBy: []ablage.Order{ablage.Asc("seen")}, Limit: int(over + limit/10)})
		if err != nil {
			return err
		}
		ids := make([]any, len(old))
		for i, r := range old {
			ids[i] = r.ID
		}
		for start := 0; start < len(ids); start += learnChunk {
			n, err := tx.learnTokens.DeleteWhere(ctx, ablage.In("id", ids[start:min(start+learnChunk, len(ids))]...))
			if err != nil {
				return err
			}
			m.Tokens -= n
		}
	}
	if len(model) > 0 {
		return tx.learnModels.Patch(ctx, scope, ablage.Row{"spam": m.Spam, "ham": m.Ham, "tokens": m.Tokens})
	}
	return tx.learnModels.Create(ctx, &m)
}

func tokenID(scope string, t uint64) string { return fmt.Sprintf("%s:%016x", scope, t) }

// Judgement is what the models say about a message for one mailbox.
type Judgement struct {
	// Probability: near 1 spam, near 0 ham, 0.5 unsure.
	Probability float64
	// Model is the scope that judged: the mailbox's storage id, or
	// ServerModel when the mailbox's own model has not learned enough.
	// "" when no model has.
	Model string
}

// Judge judges a message's tokens (bayes.Tokens) for mailbox id: with its
// own model once it learned enough, else with the server's.
func (s *Store) Judge(ctx context.Context, id string, tokens []uint64) (Judgement, error) {
	var j Judgement
	if len(tokens) == 0 {
		return Judgement{Probability: 0.5}, nil
	}
	err := s.read(ctx, func(tx *repos) error {
		models, err := tx.learnModels.Find(ctx, ablage.Query{Where: ablage.In("id", id, ServerModel)})
		if err != nil {
			return err
		}
		var use *learnModelRec
		for _, want := range []string{id, ServerModel} {
			for i := range models {
				if models[i].ID == want && use == nil && bayes.Trained(models[i].Spam, models[i].Ham) {
					use = &models[i]
				}
			}
		}
		if use == nil {
			j.Probability = 0.5
			return nil
		}
		counts := make(map[uint64]bayes.Counts, len(tokens))
		byID := make(map[string]uint64, len(tokens))
		for start := 0; start < len(tokens); start += learnChunk {
			chunk := tokens[start:min(start+learnChunk, len(tokens))]
			ids := make([]any, len(chunk))
			for i, t := range chunk {
				tid := tokenID(use.ID, t)
				ids[i] = tid
				byID[tid] = t
			}
			rows, err := tx.learnTokens.Find(ctx, ablage.Query{Where: ablage.In("id", ids...)})
			if err != nil {
				return err
			}
			for _, r := range rows {
				counts[byID[r.ID]] = bayes.Counts{Spam: r.Spam, Ham: r.Ham}
			}
		}
		j.Model = use.ID
		j.Probability = bayes.Probability(tokens, counts, use.Spam, use.Ham)
		return nil
	})
	return j, err
}

// LearnedCounts are how many spam and ham messages a model learned.
func (s *Store) LearnedCounts(ctx context.Context, scope string) (spam, ham int64, err error) {
	err = s.read(ctx, func(tx *repos) error {
		list, err := tx.learnModels.Find(ctx, ablage.Query{Where: ablage.Eq("id", scope)})
		if err == nil && len(list) > 0 {
			spam, ham = list[0].Spam, list[0].Ham
		}
		return err
	})
	return spam, ham, err
}

// deleteLearned removes a mailbox's model and its waiting jobs (what it
// taught the server's model stays).
func deleteLearned(ctx context.Context, tx *repos, id string) error {
	for _, del := range []func() (int64, error){
		func() (int64, error) { return tx.learnTokens.DeleteWhere(ctx, ablage.Eq("scope", id)) },
		func() (int64, error) { return tx.learned.DeleteWhere(ctx, ablage.Eq("scope", id)) },
		func() (int64, error) { return tx.learnModels.DeleteWhere(ctx, ablage.Eq("id", id)) },
		func() (int64, error) { return tx.learnJobs.DeleteWhere(ctx, ablage.Eq("storage_id", id)) },
	} {
		if _, err := del(); err != nil {
			return err
		}
	}
	return nil
}

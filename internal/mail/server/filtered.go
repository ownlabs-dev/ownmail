package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/lang"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// The record of filtered mail (#157) and what each mailbox's spam filter
// learned, on the admin socket. Who may ask is decided by the control
// plane.

func (s *Server) filteredRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+config.PathFiltered, s.handleFiltered)
	mux.HandleFunc("POST "+config.PathFilteredMove, s.handleFilteredMove)
	mux.HandleFunc("POST "+config.PathFilteredRelease, s.handleFilteredRelease)
	mux.HandleFunc("POST "+config.PathFilteredDelete, s.handleFilteredDelete)
	mux.HandleFunc("GET "+config.PathLearned, s.handleLearned)
	mux.HandleFunc("DELETE "+config.PathLearned, s.handleForgetLearned)
}

func filteredEntry(f storage.Filtered) config.FilteredEntry {
	return config.FilteredEntry{ID: f.ID, At: f.At, Domain: f.Domain, Recipient: f.Recipient, Sender: f.Sender, From: f.From,
		Subject: f.Subject, Outcome: f.Outcome, Reasons: f.Reasons, Moved: f.Moved, Movable: f.Movable, Releasable: f.Releasable}
}

func (s *Server) handleFiltered(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	q := storage.FilteredQuery{Domain: v.Get("domain"), Text: v.Get("q"), Cursor: v.Get("cursor")}
	if !config.ValidDomain(q.Domain) || len(q.Text) > 200 {
		http.Error(w, "domain not valid or search text too long", http.StatusBadRequest)
		return
	}
	page, err := s.store.SearchFiltered(r.Context(), q)
	if errors.Is(err, storage.ErrInvalidName) {
		http.Error(w, "cursor not valid", http.StatusBadRequest)
		return
	}
	if err != nil {
		s.internalError(w, "filtered mail", err)
		return
	}
	out := config.FilteredResult{Entries: make([]config.FilteredEntry, 0, len(page.Entries)), Next: page.Next}
	for _, e := range page.Entries {
		out.Entries = append(out.Entries, filteredEntry(e))
	}
	writeJSON(w, out)
}

func (s *Server) handleFilteredMove(w http.ResponseWriter, r *http.Request) {
	var in struct{ Domain, ID string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || !config.ValidDomain(in.Domain) {
		http.Error(w, "domain and id needed", http.StatusBadRequest)
		return
	}
	e, err := s.store.MoveFilteredToInbox(r.Context(), in.Domain, in.ID)
	if errors.Is(err, storage.ErrNotMovable) {
		http.Error(w, "this message is no longer in Junk", http.StatusConflict)
		return
	}
	if err != nil {
		s.internalError(w, "move out of Junk", err)
		return
	}
	writeJSON(w, filteredEntry(e))
}

// heldWarning is put in front of the subject of a message released from
// the quarantine, in the language of the mailbox's person.
var heldWarning = lang.Catalog{
	"subject": {
		lang.English: "[Dangerous attachment]",
		lang.German:  "[Gefährlicher Anhang]",
	},
}

func (s *Server) handleFilteredRelease(w http.ResponseWriter, r *http.Request) {
	var in struct{ Domain, ID string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || !config.ValidDomain(in.Domain) || in.ID == "" {
		http.Error(w, "domain and id needed", http.StatusBadRequest)
		return
	}
	warning := func(storageID string) string {
		l, _ := s.store.Language(r.Context(), storageID)
		return heldWarning.Text(lang.Of(l), "subject")
	}
	e, err := s.store.ReleaseQuarantined(r.Context(), in.Domain, in.ID, warning)
	switch {
	case errors.Is(err, storage.ErrNotQuarantined):
		http.Error(w, "this message is no longer held", http.StatusConflict)
		return
	case errors.Is(err, storage.ErrOverQuota):
		http.Error(w, "the mailbox is full", http.StatusInsufficientStorage)
		return
	case err != nil:
		s.internalError(w, "release from the quarantine", err)
		return
	}
	s.log.Info("mail: message released from the quarantine", "domain", in.Domain)
	writeJSON(w, filteredEntry(e))
}

func (s *Server) handleFilteredDelete(w http.ResponseWriter, r *http.Request) {
	var in struct{ Domain, ID string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || !config.ValidDomain(in.Domain) || in.ID == "" {
		http.Error(w, "domain and id needed", http.StatusBadRequest)
		return
	}
	e, err := s.store.DeleteQuarantined(r.Context(), in.Domain, in.ID)
	if errors.Is(err, storage.ErrNotQuarantined) {
		http.Error(w, "no such held message", http.StatusNotFound)
		return
	}
	if err != nil {
		s.internalError(w, "delete from the quarantine", err)
		return
	}
	writeJSON(w, filteredEntry(e))
}

func (s *Server) handleLearned(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("storage_id")
	if !config.ValidStorageID(id) {
		http.Error(w, "storage id not valid", http.StatusBadRequest)
		return
	}
	spam, ham, err := s.store.LearnedCounts(r.Context(), id)
	if err != nil {
		s.internalError(w, "learned counts", err)
		return
	}
	writeJSON(w, config.LearnedCounts{Spam: spam, Ham: ham})
}

func (s *Server) handleForgetLearned(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("storage_id")
	if !config.ValidStorageID(id) {
		http.Error(w, "storage id not valid", http.StatusBadRequest)
		return
	}
	if err := s.store.ForgetLearned(r.Context(), id); err != nil {
		s.internalError(w, "forget learned", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// sweepFiltered removes, once an hour, entries of the record older than
// storage.FilteredFor.
func (s *Server) sweepFiltered(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		if n, err := s.store.SweepFiltered(ctx); err != nil {
			if ctx.Err() == nil {
				s.log.Error("mail: sweep the record of filtered mail", "err", err)
			}
		} else if n > 0 {
			s.log.Info("mail: old entries of filtered mail removed", "entries", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

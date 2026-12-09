package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/queue"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// The outgoing queue for administrators (#176) on the admin socket. Who
// may see or change which message is decided by the control plane, from
// the sender domain reported here.

func (s *Server) queueRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+config.PathQueue, s.handleQueue)
	mux.HandleFunc("GET "+config.PathQueueMessage, s.handleQueuedMessage)
	mux.HandleFunc("POST "+config.PathQueueRetry, s.handleQueueRetry)
	mux.HandleFunc("POST "+config.PathQueueRemove, s.handleQueueRemove)
}

var queueIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// senderDomain is the configured domain m comes from: that of its mailbox,
// else that of its envelope sender; "" for none.
func senderDomain(dir *directory.Directory, m storage.QueuedMessage) string {
	if m.StorageID != "" {
		if mb, ok := dir.MailboxByStorageID(m.StorageID); ok {
			if _, d, ok := config.SplitAddress(mb.Address); ok {
				return strings.ToLower(d)
			}
		}
	}
	if _, d, ok := config.SplitAddress(m.Sender); ok {
		d = strings.ToLower(d)
		if _, ok := dir.Domain(d); ok {
			return d
		}
	}
	return ""
}

func queuedMessage(dir *directory.Directory, m storage.QueuedMessage) config.QueuedMessage {
	out := config.QueuedMessage{ID: m.ID, Sender: m.Sender, SenderDomain: senderDomain(dir, m), Queued: m.Created, Size: m.Size,
		Recipients: make([]config.QueuedRecipient, 0, len(m.Rcpts))}
	for _, r := range m.Rcpts {
		out.Recipients = append(out.Recipients, config.QueuedRecipient{Address: r.Address, Domain: r.Domain, Attempts: r.Attempts,
			NextTry: r.NextTry, LastAnswer: r.LastError})
	}
	return out
}

// queueFrom lists the waiting messages from senderDomains (all when nil).
func (s *Server) queueFrom(r *http.Request, senderDomains []string, anySender bool) ([]config.QueuedMessage, error) {
	list, err := s.queue.List(r.Context())
	if err != nil {
		return nil, err
	}
	dir := s.Directory()
	out := make([]config.QueuedMessage, 0, len(list))
	for _, m := range list {
		qm := queuedMessage(dir, m)
		if anySender || qm.SenderDomain != "" && slices.Contains(senderDomains, qm.SenderDomain) {
			out = append(out, qm)
		}
	}
	return out, nil
}

func validDomains(ds []string) bool {
	for _, d := range ds {
		if !config.ValidDomain(d) {
			return false
		}
	}
	return true
}

func (s *Server) handleQueue(w http.ResponseWriter, r *http.Request) {
	domains := r.URL.Query()["domain"]
	if !validDomains(domains) {
		http.Error(w, "domain not valid", http.StatusBadRequest)
		return
	}
	list, err := s.queueFrom(r, domains, len(domains) == 0)
	if err != nil {
		s.internalError(w, "queue", err)
		return
	}
	out := config.QueueList{Messages: list, Total: len(list)}
	if len(out.Messages) > config.MaxQueueList {
		out.Messages = out.Messages[:config.MaxQueueList]
	}
	writeJSON(w, out)
}

func (s *Server) handleQueuedMessage(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if !queueIDRe.MatchString(id) {
		http.Error(w, "id not valid", http.StatusBadRequest)
		return
	}
	m, err := s.queue.Message(r.Context(), id)
	if errors.Is(err, storage.ErrNoMessage) {
		http.Error(w, "this message is not waiting to be sent", http.StatusNotFound)
		return
	}
	if err != nil {
		s.internalError(w, "queued message", err)
		return
	}
	writeJSON(w, queuedMessage(s.Directory(), m))
}

func (s *Server) handleQueueRetry(w http.ResponseWriter, r *http.Request) {
	var in config.QueueRetry
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil ||
		in.ID != "" && !queueIDRe.MatchString(in.ID) || in.Domain != "" && !config.ValidDomain(in.Domain) ||
		in.ID == "" && in.Domain == "" || !validDomains(in.SenderDomains) {
		http.Error(w, "a message or a recipient domain is needed", http.StatusBadRequest)
		return
	}
	var ids []string
	if in.ID != "" {
		ids = []string{in.ID}
	} else {
		list, err := s.queueFrom(r, in.SenderDomains, in.AnySender)
		if err != nil {
			s.internalError(w, "queue", err)
			return
		}
		for _, m := range list {
			if slices.ContainsFunc(m.Recipients, func(rc config.QueuedRecipient) bool { return rc.Domain == in.Domain }) {
				ids = append(ids, m.ID)
			}
		}
	}
	var out config.QueueRetried
	for _, id := range ids {
		n, err := s.queue.RetryNow(r.Context(), id, in.Domain)
		if errors.Is(err, storage.ErrNoMessage) {
			if in.ID != "" {
				http.Error(w, "this message is not waiting to be sent", http.StatusNotFound)
				return
			}
			continue // sent or removed meanwhile
		}
		if err != nil {
			s.internalError(w, "retry", err)
			return
		}
		if n > 0 {
			out.Messages++
			out.Recipients += n
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleQueueRemove(w http.ResponseWriter, r *http.Request) {
	var in config.QueueRemove
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil || !queueIDRe.MatchString(in.ID) {
		http.Error(w, "id needed", http.StatusBadRequest)
		return
	}
	err := s.queue.Remove(r.Context(), in.ID, in.Bounce)
	switch {
	case errors.Is(err, storage.ErrNoMessage):
		http.Error(w, "this message is not waiting to be sent", http.StatusNotFound)
	case errors.Is(err, queue.ErrBusy):
		http.Error(w, "this message is being delivered right now", http.StatusConflict)
	case err != nil:
		s.internalError(w, "remove from the queue", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

package api

import (
	"net/http"
)

// The outgoing queue for administrators (#176). internal/control decides
// who may see and change which message.

func (s *Server) mailQueueRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mail/queue", s.mailQueue)
	mux.HandleFunc("POST /api/mail/queue/{id}/retry", s.retryQueued)
	mux.HandleFunc("POST /api/mail/queue/retry-domain", s.retryQueueDomain)
	mux.HandleFunc("POST /api/mail/queue/{id}/remove", s.removeQueued)
}

func (s *Server) mailQueue(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailQueueList(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) retryQueued(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.RetryQueuedMessage(r.Context(), actorOf(r), r.PathValue("id"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) retryQueueDomain(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Domain string `json:"domain"`
	}
	if !decodeJSON(w, r, &in, `{"domain":"example.com"}`) {
		return
	}
	v, err := s.Control.RetryQueueDomain(r.Context(), actorOf(r), in.Domain)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) removeQueued(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Bounce bool `json:"bounce"`
	}
	if !decodeJSON(w, r, &in, `{"bounce":true}`) {
		return
	}
	if err := s.Control.RemoveQueuedMessage(r.Context(), actorOf(r), r.PathValue("id"), in.Bounce); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

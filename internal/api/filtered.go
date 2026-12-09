package api

import (
	"net/http"
)

// Filtered mail of a domain and what a mailbox's spam filter learned
// (#157). internal/control decides who may and records every look.

func (s *Server) filteredRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mail/domains/{domain}/filtered", s.filteredMail)
	mux.HandleFunc("POST /api/mail/domains/{domain}/filtered/{id}/to-inbox", s.filteredToInbox)
	mux.HandleFunc("POST /api/mail/domains/{domain}/filtered/{id}/release", s.filteredRelease)
	mux.HandleFunc("DELETE /api/mail/domains/{domain}/filtered/{id}", s.filteredDelete)
	mux.HandleFunc("GET /api/mail/mailboxes/{id}/learned", s.mailboxLearned)
	mux.HandleFunc("DELETE /api/mail/mailboxes/{id}/learned", s.forgetMailboxLearned)
}

func (s *Server) filteredMail(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	v, err := s.Control.FilteredMail(r.Context(), actorOf(r), r.PathValue("domain"), q.Get("q"), q.Get("cursor"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) filteredToInbox(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MoveFilteredToInbox(r.Context(), actorOf(r), r.PathValue("domain"), r.PathValue("id"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) filteredRelease(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.ReleaseQuarantined(r.Context(), actorOf(r), r.PathValue("domain"), r.PathValue("id"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) filteredDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.Control.DeleteQuarantined(r.Context(), actorOf(r), r.PathValue("domain"), r.PathValue("id")); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) mailboxLearned(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailboxLearned(r.Context(), actorOf(r), r.PathValue("id"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) forgetMailboxLearned(w http.ResponseWriter, r *http.Request) {
	if err := s.Control.ForgetMailboxLearned(r.Context(), actorOf(r), r.PathValue("id")); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

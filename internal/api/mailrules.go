package api

import (
	"net/http"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

// Out-of-office and forwarding of a mailbox for its domain owner
// (internal/control/mailrules.go).
func (s *Server) mailRulesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mail/mailboxes/{id}/rules", s.getMailboxRules)
	mux.HandleFunc("PUT /api/mail/mailboxes/{id}/out-of-office", s.setMailboxOutOfOffice)
	mux.HandleFunc("PUT /api/mail/mailboxes/{id}/forwarding", s.setMailboxForwarding)
	mux.HandleFunc("PUT /api/mail/mailboxes/{id}/may-forward", s.setMailboxMayForward)
	mux.HandleFunc("PUT /api/mail/mailboxes/{id}/may-use-ai", s.setMailboxMayUseAI)
	mux.HandleFunc("PUT /api/mail/domains/{domain}/may-use-ai", s.setMailDomainMayUseAI)
	mux.HandleFunc("PUT /api/mail/domains/{domain}/signature", s.setMailDomainSignature)
	mux.HandleFunc("PUT /api/mail/domains/{domain}/plus-addressing", s.setMailDomainPlusAddressing)
	mux.HandleFunc("PUT /api/mail/domains/{domain}/relay", s.setMailDomainRelay)
	mux.HandleFunc("POST /api/mail/domains/{domain}/relay/test", s.testMailDomainRelay)
}

func (s *Server) getMailboxRules(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, err := s.Control.MailboxRulesOf(r.Context(), actorOf(r), id)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) setMailboxOutOfOffice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Enabled bool   `json:"enabled"`
		Subject string `json:"subject"`
		Text    string `json:"text"`
		Start   string `json:"start"`
		End     string `json:"end"`
		Zone    string `json:"zone"`
		Days    int    `json:"days"`
		Replace bool   `json:"replace"`
	}
	if !decodeJSON(w, r, &body, `{"enabled": true, "subject": "Out of office", "text": "…", "start": "2026-12-01", "end": "2026-12-24", "zone": "+0100", "days": 7, "replace": false}`) {
		return
	}
	v, err := s.Control.SetMailboxOutOfOffice(r.Context(), actorOf(r), id, control.OutOfOfficeInput{
		Enabled: body.Enabled, Subject: body.Subject, Text: body.Text, Start: body.Start, End: body.End,
		Zone: body.Zone, Days: body.Days, Replace: body.Replace,
	})
	answer(w, http.StatusOK, v, err)
}

func (s *Server) setMailboxForwarding(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Enabled  bool   `json:"enabled"`
		To       string `json:"to"`
		KeepCopy bool   `json:"keep_copy"`
		Replace  bool   `json:"replace"`
	}
	if !decodeJSON(w, r, &body, `{"enabled": true, "to": "someone@example.com", "keep_copy": true, "replace": false}`) {
		return
	}
	v, err := s.Control.SetMailboxForwarding(r.Context(), actorOf(r), id, control.ForwardingInput{
		Enabled: body.Enabled, To: body.To, KeepCopy: body.KeepCopy, Replace: body.Replace,
	})
	answer(w, http.StatusOK, v, err)
}

func (s *Server) setMailboxMayForward(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Allowed bool `json:"allowed"`
	}
	if !decodeJSON(w, r, &body, `{"allowed": false}`) {
		return
	}
	if err := s.Control.SetMailboxMayForward(r.Context(), actorOf(r), id, body.Allowed); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mayUseAIBody reads {"allowed": bool}; a missing value is refused rather
// than taken as "off".
func mayUseAIBody(w http.ResponseWriter, r *http.Request) (bool, bool) {
	var body struct {
		Allowed *bool `json:"allowed"`
	}
	if !decodeJSON(w, r, &body, `{"allowed": false}`) {
		return false, false
	}
	if body.Allowed == nil {
		writeError(w, http.StatusBadRequest, `say whether AI programs may be used: {"allowed": false}`)
		return false, false
	}
	return *body.Allowed, true
}

// setMailboxMayUseAI allows or forbids using a mailbox from AI programs.
func (s *Server) setMailboxMayUseAI(w http.ResponseWriter, r *http.Request) {
	allowed, ok := mayUseAIBody(w, r)
	if !ok {
		return
	}
	v, err := s.Control.SetMailboxMayUseAI(r.Context(), actorOf(r), r.PathValue("id"), allowed)
	answer(w, http.StatusOK, v, err)
}

// setMailDomainMayUseAI allows or forbids using the mailboxes of a domain
// from AI programs.
func (s *Server) setMailDomainMayUseAI(w http.ResponseWriter, r *http.Request) {
	allowed, ok := mayUseAIBody(w, r)
	if !ok {
		return
	}
	v, err := s.Control.SetMailDomainMayUseAI(r.Context(), actorOf(r), r.PathValue("domain"), allowed)
	answer(w, http.StatusOK, v, err)
}

// setMailDomainSignature sets whether the mailbox's signature is added to
// mail sent from the domain to outside addresses.
func (s *Server) setMailDomainSignature(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Add *bool `json:"add"`
	}
	if !decodeJSON(w, r, &body, `{"add": true}`) {
		return
	}
	if body.Add == nil {
		writeError(w, http.StatusBadRequest, `say whether the signature is added: {"add": true}`)
		return
	}
	v, err := s.Control.SetMailDomainAddSignature(r.Context(), actorOf(r), r.PathValue("domain"), *body.Add)
	answer(w, http.StatusOK, v, err)
}

// setMailDomainPlusAddressing sets whether mail to "name+tag@" of the
// domain goes where "name@" goes.
func (s *Server) setMailDomainPlusAddressing(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On *bool `json:"on"`
	}
	if !decodeJSON(w, r, &body, `{"on": true}`) {
		return
	}
	if body.On == nil {
		writeError(w, http.StatusBadRequest, `say whether tagged addresses are taken: {"on": true}`)
		return
	}
	v, err := s.Control.SetMailDomainPlusAddressing(r.Context(), actorOf(r), r.PathValue("domain"), *body.On)
	answer(w, http.StatusOK, v, err)
}

// setMailDomainRelay sets the domain's own relay for outgoing mail:
// {"host", "port", "username", "password"}; {"host": ""} removes it, a
// password left out keeps the saved one for the same relay and user.
func (s *Server) setMailDomainRelay(w http.ResponseWriter, r *http.Request) {
	var body control.RelayInput
	if !decodeJSON(w, r, &body, `{"host": "smtp.example.com", "port": 465, "username": "…", "password": "…"}`) {
		return
	}
	v, err := s.Control.SetMailDomainRelay(r.Context(), actorOf(r), r.PathValue("domain"), body)
	answer(w, http.StatusOK, v, err)
}

// testMailDomainRelay connects to a relay for the domain and signs in,
// without saving (the password left out uses the domain's saved one for
// the same relay and user).
func (s *Server) testMailDomainRelay(w http.ResponseWriter, r *http.Request) {
	var body control.RelayInput
	if !decodeJSON(w, r, &body, `{"host": "smtp.example.com", "port": 465, "username": "…", "password": "…"}`) {
		return
	}
	v, err := s.Control.TestMailDomainRelay(r.Context(), actorOf(r), r.PathValue("domain"), body)
	answer(w, http.StatusOK, v, err)
}

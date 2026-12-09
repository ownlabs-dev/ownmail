package api

import (
	"encoding/json"
	"net/http"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

func (s *Server) settingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", s.getSettings)
	mux.HandleFunc("PUT /api/settings", s.putSettings)
	mux.HandleFunc("POST /api/settings/relay/test", s.testMailRelay)
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("GET /api/settings/error-reports", s.getErrorReports)
	mux.HandleFunc("PUT /api/settings/error-reports", s.putErrorReports)
}

func (s *Server) getErrorReports(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.ErrorReports(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

// putErrorReports turns anonymous error reports on or off: {"on": true}.
func (s *Server) putErrorReports(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On *bool `json:"on"`
	}
	if !decodeJSON(w, r, &body, `{"on": true}`) {
		return
	}
	if body.On == nil {
		writeError(w, http.StatusBadRequest, `say whether to send error reports: {"on": true} or {"on": false}`)
		return
	}
	v, err := s.Control.SetErrorReports(r.Context(), actorOf(r), *body.On)
	answer(w, http.StatusOK, v, err)
}

// status: the version of this OwnMail (signed in only: the exact version
// is of no use to visitors and of some use to attackers).
func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.Status(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.Settings(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

// stringList decodes an optional list: missing or null leaves it unchanged
// (nil), [] clears it.
func stringList(raw *json.RawMessage) (*[]string, bool) {
	if raw == nil || string(*raw) == "null" {
		return nil, true
	}
	var list []string
	if err := json.Unmarshal(*raw, &list); err != nil {
		return nil, false
	}
	if list == nil {
		list = []string{}
	}
	return &list, true
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	// A field that is missing (or null) stays unchanged; "" or [] clears it.
	var body struct {
		MailHost          *string          `json:"mail_host"`
		PostmasterAddress *string          `json:"postmaster_address"`
		ServerIPs         *json.RawMessage `json:"server_ips"`
		ACMEEmail         *string          `json:"acme_email"`
		// null or missing: unchanged; [] turns blocklists off.
		MailBlocklists        *json.RawMessage `json:"mail_blocklists"`
		MailBlocklistsDefault *bool            `json:"mail_blocklists_default"`
		MailJunkScore         *float64         `json:"mail_junk_score"`
		MailGreylisting       *bool            `json:"mail_greylisting"`
		// mail_malware_lists: "cymru", "spamhaus"; [] turns them off.
		MailMalwareLists *[]string `json:"mail_malware_lists"`
		// mail_relay: missing or null unchanged; {"host": ""} removes it;
		// a password left out keeps the saved one for the same relay and user.
		MailRelay *control.RelayInput `json:"mail_relay"`
		// mail_incoming_relays: missing or null unchanged; [] removes them;
		// a list replaces them (password session only).
		MailIncomingRelays *[]control.IncomingRelay `json:"mail_incoming_relays"`
		// mail_check_service: the checking service; "" for the default.
		MailCheckService *string `json:"mail_check_service"`
		ReachCheckURL    *string `json:"reach_check_url"`
	}
	example := `{"mail_host": "mail.example.com", "postmaster_address": "you@example.com", "server_ips": ["203.0.113.5"], "acme_email": "you@example.com"}`
	if !decodeJSON(w, r, &body, example) {
		return
	}
	u := control.SettingsUpdate{MailHost: body.MailHost, PostmasterAddress: body.PostmasterAddress, ACMEEmail: body.ACMEEmail,
		MailBlocklistsDefault: body.MailBlocklistsDefault, MailJunkScore: body.MailJunkScore, MailGreylisting: body.MailGreylisting,
		MailRelay: body.MailRelay, MailIncomingRelays: body.MailIncomingRelays, MailCheckService: body.MailCheckService, ReachCheckURL: body.ReachCheckURL, MailMalwareLists: body.MailMalwareLists}
	var ok bool
	if u.MailBlocklists, ok = stringList(body.MailBlocklists); !ok {
		writeError(w, http.StatusBadRequest, `the blocklists must be a list of names like ["zen.spamhaus.org"]`)
		return
	}
	if u.ServerIPs, ok = stringList(body.ServerIPs); !ok {
		writeError(w, http.StatusBadRequest, `the server addresses must be a list like ["203.0.113.5"]`)
		return
	}
	v, err := s.Control.UpdateSettings(r.Context(), actorOf(r), u)
	answer(w, http.StatusOK, v, err)
}

// testMailRelay connects to a relay and signs in, without saving:
// {"host", "port", "username", "password"} (the password left out uses the
// saved one for the same relay and user).
func (s *Server) testMailRelay(w http.ResponseWriter, r *http.Request) {
	var body control.RelayInput
	if !decodeJSON(w, r, &body, `{"host": "smtp.example.com", "port": 465, "username": "…", "password": "…"}`) {
		return
	}
	v, err := s.Control.TestMailRelay(r.Context(), actorOf(r), body)
	answer(w, http.StatusOK, v, err)
}

package api

import (
	"net/http"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

func (s *Server) mailRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mail/status", s.mailStatus)
	mux.HandleFunc("GET /api/mail/traffic", s.mailTraffic)
	mux.HandleFunc("POST /api/mail/checks/outbound", s.mailOutbound)
	mux.HandleFunc("GET /api/mail/health", s.mailHealth)
	mux.HandleFunc("GET /api/mail/readiness", s.mailReadiness)
	mux.HandleFunc("GET /api/mail/reach", s.mailReach)
	mux.HandleFunc("POST /api/mail/reach", s.startMailReach)
	mux.HandleFunc("GET /api/mail/domains", s.listMailDomains)
	mux.HandleFunc("POST /api/mail/domains", s.enableMailDomain)
	mux.HandleFunc("GET /api/mail/domains/{domain}", s.getMailDomain)
	mux.HandleFunc("DELETE /api/mail/domains/{domain}", s.deleteMailDomain)
	mux.HandleFunc("POST /api/mail/domains/{domain}/check", s.checkMailDomain)
	mux.HandleFunc("POST /api/mail/domains/{domain}/activate", s.activateMailDomain)
	mux.HandleFunc("GET /api/mail/domains/{domain}/records", s.mailRecords)
	mux.HandleFunc("PUT /api/mail/domains/{domain}/mta-sts", s.setMailDomainMTASTS)
	mux.HandleFunc("GET /api/mail/domains/{domain}/tls-reports", s.mailTLSReports)
	mux.HandleFunc("GET /api/mail/domains/{domain}/deliverability", s.mailDeliverability)
	mux.HandleFunc("POST /api/mail/domains/{domain}/deliverability", s.startDeliverabilityCheck)
	mux.HandleFunc("POST /api/mail/domains/{domain}/dkim-change", s.startDKIMKeyChange)
	mux.HandleFunc("DELETE /api/mail/domains/{domain}/dkim-change", s.cancelDKIMKeyChange)
	mux.HandleFunc("GET /api/mail/domains/{domain}/mailboxes", s.listMailboxes)
	mux.HandleFunc("POST /api/mail/domains/{domain}/mailboxes", s.createMailbox)
	mux.HandleFunc("GET /api/mail/domains/{domain}/aliases", s.listMailAliases)
	mux.HandleFunc("POST /api/mail/domains/{domain}/aliases", s.createMailAlias)
	mux.HandleFunc("GET /api/mail/mailboxes", s.listMailboxes)
	mux.HandleFunc("GET /api/mail/mailboxes/{id}", s.getMailbox)
	mux.HandleFunc("PATCH /api/mail/mailboxes/{id}", s.setMailboxLimits)
	mux.HandleFunc("DELETE /api/mail/mailboxes/{id}", s.deleteMailbox)
	mux.HandleFunc("POST /api/mail/mailboxes/{id}/password", s.setMailboxPassword)
	mux.HandleFunc("POST /api/mail/mailboxes/{id}/unblock", s.unblockMailbox)
	mux.HandleFunc("POST /api/mail/mailboxes/{id}/two-factor/off", s.turnOffMailboxTwoFactor)
	mux.HandleFunc("GET /api/mail/mailboxes/{id}/apple-profile", s.appleMailProfile)
	mux.HandleFunc("GET "+ProxyCertificatePath, s.proxyCertificate)
	mux.HandleFunc("PUT /api/mail/domains/{domain}/client-host", s.setMailDomainClientHost)
	mux.HandleFunc("PUT /api/mail/mailboxes/{id}/kind", s.setMailboxKind)
	mux.HandleFunc("PUT /api/mail/mailboxes/{id}/keep-sent-copy", s.setMailboxKeepSentCopy)
	mux.HandleFunc("PUT /api/mail/mailboxes/{id}/booking", s.setMailboxBooking)
	mux.HandleFunc("PUT /api/mail/mailboxes/{id}/backup", s.setMailboxBackup)
	mux.HandleFunc("GET /api/mail/mailbox-kinds", s.mailboxKinds)
	mux.HandleFunc("PUT /api/mail/mailboxes/{id}/grants", s.setMailboxGrant)
	mux.HandleFunc("DELETE /api/mail/mailboxes/{id}/grants/{grantee}", s.removeMailboxGrant)
	mux.HandleFunc("GET /api/mail/aliases", s.listMailAliases)
	mux.HandleFunc("GET /api/mail/aliases/{id}", s.getMailAlias)
	mux.HandleFunc("PUT /api/mail/aliases/{id}", s.updateMailAlias)
	mux.HandleFunc("DELETE /api/mail/aliases/{id}", s.deleteMailAlias)
}

// answer writes v with status, or the failure (a change that was saved but
// not applied yet is a NotSynced failure, 502, like in the other areas).
func answer(w http.ResponseWriter, status int, v any, err error) {
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, status, v)
}

func (s *Server) mailStatus(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailStatus(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) mailTraffic(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailTraffic(r.Context(), actorOf(r), r.URL.Query().Get("range"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) mailOutbound(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.CheckMailOutbound(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) mailHealth(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailHealth(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) mailReadiness(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailReadiness(r.Context(), actorOf(r), r.URL.Query().Get("host"))
	answer(w, http.StatusOK, v, err)
}

// mailReach is the check from outside: whether it can run and its last
// result.
func (s *Server) mailReach(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.ReachCheck(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

// startMailReach asks the checking service to connect to the mail ports;
// the result is read with GET.
func (s *Server) startMailReach(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.StartReachCheck(r.Context(), actorOf(r))
	answer(w, http.StatusAccepted, v, err)
}

func (s *Server) mailRecords(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailRecords(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) listMailDomains(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailDomains(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) enableMailDomain(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Domain string `json:"domain"`
	}
	if !decodeJSON(w, r, &body, `{"domain": "example.com"}`) {
		return
	}
	v, err := s.Control.EnableMailDomain(r.Context(), actorOf(r), body.Domain)
	answer(w, http.StatusCreated, v, err)
}

func (s *Server) getMailDomain(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailDomainOf(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) checkMailDomain(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.CheckMailDomain(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) activateMailDomain(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.ActivateMailDomain(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) deleteMailDomain(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm string `json:"confirm"`
	}
	if !decodeJSON(w, r, &body, `{"confirm": "example.com"}`) {
		return
	}
	if err := s.Control.DeleteMailDomain(r.Context(), actorOf(r), r.PathValue("domain"), body.Confirm); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// listMailboxes serves both /api/mail/mailboxes (every visible mailbox) and
// /api/mail/domains/{domain}/mailboxes.
func (s *Server) listMailboxes(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.Mailboxes(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

const mailboxExample = `{"local_part": "info", "password": "a long password", "display_name": "Example Info", "quota_bytes": 1073741824, "send_per_hour": 100, "send_per_day": 500}`

func (s *Server) createMailbox(w http.ResponseWriter, r *http.Request) {
	var body struct {
		LocalPart    string `json:"local_part"`
		Kind         string `json:"kind"`
		KeepSentCopy bool   `json:"keep_sent_copy"`
		Password     string `json:"password"`
		DisplayName  string `json:"display_name"`
		QuotaBytes   *int64 `json:"quota_bytes"`
		SendPerHour  *int   `json:"send_per_hour"`
		SendPerDay   *int   `json:"send_per_day"`
	}
	if !decodeJSON(w, r, &body, mailboxExample) {
		return
	}
	v, err := s.Control.CreateMailbox(r.Context(), actorOf(r), r.PathValue("domain"), control.MailboxInput{
		LocalPart: body.LocalPart, Kind: body.Kind, KeepSentCopy: body.KeepSentCopy, Password: body.Password, DisplayName: body.DisplayName,
		QuotaBytes: body.QuotaBytes, SendPerHour: body.SendPerHour, SendPerDay: body.SendPerDay,
	})
	answer(w, http.StatusCreated, v, err)
}

func (s *Server) setMailboxKind(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Kind     string `json:"kind"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body, `{"kind": "shared"}`) {
		return
	}
	v, err := s.Control.SetMailboxKind(r.Context(), actorOf(r), id, body.Kind, body.Password)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) setMailboxKeepSentCopy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		KeepSentCopy *bool `json:"keep_sent_copy"`
	}
	if !decodeJSON(w, r, &body, `{"keep_sent_copy": true}`) {
		return
	}
	if body.KeepSentCopy == nil {
		writeError(w, http.StatusBadRequest, `say whether copies are kept: {"keep_sent_copy": true}`)
		return
	}
	v, err := s.Control.SetMailboxKeepSentCopy(r.Context(), actorOf(r), id, *body.KeepSentCopy)
	answer(w, http.StatusOK, v, err)
}

// setMailboxBooking sets the booking rules of a room or equipment.
func (s *Server) setMailboxBooking(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Type             string   `json:"type"`
		Auto             string   `json:"auto"`
		Bookers          []string `json:"bookers"`
		WindowDays       int      `json:"window_days"`
		MaxMinutes       int      `json:"max_minutes"`
		MaxBookedMinutes int      `json:"max_booked_minutes"`
		Capacity         int      `json:"capacity"`
	}
	if !decodeJSON(w, r, &body, `{"type": "room", "auto": "accept", "bookers": [], "window_days": 365, "max_minutes": 480, "max_booked_minutes": 2400, "capacity": 8}`) {
		return
	}
	v, err := s.Control.SetResourceBooking(r.Context(), actorOf(r), r.PathValue("id"), control.BookingInput{
		Type: body.Type, Auto: body.Auto, Bookers: body.Bookers, WindowDays: body.WindowDays, MaxMinutes: body.MaxMinutes,
		MaxBookedMinutes: body.MaxBookedMinutes, Capacity: body.Capacity,
	})
	answer(w, http.StatusOK, v, err)
}

// mailboxKinds lists the mailbox kinds the mail server offers.
func (s *Server) mailboxKinds(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailboxKinds(r.Context(), actorOf(r))
	answer(w, http.StatusOK, map[string][]string{"kinds": v}, err)
}

func (s *Server) setMailboxGrant(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Address string   `json:"address"`
		Rights  []string `json:"rights"`
	}
	if !decodeJSON(w, r, &body, `{"address": "anna@example.com", "rights": ["read", "write", "send-as"]}`) {
		return
	}
	v, err := s.Control.SetMailboxGrant(r.Context(), actorOf(r), id, body.Address, body.Rights)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) removeMailboxGrant(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, err := s.Control.RemoveMailboxGrant(r.Context(), actorOf(r), id, r.PathValue("grantee"))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) getMailbox(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, err := s.Control.MailboxOf(r.Context(), actorOf(r), id)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) setMailboxLimits(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// A missing field stays as it is.
	var body struct {
		QuotaBytes       *int64  `json:"quota_bytes"`
		SendPerHour      *int    `json:"send_per_hour"`
		SendPerDay       *int    `json:"send_per_day"`
		DisplayName      *string `json:"display_name"`
		AppPasswordsOnly *bool   `json:"app_passwords_only"`
	}
	if !decodeJSON(w, r, &body, `{"quota_bytes": 1073741824, "send_per_hour": 50, "send_per_day": 200, "display_name": "Anna Example", "app_passwords_only": false}`) {
		return
	}
	ctx, a := r.Context(), actorOf(r)
	var v control.Mailbox
	var err error
	if body.DisplayName != nil || body.AppPasswordsOnly != nil {
		v, err = s.Control.SetMailboxAccount(ctx, a, id, control.MailboxAccount{DisplayName: body.DisplayName, AppPasswordsOnly: body.AppPasswordsOnly})
		if err != nil && control.KindOf(err) != control.NotSynced {
			writeFailure(w, err)
			return
		}
	}
	if body.QuotaBytes != nil || body.SendPerHour != nil || body.SendPerDay != nil || (body.DisplayName == nil && body.AppPasswordsOnly == nil) {
		var lerr error
		v, lerr = s.Control.SetMailboxLimits(ctx, a, id, control.MailboxLimits{QuotaBytes: body.QuotaBytes, SendPerHour: body.SendPerHour, SendPerDay: body.SendPerDay})
		if lerr != nil {
			err = lerr
		}
	}
	answer(w, http.StatusOK, v, err)
}

func (s *Server) setMailboxPassword(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body, `{"password": "a long password"}`) {
		return
	}
	if err := s.Control.SetMailboxPassword(r.Context(), actorOf(r), id, body.Password); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) unblockMailbox(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Control.UnblockMailbox(r.Context(), actorOf(r), id); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteMailbox(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Control.DeleteMailbox(r.Context(), actorOf(r), id); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// listMailAliases serves both /api/mail/aliases and
// /api/mail/domains/{domain}/aliases.
func (s *Server) listMailAliases(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailAliases(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

const aliasExample = `{"local_part": "sales", "targets": ["info@example.com", "someone@example.org"], "sender_policy": "anyone", "hide_from_directory": false}`

type aliasBody struct {
	LocalPart string   `json:"local_part"`
	Targets   []string `json:"targets"`
	// A missing field keeps the current value (anyone, shown on create).
	SenderPolicy      *string `json:"sender_policy"`
	HideFromDirectory *bool   `json:"hide_from_directory"`
	// Who may write under the policy "chosen": addresses and domains.
	Senders *[]string `json:"senders"`
	// Mailboxes that decide on mail the policy refuses.
	Moderators *[]string `json:"moderators"`
}

// group returns the group settings of the body over cur, or nil when the
// body has none.
func (b aliasBody) group(cur control.AliasGroup) []control.AliasGroup {
	if b.SenderPolicy == nil && b.HideFromDirectory == nil && b.Senders == nil && b.Moderators == nil {
		return nil
	}
	if b.Moderators != nil {
		cur.Moderators = *b.Moderators
	}
	if b.SenderPolicy != nil {
		cur.SenderPolicy = *b.SenderPolicy
	}
	if b.Senders != nil {
		cur.Senders = *b.Senders
	}
	if b.HideFromDirectory != nil {
		cur.HideFromDirectory = *b.HideFromDirectory
	}
	return []control.AliasGroup{cur}
}

func (s *Server) createMailAlias(w http.ResponseWriter, r *http.Request) {
	var body aliasBody
	if !decodeJSON(w, r, &body, aliasExample) {
		return
	}
	v, err := s.Control.CreateMailAlias(r.Context(), actorOf(r), r.PathValue("domain"), body.LocalPart, body.Targets, body.group(control.AliasGroup{})...)
	answer(w, http.StatusCreated, v, err)
}

func (s *Server) getMailAlias(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, err := s.Control.MailAliasOf(r.Context(), actorOf(r), id)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) updateMailAlias(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body aliasBody
	if !decodeJSON(w, r, &body, aliasExample) {
		return
	}
	var group []control.AliasGroup
	if body.SenderPolicy == nil || body.HideFromDirectory == nil || body.Senders == nil || body.Moderators == nil {
		// Only some of them given: the others stay as they are.
		if cur, err := s.Control.MailAliasOf(r.Context(), actorOf(r), id); err == nil {
			group = body.group(control.AliasGroup{SenderPolicy: cur.SenderPolicy, HideFromDirectory: cur.HideFromDirectory, Senders: cur.Senders,
				Moderators: cur.Moderators})
		}
	} else {
		group = body.group(control.AliasGroup{})
	}
	v, err := s.Control.UpdateMailAlias(r.Context(), actorOf(r), id, body.LocalPart, body.Targets, group...)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) deleteMailAlias(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Control.DeleteMailAlias(r.Context(), actorOf(r), id); err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setMailboxBackup leaves a mailbox out of backups, or takes it in again.
func (s *Server) setMailboxBackup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Excluded *bool `json:"excluded"`
	}
	if !decodeJSON(w, r, &body, `{"excluded": true}`) {
		return
	}
	if body.Excluded == nil {
		writeError(w, http.StatusBadRequest, `say whether the mailbox is left out of backups: {"excluded": true}`)
		return
	}
	v, err := s.Control.SetMailboxBackupExcluded(r.Context(), actorOf(r), r.PathValue("id"), *body.Excluded)
	answer(w, http.StatusOK, v, err)
}

// turnOffMailboxTwoFactor turns off a mailbox's two-factor sign-in to the
// mailbox area (lost phone and backup codes).
func (s *Server) turnOffMailboxTwoFactor(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.TurnOffMailboxTwoFactor(r.Context(), actorOf(r), r.PathValue("id"))
	answer(w, http.StatusOK, v, err)
}

// mailTLSReports sums up what other servers reported about delivering
// encrypted to the domain in the last 30 days.
func (s *Server) mailTLSReports(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailTLSReports(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

// mailDeliverability is the domain's last deliverability check.
func (s *Server) mailDeliverability(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.MailDeliverability(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

// startDeliverabilityCheck sends a test message from the domain to the
// checking service; the answer is read with GET.
func (s *Server) startDeliverabilityCheck(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.StartDeliverabilityCheck(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

// setMailDomainMTASTS sets the mode of the domain's MTA-STS policy:
// {"mode": "testing"} or {"mode": "enforce"}.
func (s *Server) setMailDomainMTASTS(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"`
	}
	if !decodeJSON(w, r, &body, `{"mode": "enforce"}`) {
		return
	}
	v, err := s.Control.SetMailDomainMTASTS(r.Context(), actorOf(r), r.PathValue("domain"), body.Mode)
	answer(w, http.StatusOK, v, err)
}

// startDKIMKeyChange makes a new DKIM key that waits for its DNS record.
func (s *Server) startDKIMKeyChange(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.StartDKIMKeyChange(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

// cancelDKIMKeyChange drops the new key that waits; the current one keeps
// signing.
func (s *Server) cancelDKIMKeyChange(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.CancelDKIMKeyChange(r.Context(), actorOf(r), r.PathValue("domain"))
	answer(w, http.StatusOK, v, err)
}

package control

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// Problems of the server itself that the status page shows (issue #181),
// mailed to the admins of the whole server: the mail host's DNS records
// and reverse name, outgoing port 25, the relay, the queue and the ports
// of the mail service. Each is checked at its own pace and, like the DNS
// records of a domain, reported only once noticeBadChecks checks in a row
// found it; a check that could not tell (a lookup failed, the mail service
// did not answer) counts for nothing.
//
// These notices go out through the server's own outgoing mail. When port
// 25 or the relay is what broke, a notice to an address on another server
// waits in the queue like any other mail; admins whose address is a
// mailbox on this server still get it, and the status page and the start
// page show the problem anyway (docs/Usage.md says so).

// How often each check runs (a round runs every noticeTick). Variables for
// tests. Every check that needs the mail service runs a little more often
// than noticeTick, so each hourly round checks once.
var (
	noticeHostEvery     = 6 * time.Hour
	noticeOutboundEvery = 3 * time.Hour
	noticeRelayEvery    = 50 * time.Minute
	noticeStatusEvery   = 50 * time.Minute
)

const (
	// noticeQueueMax: more messages waiting than this is a problem (the
	// start page warns above the same number).
	noticeQueueMax = 50
	// noticeQueueAge: a message waiting longer than this is a problem.
	// Long enough for a receiving server that is down for a while or
	// greylists, short enough to hear of it days before mail bounces.
	noticeQueueAge = 12 * time.Hour
)

// problemWatch is what the checks of one problem of the server found: bad
// counts the checks in a row that found it, last is the notice of the
// newest of them; known tells whether a check since the start could tell.
type problemWatch struct {
	checkedAt time.Time
	known     bool
	bad       int
	last      notice
}

// due tells whether the check should run again.
func (w *problemWatch) due(now time.Time, every time.Duration) bool {
	return w.checkedAt.IsZero() || now.Sub(w.checkedAt) >= every
}

// seen records a check at now that found n (nil: all is well); a check
// that could not tell (unknown) counts for nothing.
func (w *problemWatch) seen(now time.Time, n *notice, unknown bool) {
	w.checkedAt = now
	switch {
	case n != nil:
		w.known, w.bad, w.last = true, w.bad+1, *n
	case !unknown:
		w.known, w.bad, w.last = true, 0, notice{}
	}
}

// problem is the notice to report: found in noticeBadChecks checks in a
// row, or reported before and not found over since.
func (w *problemWatch) problem(was bool) (notice, bool) {
	if w.bad >= noticeBadChecks || was && w.bad > 0 {
		return w.last, true
	}
	return notice{}, false
}

// serverCheck is one check of the server itself: run returns the problem
// found (nil for none), or unknown when it could not tell.
type serverCheck struct {
	id    string
	every time.Duration
	run   func() (n *notice, unknown bool)
}

// serverProblems runs the checks of the server itself that are due and
// lists the problems to report. checked tells, per kind, whether a check
// since the start could tell; a notice of a kind that could not is not
// over just because it is missing. st is the mail service's status, nil
// when it did not answer (the checks that need it are skipped then).
func (s *Service) serverProblems(ctx context.Context, now time.Time, st *config.Status, reported map[string]store.Notice) (list []notice, checked map[string]bool) {
	checks := []serverCheck{
		{noticeMailHost, noticeHostEvery, func() (*notice, bool) { return s.mailHostProblem(ctx) }},
		{noticePTR, noticeHostEvery, func() (*notice, bool) { return s.ptrProblem(ctx) }},
		{noticeOutbound, noticeOutboundEvery, func() (*notice, bool) { return s.outboundProblem(ctx) }},
		{noticeRelay, noticeRelayEvery, func() (*notice, bool) { return s.relayProblem(ctx) }},
	}
	if st != nil {
		checks = append(checks,
			serverCheck{noticeQueue, noticeStatusEvery, func() (*notice, bool) { return queueProblem(*st, now) }},
			serverCheck{noticeListeners, noticeStatusEvery, func() (*notice, bool) { return listenersProblem(*st) }},
		)
	}
	checked = map[string]bool{}
	for _, c := range checks {
		w := s.notices.server[c.id]
		if w == nil {
			w = &problemWatch{}
			s.notices.server[c.id] = w
		}
		if w.due(now, c.every) {
			n, unknown := c.run()
			if ctx.Err() != nil {
				return list, checked
			}
			w.seen(now, n, unknown)
		}
		checked[c.id] = w.known
		_, was := reported[c.id]
		if n, ok := w.problem(was); ok {
			list = append(list, n)
		}
	}
	return list, checked
}

// mailHostProblem: the mail host's own records (its addresses and its SPF
// record) are missing or different. Unknown while there is no mail host
// name or the server's addresses are not known.
func (s *Service) mailHostProblem(ctx context.Context) (*notice, bool) {
	host, ips := s.MailHost(), s.effectiveServerIPs()
	if host == "" || len(ips) == 0 {
		return nil, true
	}
	lctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	recs := s.mailHostRecords(lctx, host, ips)
	wrong, unknown := judgedRecords(recs, func(r MailRecord) bool { return !r.Optional })
	if len(wrong) == 0 {
		return nil, unknown
	}
	text := words("mail_host_text", "host", host)
	for _, r := range wrong {
		key := "dns_different"
		if r.missing {
			key = "dns_missing"
		}
		text = text.and(words(key, "type", r.typ, "name", r.name))
	}
	text = text.and(words("mail_host_text_end"))
	return &notice{id: noticeMailHost, title: words("mail_host_title", "host", host), text: text, page: "#/status"}, false
}

// ptrProblem: an IPv4 address of the server answers with another reverse
// name than the mail host, so many receivers refuse its mail. Not while
// mail goes through a relay: receivers do not see the addresses then. A
// wrong IPv6 name only makes mail go over IPv4; the status page shows it.
func (s *Service) ptrProblem(ctx context.Context) (*notice, bool) {
	if s.state().relay != nil {
		return nil, false
	}
	host, ips := s.MailHost(), s.effectiveServerIPs()
	r := s.addrResolver()
	if host == "" || len(ips) == 0 || r == nil {
		return nil, true
	}
	p := checkPTR(ctx, r, host, ips)
	if len(p.bad4) == 0 {
		return nil, len(p.unknown) > 0
	}
	addrs := strings.Join(p.bad4, ", ")
	return &notice{id: noticePTR, title: words("ptr_title", "host", host),
		text: words("ptr_text", "addresses", addrs, "host", host), page: "#/status"}, false
}

// outboundProblem: connections to port 25 of other mail servers do not get
// through. Not while mail goes through a relay (port 25 is not used then).
func (s *Service) outboundProblem(ctx context.Context) (*notice, bool) {
	if s.mail == nil {
		return nil, true
	}
	if s.state().relay != nil {
		return nil, false
	}
	r, err, ok := s.outbound(ctx)
	if !ok || err != nil || r == nil {
		return nil, true
	}
	if r.OK {
		return nil, false
	}
	text := words("outbound_text")
	if e := strings.TrimSpace(r.Error); e != "" {
		text = text.and(words("reason", "reason", e))
	}
	return &notice{id: noticeOutbound, title: words("outbound_title"), text: text, page: "#/status"}, false
}

// relayProblem: the relay cannot be reached or refuses the sign-in. It
// signs in as sending would; nothing is sent.
func (s *Service) relayProblem(ctx context.Context) (*notice, bool) {
	if s.state().relay == nil {
		return nil, false
	}
	rc, ok := s.mail.(RelayChecker)
	if !ok {
		return nil, true
	}
	r, err := s.mailRelay()
	if err != nil {
		slog.Warn("notifications: the relay could not be checked", "err", err)
		return nil, true
	}
	cctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	res, err := rc.CheckRelay(cctx, *r)
	if err != nil {
		return nil, true
	}
	if res.OK {
		return nil, false
	}
	relay := fmt.Sprintf("%s:%d", r.Host, r.Port)
	text := words("relay_text", "relay", relay)
	if e := strings.TrimSpace(res.Error); e != "" {
		text = text.and(words("reason", "reason", e))
	}
	return &notice{id: noticeRelay, title: words("relay_title", "relay", relay), text: text, page: "#/settings"}, false
}

// queueProblem: more than noticeQueueMax messages wait to be delivered, or
// one has waited longer than noticeQueueAge.
func queueProblem(st config.Status, now time.Time) (*notice, bool) {
	waited := time.Duration(0)
	if !st.QueueOldest.IsZero() {
		waited = now.Sub(st.QueueOldest)
	}
	if st.QueueLength <= noticeQueueMax && waited <= noticeQueueAge {
		return nil, false
	}
	text := words("queue_text", "count", messages(st.QueueLength))
	if waited > 0 {
		text = text.and(words("queue_oldest", "waited", waitedFor(waited)))
	}
	text = text.and(words("queue_text_end"))
	return &notice{id: noticeQueue, title: words("queue_title"), text: text, page: "#/status"}, false
}

// listenersProblem: ports of the mail service that could not be opened.
// Unknown while it listens on none yet (it is starting).
func listenersProblem(st config.Status) (*notice, bool) {
	if len(st.Listeners) == 0 {
		return nil, true
	}
	var bad []string
	for _, l := range st.Listeners {
		switch {
		case l.Error == config.ListenerDisabled:
			// Turned off on purpose (the port for relays is, unless chosen).
		case l.Error != "":
			bad = append(bad, fmt.Sprintf("%s (%s): %s", l.Name, l.Address, l.Error))
		case !l.Listening:
			bad = append(bad, fmt.Sprintf("%s (%s)", l.Name, l.Address))
		}
	}
	if len(bad) == 0 {
		return nil, false
	}
	return &notice{id: noticeListeners, title: words("listeners_title"),
		text: words("listeners_text", "ports", strings.Join(bad, "; ")), page: "#/status"}, false
}

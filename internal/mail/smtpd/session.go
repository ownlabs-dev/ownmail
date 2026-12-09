package smtpd

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/netip"
	"net/textproto"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-message/charset"
	"github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownmail/internal/mail/auth"
	"github.com/ownlabs-dev/ownmail/internal/mail/bayes"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/deliver"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/filter"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Answers. Texts go to the sending server and may end up in bounces, so
// they are plain and name no internals.
var (
	errUnknownRcpt    = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "No such recipient here"}
	errGroupDenied    = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 7, 1}, Message: "This address accepts mail only from certain senders"}
	errForwardOnly    = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "This address forwards elsewhere; forwarding is not available"}
	errNoPostmstr     = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Postmaster mailbox not set up yet, try again later"}
	errMailboxFull    = &smtp.SMTPError{Code: 452, EnhancedCode: smtp.EnhancedCode{4, 2, 2}, Message: "Mailbox full, try again later"}
	errDiskFull       = &smtp.SMTPError{Code: 452, EnhancedCode: smtp.EnhancedCode{4, 3, 1}, Message: "Insufficient system storage, try again later"}
	errShutdown       = &smtp.SMTPError{Code: 421, EnhancedCode: smtp.EnhancedCode{4, 3, 2}, Message: "Service shutting down, try again later"}
	errLineTooLong    = &smtp.SMTPError{Code: 552, EnhancedCode: smtp.EnhancedCode{5, 3, 4}, Message: "Line too long"}
	errHeaderTooBig   = &smtp.SMTPError{Code: 552, EnhancedCode: smtp.EnhancedCode{5, 3, 4}, Message: "Message header too large"}
	errLocal          = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Local error, try again later"}
	errGreylisted     = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 7, 1}, Message: "Greylisted, please try again in a few minutes"}
	errReportsOnly    = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 7, 1}, Message: "This address only accepts delivery status notifications"}
	errForwardLimited = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 7, 1}, Message: "Forwarding limit reached, try again later"}
	errOwnDomain      = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 7, 1}, Message: "Sender address of a domain hosted here, but not sent by its servers"}
	errBadFrom        = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 6, 0}, Message: "The message has no readable From header"}
	errManyFrom       = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 6, 0}, Message: "The message must have exactly one From header"}
	errManySender     = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 6, 0}, Message: "The message must have at most one Sender header"}
	// errJunkNowhere: junk that no mailbox here would keep (it is never
	// forwarded or put before moderators) is refused instead of accepted
	// and lost, so the sender's server tells them.
	errJunkNowhere = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 7, 1}, Message: "The message looks like spam and is not accepted"}
	errTooManyHops = &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 4, 6}, Message: "Too many hops"}
	errLoop        = &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 4, 6}, Message: "Mail loop detected"}
	// errNeedUTF8: an address with non-ASCII characters without the
	// SMTPUTF8 parameter on MAIL (RFC 6531 3.4).
	errNeedUTF8   = &smtp.SMTPError{Code: 553, EnhancedCode: smtp.EnhancedCode{5, 6, 7}, Message: "Addresses with non-ASCII characters need SMTPUTF8"}
	errBadSender  = &smtp.SMTPError{Code: 553, EnhancedCode: smtp.EnhancedCode{5, 1, 7}, Message: "Malformed sender address"}
	errBadAddress = &smtp.SMTPError{Code: 553, EnhancedCode: smtp.EnhancedCode{5, 1, 3}, Message: "Malformed recipient address"}
	errNeedTLS    = &smtp.SMTPError{Code: 530, EnhancedCode: smtp.EnhancedCode{5, 7, 0}, Message: "Must issue a STARTTLS command first"}
	errNotRelay   = &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 7, 1}, Message: "This port accepts mail only from the relays of this server"}
)

// maxReceived is the number of Received fields above which a message is
// refused as looping (RFC 5321 6.3 suggests at least 100).
const maxReceived = 100

func errListed(zone string) error {
	return &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 7, 1},
		Message: "Your server's address is listed on " + zone + "; mail from it is refused"}
}

func errDMARCReject(domain string) error {
	return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 7, 1},
		Message: "Message refused by the DMARC policy of " + sanitize(domain)}
}

func errAttachment(name string) error {
	return &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 7, 1},
		Message: "Attachments of this type are not accepted (" + printable(name, 80) + ")"}
}

// errMalware refuses a message with an attachment that a list of known
// malware names.
func errMalware(name string) error {
	return &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 7, 1},
		Message: "The attachment " + printable(name, 80) + " is known malware"}
}

// forward is mail for external targets reached through the aliases of one
// of our domains.
type forward struct {
	domain  string   // the alias domain: the SRS address is in it
	alias   string   // first alias address (for events)
	targets []string // deduplicated
	// res is the reservation against the domain's sending limit while the
	// message is not queued yet.
	res *reservation
}

// reservation is one message counted against sending limits at a time;
// release takes it back.
type reservation struct {
	limits []storage.SendLimit
	at     time.Time
}

type session struct {
	s      *Server
	conn   *smtp.Conn
	remote string
	ip     netip.Addr
	tls    bool
	tlsVer string
	// relay names the trusted incoming relay the connection comes from
	// (#180), "" for none. Its mail is judged by the client the relay
	// names (ip and helo, from DATA on) and never refused once read: the
	// relay would bounce it to a sender who is usually forged.
	relay   string
	relayIP netip.Addr
	// helo is the client's HELO name as the relay names it; "" means the
	// connection's own.
	helo string

	// Per connection, looked up on first use.
	blDone  bool
	bl      filter.BlocklistResult
	ptrDone bool
	rdns    filter.ReverseDNS

	// One transaction:
	dir  *directory.Directory
	from string
	// utf8: MAIL came with SMTPUTF8 (RFC 6531); only then may addresses
	// have non-ASCII characters.
	utf8        bool
	spfDone     bool
	spf         auth.SPFResult
	boxes       []*config.Mailbox // deduplicated over all recipients
	rcptOf      map[string]string // storage id → the first recipient address that reached it
	rcptDomains []string          // our domains among the recipients
	forwards    []*forward
	reports     []string       // original senders of bounces to SRS addresses
	reportDoms  []string       // the domains of those SRS addresses
	tlsReport   bool           // tls-reports@<host name> is a recipient
	checkTo     []string       // check addresses (config.CheckReplyPrefix) among the recipients
	notes       []config.Event // recorded once the message is accepted
	// toGroup: a recipient is a group restricted by its sender policy, so
	// the envelope sender must be authenticated exactly (exactSender).
	toGroup bool
	// moderated are recipients that are moderated groups (#154): whether
	// the message goes to them or waits for a moderator is decided at DATA,
	// once the sender's authentication is known.
	moderated []string
	// hdr is the message's header once DATA read it, for the record of
	// filtered mail (#157); listedNoted: a refusal for a listed client was
	// recorded in this transaction.
	hdr         textproto.MIMEHeader
	listedNoted bool
}

func (s *Server) newSession(c *smtp.Conn) (smtp.Session, error) {
	ra := c.Conn().RemoteAddr()
	sess := &session{s: s, conn: c, remote: hostOf(ra), ip: s.opts.ClientIP(ra)}
	if sess.ip.IsValid() {
		sess.remote = sess.ip.String()
	}
	if st, ok := c.TLSConnectionState(); ok {
		sess.tls = true
		sess.tlsVer = tls.VersionName(st.Version)
	}
	if name, ok := s.opts.Directory().IncomingRelay(sess.ip); ok {
		sess.relay, sess.relayIP = name, sess.ip
	}
	return sess, nil
}

// local tells whether the client is a program on this server (loopback),
// which some checks exempt. Mail through a relay never is.
func (ss *session) local() bool { return ss.relay == "" && ss.ip.IsLoopback() }

// heloName is the client's HELO name as SPF checks it.
func (ss *session) heloName() string {
	if ss.helo != "" {
		return ss.helo
	}
	return ss.conn.Hostname()
}

// scoredHelo is the HELO name the score judges: through a relay the one
// the relay names for its client, never the relay's own; ok is false when
// the relay names none.
func (ss *session) scoredHelo() (helo string, ok bool) {
	if ss.relay != "" {
		return ss.helo, ss.helo != ""
	}
	return ss.conn.Hostname(), true
}

func (ss *session) Reset() {
	if ss.dir != nil {
		ss.s.TransactionEnded(ss.conn)
	}
	ss.dir = nil
	ss.from = ""
	ss.utf8 = false
	ss.spfDone = false
	ss.spf = auth.SPFResult{}
	ss.boxes = nil
	ss.rcptOf = nil
	ss.rcptDomains = nil
	ss.forwards = nil
	ss.reports = nil
	ss.reportDoms = nil
	ss.tlsReport = false
	ss.checkTo = nil
	ss.notes = nil
	ss.toGroup = false
	ss.moderated = nil
	ss.hdr = nil
	ss.listedNoted = false
	if ss.relay != "" {
		// Each message through a relay has a client of its own.
		ss.ip, ss.helo, ss.remote = ss.relayIP, "", ss.relayIP.String()
		ss.bl, ss.blDone = filter.BlocklistResult{}, false
		ss.rdns, ss.ptrDone = filter.ReverseDNS{}, false
	}
}

func (ss *session) Logout() error { return nil }

func (ss *session) Mail(from string, opts *smtp.MailOptions) error {
	if ss.s.stopping.Load() {
		return errShutdown
	}
	if ss.s.opts.RelayOnly {
		// The relay may have been removed since it connected.
		if ss.relay == "" {
			return errNotRelay
		}
		if !ss.tls {
			return errNeedTLS
		}
	}
	ss.Reset()
	if err := checkIntl(from, opts != nil && opts.UTF8, errBadSender); err != nil {
		return err
	}
	// One configuration for the whole transaction.
	ss.dir = ss.s.opts.Directory()
	// An internationalized sender is kept with its domain as A-label, so
	// SPF, DMARC and the domain checks look up what DNS has.
	ss.from = config.EnvelopeAddress(from)
	ss.utf8 = opts != nil && opts.UTF8
	TransactionStarted(ss.conn)
	if ss.relay == "" {
		// Through a relay, the client is known only at DATA.
		ss.blocklists()
	}
	return nil
}

// blocklists looks the client up once per connection.
func (ss *session) blocklists() {
	if ss.blDone {
		return
	}
	ss.blDone = true
	if !filter.Checkable(ss.ip) {
		return
	}
	zones := ss.dir.Config().Filter.WithDefaults().Blocklists
	ss.bl = ss.s.opts.Filter.Blocklists(context.Background(), ss.ip, zones)
	if ss.bl.Refuse != "" {
		ss.s.log.Info("smtp: client listed", "remote", ss.remote, "zone", ss.bl.Refuse)
	}
}

// reverseDNS looks up the client's reverse DNS once per connection. Local
// clients count as having a confirmed name.
func (ss *session) reverseDNS() filter.ReverseDNS {
	if !ss.ptrDone {
		ss.ptrDone = true
		if filter.Checkable(ss.ip) {
			ss.rdns = ss.s.opts.Filter.ReverseDNS(context.Background(), ss.ip)
		} else {
			ss.rdns = filter.ReverseDNS{Has: true, Known: true, Confirmed: true, ConfirmKnown: true}
		}
	}
	return ss.rdns
}

// spfResult evaluates SPF once per transaction.
func (ss *session) spfResult() auth.SPFResult {
	if !ss.spfDone {
		ss.spfDone = true
		if ss.ip.IsValid() {
			v := auth.Verifier{Resolver: ss.s.opts.Filter.Resolver()}
			ss.spf = v.SPF(context.Background(), ss.ip, ss.heloName(), ss.from)
		} else {
			ss.spf = auth.SPFResult{Result: auth.None}
		}
	}
	return ss.spf
}

// ours tells whether d is one of our domains or the host name.
func (ss *session) ours(d string) bool {
	_, ok := ss.dir.Domain(d)
	return ok || d == ss.dir.Hostname()
}

// checkIntl checks an envelope address with non-ASCII characters: allowed
// only with SMTPUTF8 (utf8), and then only in the strict form
// config.ValidIntlAddress takes; bad is the answer for a malformed one.
func checkIntl(addr string, utf8 bool, bad error) error {
	if config.IsASCII(addr) {
		return nil
	}
	if !utf8 {
		return errNeedUTF8
	}
	if !config.ValidIntlAddress(directory.Normalize(addr)) {
		return bad
	}
	return nil
}

func (ss *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	if ss.dir != nil {
		if err := checkIntl(to, ss.utf8, errBadAddress); err != nil {
			ss.countRefusal(err)
			return err
		}
	}
	err := ss.rcpt(to)
	ss.countRefusal(err)
	if err != nil && ss.dir != nil && ss.bl.Refuse != "" && !ss.listedNoted {
		// A listed client: noted once per message, for the first recipient
		// of ours.
		addr := directory.Normalize(to)
		if _, dom, ok := config.SplitAddress(addr); ok {
			if _, mine := ss.dir.Domain(dom); mine {
				ss.listedNoted = true
				ss.noteFiltered(dom, "", addr, storage.FilteredRefused, errText(err))
			}
		}
	}
	return err
}

// errText is the sentence of an SMTP error.
func errText(err error) string {
	var se *smtp.SMTPError
	if errors.As(err, &se) {
		return se.Message
	}
	return err.Error()
}

// filteredEntry is an entry of the record of filtered mail (#157) for
// this message.
func (ss *session) filteredEntry(domain, storageID, rcpt, outcome, reasons string) storage.Filtered {
	f := storage.Filtered{Domain: domain, StorageID: storageID, Recipient: rcpt, Sender: ss.from, Outcome: outcome, Reasons: reasons}
	if ss.hdr != nil {
		f.From, f.Subject, f.MsgID = decodeWords(ss.hdr.Get("From")), decodeWords(ss.hdr.Get("Subject")), ss.hdr.Get("Message-Id")
	}
	return f
}

// noteFiltered adds an entry to the record of filtered mail (#157).
func (ss *session) noteFiltered(domain, storageID, rcpt, outcome, reasons string) {
	if err := ss.s.opts.Store.RecordFiltered(context.Background(), ss.filteredEntry(domain, storageID, rcpt, outcome, reasons)); err != nil {
		ss.s.log.Error("smtp: record filtered mail", "err", err)
	}
}

// noteRefused records a message refused at DATA for every recipient of
// ours it was for.
func (ss *session) noteRefused(err error) {
	ss.noteRefusedTo(err, true)
}

// noteRefusedTo is noteRefused, for the mailboxes only when boxes is set.
func (ss *session) noteRefusedTo(err error, boxes bool) {
	var se *smtp.SMTPError
	if ss.dir == nil || ss.hdr == nil || !errors.As(err, &se) || se.Code < 500 {
		return
	}
	for _, m := range ss.boxes {
		if !boxes {
			break
		}
		rcpt := ss.rcptOf[m.StorageID]
		_, dom, _ := config.SplitAddress(rcpt)
		ss.noteFiltered(dom, m.StorageID, rcpt, storage.FilteredRefused, se.Message)
	}
	for _, fw := range ss.forwards {
		ss.noteFiltered(fw.domain, "", fw.alias, storage.FilteredRefused, se.Message)
	}
	for _, g := range ss.moderated {
		_, dom, _ := config.SplitAddress(g)
		ss.noteFiltered(dom, "", g, storage.FilteredRefused, se.Message)
	}
}

// countRefusal counts a recipient or message refused for good, and a
// greylisting answer on its own (most senders try again). Temporary
// answers (a full mailbox, a local error) are not counted: the sender
// tries again.
func (ss *session) countRefusal(err error) {
	if err == nil {
		return
	}
	if err == errGreylisted {
		ss.s.opts.Store.CountTraffic(storage.TrafficGreylisted, 1)
		return
	}
	var se *smtp.SMTPError
	if errors.As(err, &se) && se.Code >= 500 {
		ss.s.opts.Store.CountTraffic(storage.TrafficRejected, 1)
	}
}

func (ss *session) rcpt(to string) error {
	if ss.dir == nil {
		return errLocal
	}
	if err := ss.checkDisk(); err != nil {
		return err
	}
	if ss.bl.Refuse != "" {
		return errListed(ss.bl.Refuse)
	}
	addr := directory.Normalize(to)
	local, dom, ok := config.SplitAddress(addr)
	if ok && auth.IsSRS(local) && ss.ours(dom) {
		return ss.rcptSRS(addr, dom)
	}
	if _, mine := ss.dir.Domain(dom); ok && mine && config.CheckToken(local) != "" {
		// The answer to a test message of the deliverability check; the
		// address wins over a catch-all.
		if !slices.Contains(ss.checkTo, addr) && len(ss.checkTo) < 5 {
			ss.checkTo = append(ss.checkTo, addr)
		}
		return nil
	}
	route, out := ss.dir.Resolve(addr)
	switch out {
	case directory.Unknown:
		if ok && local == config.TLSReportLocal && dom == ss.dir.Hostname() {
			ss.tlsReport = true
			return nil
		}
		return errUnknownRcpt
	case directory.NoPostmaster:
		return errNoPostmstr
	case directory.ForwardOnly:
		if ss.s.opts.Queue == nil {
			return errForwardOnly
		}
	}
	// A distribution group restricted to its organisation, its members or
	// chosen senders (G3): the envelope sender must be one of them, and the
	// message is only accepted with an SPF or DKIM pass for exactly its
	// domain (exactSender at DATA), whether it is one of ours or not.
	if g, ok := ss.dir.Group(addr); ok {
		restricted := g.SenderPolicy == config.SenderOrganisation || g.SenderPolicy == config.SenderMembers || g.SenderPolicy == config.SenderChosen
		if restricted && len(ss.dir.Moderators(g)) > 0 {
			// Moderated: taken now, decided at DATA.
			if err := ss.greylist(addr); err != nil {
				return err
			}
			if !slices.Contains(ss.moderated, addr) {
				ss.moderated = append(ss.moderated, addr)
			}
			return nil
		}
		if !ss.dir.GroupAllows(g, directory.Normalize(ss.from)) {
			return errGroupDenied
		}
		ss.toGroup = ss.toGroup || restricted
	}
	if err := ss.greylist(addr); err != nil {
		return err
	}
	return ss.addRoute(addr, dom, route)
}

// addRoute adds what the recipient addr (of our domain dom) delivers to.
func (ss *session) addRoute(addr, dom string, route directory.Route) error {
	// Refuse with a temporary error when any mailbox behind the address is
	// full: leaving it out quietly (an alias or group member) would lose
	// the message for it while the sender believes it arrived. The sender
	// tries again for a while and then tells the person.
	for _, m := range route.Mailboxes {
		full, err := ss.full(m, 0)
		if err != nil {
			ss.s.log.Error("smtp: usage", "err", err)
			return errLocal
		}
		if full {
			return errMailboxFull
		}
	}
	room := route.Mailboxes
	external := route.External
	if ss.s.opts.Queue == nil {
		for _, t := range external {
			ss.notes = append(ss.notes, config.Event{Kind: config.EventNotForwarded, Address: addr,
				Detail: fmt.Sprintf("a message to %s was not forwarded to %s: forwarding is not available", addr, t)})
		}
		external = nil
	}
	if len(room) == 0 && len(external) == 0 {
		return errMailboxFull
	}
	for _, m := range room {
		if !containsBox(ss.boxes, m) {
			ss.boxes = append(ss.boxes, m)
			if ss.rcptOf == nil {
				ss.rcptOf = map[string]string{}
			}
			ss.rcptOf[m.StorageID] = addr
		}
	}
	if len(route.Mailboxes) > 0 && !slices.Contains(ss.rcptDomains, dom) {
		ss.rcptDomains = append(ss.rcptDomains, dom)
	}
	if len(external) > 0 {
		var fw *forward
		for _, f := range ss.forwards {
			if f.domain == dom {
				fw = f
			}
		}
		if fw == nil {
			fw = &forward{domain: dom, alias: addr}
			ss.forwards = append(ss.forwards, fw)
		}
		for _, t := range external {
			if !slices.Contains(fw.targets, t) {
				fw.targets = append(fw.targets, t)
			}
		}
	}
	return nil
}

// rcptSRS accepts a bounce to an SRS address of ours whose signature
// checks out and that is not too old; it goes back to the original
// sender.
func (ss *session) rcptSRS(addr, dom string) error {
	if ss.s.opts.Queue == nil {
		return errUnknownRcpt
	}
	orig, err := ss.s.opts.SRS.Reverse(addr)
	if err != nil || !config.ValidOutsideAddress(directory.Normalize(orig)) {
		return errUnknownRcpt
	}
	if ss.from != "" {
		return errReportsOnly
	}
	if err := ss.greylist(addr); err != nil {
		return err
	}
	if !slices.Contains(ss.reports, orig) {
		ss.reports = append(ss.reports, orig)
	}
	if !slices.Contains(ss.reportDoms, dom) {
		ss.reportDoms = append(ss.reportDoms, dom)
	}
	return nil
}

// greylist delays the first message of a (network, sender, recipient)
// from clients without reverse DNS or without an SPF pass, when
// greylisting is on.
func (ss *session) greylist(rcpt string) error {
	// A relay has accepted the message already and tries again anyway:
	// asking it to wait keeps nothing out.
	if !ss.dir.Config().Filter.Greylisting || !filter.Checkable(ss.ip) || ss.relay != "" {
		return nil
	}
	if r := ss.reverseDNS(); (r.Has || !r.Known) && ss.spfResult().Result == auth.Pass {
		return nil
	}
	pass, err := ss.s.opts.Filter.Greylist(context.Background(), ss.ip, ss.from, rcpt)
	if err != nil {
		ss.s.log.Error("smtp: greylisting", "err", err)
		return nil
	}
	if !pass {
		return errGreylisted
	}
	return nil
}

func containsBox(list []*config.Mailbox, m *config.Mailbox) bool {
	for _, b := range list {
		if b.StorageID == m.StorageID {
			return true
		}
	}
	return false
}

// full tells whether adding size bytes would exceed the mailbox's quota
// (size 0: whether it is already full).
func (ss *session) full(m *config.Mailbox, size int64) (bool, error) {
	if m.QuotaBytes <= 0 {
		return false, nil
	}
	u, err := ss.s.opts.Store.Usage(context.Background(), m.StorageID)
	if err != nil {
		return false, err
	}
	if size == 0 {
		return u.Bytes >= m.QuotaBytes, nil
	}
	return u.Bytes+size > m.QuotaBytes, nil
}

func (ss *session) checkDisk() error {
	free, err := ss.s.opts.FreeBytes()
	if err != nil {
		ss.s.log.Error("smtp: free disk space", "err", err)
		return errLocal
	}
	if free < ss.s.opts.MinFreeBytes {
		return errDiskFull
	}
	return nil
}

// verdict is what the checks of one message found.
type verdict struct {
	spf   auth.SPFResult
	dkim  []auth.DKIMResult
	dmarc []auth.DMARCResult
	score filter.Score
	junk  bool
	why   string // why it is junk, for events
	// fromDomains are the domains of the header From addresses.
	fromDomains []string
	// harmful: refused for a dangerous attachment, which is not kept even
	// as junk. relayRefused: why a message from a relay would have been
	// refused; it goes to Junk instead. refusal is the answer a harmful
	// message from a relay would have had; it is held in the quarantine.
	harmful      bool
	relayRefused string
	refusal      error
}

// copyPrefix is what every copy of the message starts with: trace,
// verdicts, the header without fields that claim to come from us, and the
// separator before the body.
func (ss *session) copyPrefix(fields []field, sep []byte, v verdict) []byte {
	var prefix bytes.Buffer
	prefix.Write(ss.received())
	prefix.WriteString(auth.ResultsHeader(ss.dir.Hostname(), v.spf, v.dkim, v.dmarc))
	prefix.WriteString(v.score.Header())
	host := ss.dir.Hostname()
	for _, fl := range fields {
		if filter.IsScoreHeader(fl.Name) ||
			strings.EqualFold(fl.Name, "Authentication-Results") && auth.AuthServID(fl.Value()) == host {
			continue
		}
		prefix.Write(fl.Raw)
		if !bytes.HasSuffix(fl.Raw, []byte("\n")) {
			prefix.WriteString("\r\n")
		}
	}
	prefix.Write(sep)
	return prefix.Bytes()
}

func (ss *session) Data(r io.Reader) error {
	err := ss.data(r)
	ss.countRefusal(err)
	ss.noteRefused(err)
	return err
}

func (ss *session) data(r io.Reader) error {
	if ss.dir == nil || (len(ss.boxes) == 0 && len(ss.forwards) == 0 && len(ss.reports) == 0 && !ss.tlsReport && len(ss.checkTo) == 0 && len(ss.moderated) == 0) {
		return errLocal
	}
	store := ss.s.opts.Store
	f, err := os.CreateTemp(store.TempDir(), "smtp-*")
	if err != nil {
		ss.s.log.Error("smtp: spool", "err", err)
		return errLocal
	}
	defer func() {
		f.Close()
		os.Remove(f.Name())
	}()
	size, err := io.Copy(f, r)
	if err != nil {
		var se *smtp.SMTPError
		if errors.As(err, &se) {
			return se // message too large
		}
		if errors.Is(err, smtp.ErrTooLongLine) {
			return errLineTooLong
		}
		// A broken connection or full temp disk: never a permanent answer.
		return errLocal
	}
	if err := ss.checkDisk(); err != nil {
		return err
	}
	ctx := context.Background()
	if ss.tlsReport {
		if err := ss.storeTLSReport(ctx, f); err != nil {
			return err
		}
	}
	for _, to := range ss.checkTo {
		if err := ss.storeCheckReply(ctx, f, to); err != nil {
			return err
		}
	}
	if (ss.tlsReport || len(ss.checkTo) > 0) && len(ss.boxes) == 0 && len(ss.forwards) == 0 && len(ss.reports) == 0 {
		return nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return errLocal
	}
	fields, bodyStart, sep, err := readHeader(f)
	if errors.Is(err, errHeaderTooLarge) {
		return errHeaderTooBig
	}
	if err != nil {
		return errLocal
	}
	ss.hdr = mimeHeader(fields)
	if n := len(ss.hdr.Values("Received")); n > maxReceived {
		ss.s.log.Info("smtp: refused a message with too many hops", "remote", ss.remote, "received", n)
		return errTooManyHops
	}
	if ss.relay != "" {
		ss.judgeRelayedClient(fields)
	}
	v, err := ss.check(ctx, f, fields)
	if err != nil && ss.relay != "" {
		v, err = ss.relayedRefusal(v, err)
		if err == errHeld {
			if _, err := f.Seek(bodyStart, io.SeekStart); err != nil {
				return errLocal
			}
			return ss.quarantine(ctx, io.MultiReader(bytes.NewReader(ss.copyPrefix(fields, sep, v)), f), v.refusal)
		}
	}
	if err != nil {
		return err
	}
	if ss.toGroup && !ss.exactSender(v) {
		ss.s.log.Info("smtp: group refused a sender not authenticated exactly", "remote", ss.remote)
		// Also through a relay: accepted, it would be kept nowhere.
		return errGroupDenied
	}
	// Moderated groups: a sender the group takes (and who is who they
	// claim) goes through like to any group; anyone else waits.
	var hold []string
	for _, addr := range ss.moderated {
		g, ok := ss.dir.Group(addr)
		if ok && ss.dir.GroupAllows(g, directory.Normalize(ss.from)) && ss.exactSender(v) {
			route, _ := ss.dir.Resolve(addr)
			_, dom, _ := config.SplitAddress(addr)
			if err := ss.addRoute(addr, dom, route); err != nil {
				// A member's mailbox is full: the whole message waits, as at
				// RCPT for any other address.
				ss.s.log.Info("smtp: moderated group not reached", "group", addr, "err", err)
				return err
			}
			continue
		}
		hold = append(hold, addr)
	}
	// Forwarding addresses never forward a message twice, nor one this
	// server's forwarding marked too often: that would bounce it between
	// two servers forwarding to each other until one refuses it, using up
	// the domain's sending limit on the way.
	host := ss.dir.Hostname()
	fws := ss.forwards[:0]
	for _, fw := range ss.forwards {
		if why := deliver.ForwardLoop(ss.hdr, host, fw.alias, fw.alias); why != "" {
			ss.s.log.Info("smtp: forward stopped as a loop", "remote", ss.remote, "alias", fw.alias)
			ss.notes = append(ss.notes, config.Event{Kind: config.EventNotForwarded, Address: fw.alias,
				Detail: fmt.Sprintf("a message to %s was not forwarded to %s: %s", fw.alias, strings.Join(fw.targets, ", "), why)})
			continue
		}
		fws = append(fws, fw)
	}
	ss.forwards = fws
	if len(ss.boxes) == 0 && len(ss.forwards) == 0 && len(ss.reports) == 0 && len(hold) == 0 {
		return errLoop
	}
	// Junk is neither forwarded nor put before moderators, so without a
	// mailbox here it would be kept nowhere: refuse it, so its sender is
	// told rather than a wrongly judged message being lost.
	if v.junk && len(ss.boxes) == 0 {
		ss.s.log.Info("smtp: refused junk that no mailbox here keeps", "remote", ss.remote, "score", v.score.Points)
		return errJunkNowhere
	}
	// Any mailbox without room for the message makes the whole message wait
	// (452 4.2.2), checked before anything is stored, so the sender's retry
	// does not give the other mailboxes a second copy.
	for _, m := range ss.boxes {
		full, err := ss.full(m, size)
		if err != nil {
			ss.s.log.Error("smtp: usage", "err", err)
			return errLocal
		}
		if full {
			return errMailboxFull
		}
	}

	prefix := ss.copyPrefix(fields, sep, v)
	message := func(returnPath string) (io.Reader, error) {
		if _, err := f.Seek(bodyStart, io.SeekStart); err != nil {
			return nil, err
		}
		return io.MultiReader(strings.NewReader(returnPath), bytes.NewReader(prefix), f), nil
	}

	// Forwarding and delivery reports passed back: the domain's sending
	// limit is counted before anything is stored, so a message that cannot
	// go anywhere gets a temporary error. Reservations of copies that are
	// not queued in the end (the message is refused, e.g. a mailbox could
	// not store it) are taken back, so the sender's retry does not count
	// twice against the limit.
	var sendable []*forward
	var reportsRes *reservation
	defer func() {
		for _, fw := range sendable {
			ss.release(fw.res)
		}
		ss.release(reportsRes)
	}()
	if !v.junk {
		for _, fw := range ss.forwards {
			if ss.reserveForward(ctx, fw) {
				sendable = append(sendable, fw)
			}
		}
		if len(ss.reports) > 0 {
			reportsRes = ss.reserveReports(ctx)
		}
		if len(ss.boxes) == 0 && len(sendable) == 0 && reportsRes == nil && len(hold) == 0 {
			return errForwardLimited
		}
	}

	dm := ss.deliverMessage(v, size, func() (io.Reader, error) { return message("") })
	if !v.junk {
		for _, addr := range hold {
			if err := ss.hold(ctx, addr, dm, message); err != nil {
				return err
			}
		}
	}
	if len(ss.boxes) == 0 && len(ss.forwards) == 0 && len(ss.reports) == 0 {
		store.CountTraffic(storage.TrafficReceived, 1)
		ss.s.log.Info("smtp: message held for moderators", "remote", ss.remote, "bytes", size, "groups", len(hold))
		return nil
	}
	delivered, failed := 0, 0
	// Every mailbox stores first; what leaves the server (forwards and
	// replies of filters) follows only once the message is accepted, so a
	// retry after a failure never repeats it.
	var pending []*deliver.Pending
	accepted := false
	defer func() {
		for _, p := range pending {
			if accepted {
				p.Finish(ctx)
			} else {
				p.Abort(ctx)
			}
		}
	}()
	var tokens []uint64
	if len(ss.boxes) > 0 && ss.s.opts.Store != nil {
		if r, err := message(""); err == nil {
			tokens = bayes.Tokens(r)
		}
	}
	var junkTo []*config.Mailbox
	var junkWhy []string
	for _, m := range ss.boxes {
		mdm := ss.learned(ctx, v, dm, m, tokens)
		p, err := ss.s.opts.Deliver.Store(ctx, mdm, deliver.Recipient{Mailbox: m, Rcpt: ss.rcptOf[m.StorageID]})
		switch {
		case err == nil:
			pending = append(pending, p)
			delivered++
			if mdm.Junk {
				why := v.why
				if mdm != dm {
					why = "judged as junk with what this mailbox's filter learned (score " + v.score.String() + ")"
				}
				junkTo, junkWhy = append(junkTo, m), append(junkWhy, why)
			}
		case errors.Is(err, storage.ErrOverQuota):
			// Full after all (the copy is a little larger than the message,
			// or another message came first): the whole message waits, as
			// above. Mailboxes that stored it already get it twice on the
			// retry, which is better than never for this one.
			return errMailboxFull
		default:
			failed++
			ss.s.log.Error("smtp: store message", "storage_id", m.StorageID, "err", err)
		}
	}
	// A mailbox that failed for another reason than being full must not lose
	// the message: answer with a temporary error so the sender tries again.
	// The mailboxes that already have it get it twice, which is better than
	// never.
	if failed > 0 {
		return errLocal
	}
	queued := 0
	if v.junk {
		for _, fw := range ss.forwards {
			ss.notes = append(ss.notes, config.Event{Kind: config.EventNotForwarded, Address: fw.alias,
				Detail: fmt.Sprintf("a message to %s was not forwarded to %s: %s", fw.alias, strings.Join(fw.targets, ", "), v.why)})
		}
		for _, o := range ss.reports {
			ss.notes = append(ss.notes, config.Event{Kind: config.EventNotForwarded, Address: o,
				Detail: fmt.Sprintf("a delivery report for %s was not passed on: %s", o, v.why)})
		}
	} else {
		for _, fw := range sendable {
			msg, err := message("")
			if err != nil {
				return errLocal
			}
			// Marked, so the copy coming back is not forwarded again.
			msg = io.MultiReader(bytes.NewReader(deliver.ForwardHeader(host, fw.alias, fw.alias)), msg)
			sender, storageID := ss.forwardSender(fw.domain)
			if err := ss.s.opts.Queue.Enqueue(ctx, msg, sender, storageID, fw.targets); err != nil {
				ss.s.log.Error("smtp: enqueue forward", "err", err)
				return errLocal
			}
			// Queued: it goes out, so it stays counted.
			fw.res = nil
			queued++
		}
		if reportsRes != nil {
			msg, err := message("")
			if err != nil {
				return errLocal
			}
			if err := ss.s.opts.Queue.Enqueue(ctx, msg, "", "", ss.reports); err != nil {
				ss.s.log.Error("smtp: enqueue report", "err", err)
				return errLocal
			}
			reportsRes = nil
			queued++
		}
	}
	accepted = true
	for i, m := range junkTo {
		rcpt := ss.rcptOf[m.StorageID]
		_, dom, _ := config.SplitAddress(rcpt)
		ss.noteFiltered(dom, m.StorageID, rcpt, storage.FilteredJunk, junkWhy[i])
	}
	store.CountTraffic(storage.TrafficReceived, 1)
	if v.junk {
		store.CountTraffic(storage.TrafficJunk, 1)
	}
	for _, e := range ss.notes {
		if err := store.AddEvent(ctx, e); err != nil {
			ss.s.log.Error("smtp: record event", "err", err)
		}
	}
	if ss.relay != "" {
		ss.s.log.Info("smtp: message received through a relay", "relay", ss.relay, "remote", ss.relayIP.String(), "client", ss.remote,
			"bytes", size, "mailboxes", delivered, "forwarded", queued, "junk", v.junk, "score", v.score.Points, "tls", ss.tls)
		return nil
	}
	ss.s.log.Info("smtp: message received", "remote", ss.remote, "bytes", size, "mailboxes", delivered,
		"forwarded", queued, "junk", v.junk, "score", v.score.Points, "tls", ss.tls)
	return nil
}

// check runs the authentication and content checks. It returns an SMTP
// error for messages that are refused.
func (ss *session) check(ctx context.Context, f *os.File, fields []field) (verdict, error) {
	var v verdict
	cfg := ss.dir.Config().Filter.WithDefaults()
	ver := auth.Verifier{Resolver: ss.s.opts.Filter.Resolver()}
	v.spf = ss.spfResult()
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return v, errLocal
	}
	v.dkim = ver.DKIM(ctx, f)
	// soft keeps checking a message from a relay that would be refused: it
	// goes to Junk with every point counted (relayed).
	soft := func(err error) bool {
		if ss.relay == "" {
			return false
		}
		if v.relayRefused == "" {
			v.relayRefused = errText(err)
		}
		return true
	}
	hdr := mimeHeader(fields)
	sc, fromDomains, unreadable := filter.CheckHeader(hdr, ss.rcptDomains, ss.ours)
	v.fromDomains = fromDomains
	v.score.Merge(sc)
	// A From that cannot be read gives no domain, so DMARC and the refusal
	// of forged own domains would not see it, while mail clients often
	// still show it. Mail from the internet must have a readable From
	// (RFC 5322 3.6); local programs (loopback) keep the score only.
	if unreadable && !ss.local() {
		ss.s.log.Info("smtp: refused unreadable From", "remote", ss.remote)
		if !soft(errBadFrom) {
			return v, errBadFrom
		}
	}
	// RFC 5322 3.6 allows one From and one Sender field. A second From
	// added above a message we once DKIM-signed keeps the signature valid
	// for the bottom one while mail clients show the top one, and DMARC
	// would pass (RFC 7489 6.6.1: such mail is typically rejected). The
	// submission service refuses the same; loopback keeps the score only.
	if !ss.local() {
		if len(hdr.Values("From")) > 1 {
			ss.s.log.Info("smtp: refused several From fields", "remote", ss.remote)
			if !soft(errManyFrom) {
				return v, errManyFrom
			}
		}
		if len(hdr.Values("Sender")) > 1 {
			ss.s.log.Info("smtp: refused several Sender fields", "remote", ss.remote)
			if !soft(errManySender) {
				return v, errManySender
			}
		}
	}
	quarantine := ""
	for i, d := range fromDomains {
		if i >= 5 {
			break
		}
		r := ver.DMARC(ctx, d, v.spf, v.dkim)
		v.dmarc = append(v.dmarc, r)
		if r.Result != auth.Fail {
			continue
		}
		switch r.Policy {
		case "reject":
			ss.s.log.Info("smtp: refused by DMARC policy", "remote", ss.remote, "domain", d)
			if !soft(errDMARCReject(d)) {
				return v, errDMARCReject(d)
			}
		case "quarantine":
			quarantine = d
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return v, errLocal
	}
	att := filter.ScanAttachments(f)
	if att.Refused != "" {
		ss.s.log.Info("smtp: refused attachment", "remote", ss.remote)
		v.harmful = true
		return v, errAttachment(att.Refused)
	}
	if !att.Parsed {
		v.score.Add(filter.PointsBrokenMIME, "mime-broken")
	}
	v.score.Merge(att.Score)
	mw := ss.s.opts.Filter.KnownMalware(ctx, att.Files, cfg.MalwareLists)
	if mw.Refused != "" {
		ss.s.log.Info("smtp: refused known malware", "remote", ss.remote, "list", mw.Zone)
		v.harmful = true
		return v, errMalware(mw.Refused)
	}
	v.score.Merge(mw.Score)
	v.score.Merge(ss.reverseDNS().Score())
	if helo, ok := ss.scoredHelo(); ok && filter.Checkable(ss.ip) {
		v.score.Merge(filter.HeloScore(helo, ss.ours))
	}
	switch v.spf.Result {
	case auth.SoftFail:
		v.score.Add(filter.PointsSPFSoftFail, "spf-softfail")
	case auth.Fail:
		v.score.Add(filter.PointsSPFFail, "spf-fail")
	}
	if d := ss.unauthenticatedOwn(v, fromDomains); d != "" {
		ss.s.log.Info("smtp: refused unauthenticated mail of a local domain", "remote", ss.remote, "domain", d)
		if !soft(errOwnDomain) {
			return v, errOwnDomain
		}
	}
	dkimPass, dkimFail := false, false
	for _, d := range v.dkim {
		dkimPass = dkimPass || d.Result == auth.Pass
		dkimFail = dkimFail || d.Result == auth.Fail || d.Result == auth.PermError
	}
	if dkimFail && !dkimPass {
		v.score.Add(filter.PointsDKIMFail, "dkim-fail")
	}
	v.score.Merge(ss.bl.Score)
	switch {
	case v.relayRefused != "":
		v.junk, v.why = true, "it came through a relay and would have been refused: "+v.relayRefused
		v.score.Reasons = append(v.score.Reasons, "relay-refused")
	case ss.bl.Refuse != "":
		// Only through a relay: anyone else listed was refused at RCPT.
		v.junk, v.why = true, "the sender's server is listed on "+ss.bl.Refuse
		v.score.Reasons = append(v.score.Reasons, "listed")
	case quarantine != "":
		v.junk, v.why = true, "the DMARC policy of "+quarantine+" asks to treat it as junk"
		v.score.Reasons = append(v.score.Reasons, "dmarc-quarantine")
	case v.score.Points >= cfg.JunkScore:
		v.junk, v.why = true, fmt.Sprintf("it was judged as junk (score %s)", v.score.String())
	}
	return v, nil
}

// spfPassFor tells whether SPF passed for the envelope sender's domain d
// (not for the HELO name).
func (ss *session) spfPassFor(d string) bool {
	r := ss.spfResult()
	return r.Result == auth.Pass && !r.Helo && strings.EqualFold(r.Domain, d)
}

// unauthenticatedOwn returns one of our domains that the envelope sender or
// a header From claims while neither SPF nor a DKIM signature passed for it
// (aligned as DMARC relaxed: the same organizational domain), or "". Mail
// of our domains is sent by this server and DKIM-signed, so such mail from
// outside is forged, whatever the domain's published DMARC policy says.
//
// Clients on a loopback address are exempt: they are programs on this
// server (local tools handing mail to port 25) that already run on the
// machine; the check exists to stop the internet. A proxy in front of
// port 25 would make every client look local, so none is supported.
func (ss *session) unauthenticatedOwn(v verdict, fromDomains []string) string {
	if ss.local() {
		return ""
	}
	authenticated := func(d string) bool {
		if v.spf.Result == auth.Pass && sameOrg(v.spf.Domain, d) {
			return true
		}
		for _, r := range v.dkim {
			if r.Result == auth.Pass && sameOrg(r.Domain, d) {
				return true
			}
		}
		return false
	}
	var claimed []string
	if _, d, ok := config.SplitAddress(directory.Normalize(ss.from)); ok {
		claimed = append(claimed, d)
	}
	claimed = append(claimed, fromDomains...)
	for _, d := range claimed {
		if ss.ours(d) && !authenticated(d) {
			return d
		}
	}
	return ""
}

// exactSender tells whether SPF or a DKIM signature passed for exactly the
// envelope sender's domain. Restricted groups need that: the relaxed
// alignment of unauthenticatedOwn would let a sibling domain under the
// same registrable domain (another customer's) speak for the sender.
// Loopback clients are exempt as there.
func (ss *session) exactSender(v verdict) bool {
	if ss.local() {
		return true
	}
	_, d, ok := config.SplitAddress(directory.Normalize(ss.from))
	if !ok {
		return false
	}
	if ss.spfPassFor(d) {
		return true
	}
	for _, r := range v.dkim {
		if r.Result == auth.Pass && strings.EqualFold(strings.TrimSuffix(r.Domain, "."), d) {
			return true
		}
	}
	return false
}

// fromAligned tells whether SPF or a DKIM signature passed for exactly the
// domain of the message's one From address (G5a: only such a message may
// change an organiser's event as a reply). As for restricted groups
// (exactSender), a sibling domain under the same registrable domain does
// not count, nor does a domain without a DMARC record on its own, and
// loopback clients are exempt.
func (ss *session) fromAligned(v verdict) bool {
	if len(v.fromDomains) != 1 {
		return false
	}
	if ss.local() {
		return true
	}
	d := strings.ToLower(strings.TrimSuffix(v.fromDomains[0], "."))
	if r := v.spf; r.Result == auth.Pass && !r.Helo && strings.EqualFold(strings.TrimSuffix(r.Domain, "."), d) {
		return true
	}
	for _, r := range v.dkim {
		if r.Result == auth.Pass && strings.EqualFold(strings.TrimSuffix(r.Domain, "."), d) {
			return true
		}
	}
	return false
}

// sameOrg tells whether a and b share their organizational domain.
func sameOrg(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSuffix(a, ".")), strings.ToLower(strings.TrimSuffix(b, "."))
	if a == "" || b == "" {
		return false
	}
	return a == b || auth.OrgDomain(a) == auth.OrgDomain(b)
}

// deliverMessage is the message as the mailboxes' filters see it: junk
// goes to Junk unless a filter moves it, and the checks' results decide
// whether filters may forward it or reply to it.
func (ss *session) deliverMessage(v verdict, size int64, open func() (io.Reader, error)) *deliver.Message {
	dm := &deliver.Message{Dir: ss.dir, Open: open, Size: size, EnvelopeFrom: ss.from, Junk: v.junk}
	_, fromDomain, hasDomain := config.SplitAddress(directory.Normalize(ss.from))
	if hasDomain && ss.ours(fromDomain) && ss.spfPassFor(fromDomain) {
		dm.SenderVerified = true
	}
	for _, r := range v.dmarc {
		dm.DMARCFail = dm.DMARCFail || r.Result == auth.Fail
	}
	dkimPass, dkimFail := false, false
	for _, d := range v.dkim {
		dkimPass = dkimPass || d.Result == auth.Pass
		dkimFail = dkimFail || d.Result == auth.Fail || d.Result == auth.PermError
	}
	dm.AuthFail = v.spf.Result == auth.Fail || dkimFail && !dkimPass
	// Confirmed sender: SPF passed for the envelope sender's domain, or a
	// DKIM signature of the same organisational domain passed.
	if hasDomain {
		dm.SenderAuthenticated = ss.spfPassFor(fromDomain)
		for _, d := range v.dkim {
			if d.Result == auth.Pass && sameOrg(d.Domain, fromDomain) {
				dm.SenderAuthenticated = true
			}
		}
	}
	dm.FromAligned = ss.fromAligned(v)
	dm.SpamTest, dm.SpamPercent = deliver.SpamValues(v.score.Points, ss.dir.Config().Filter.WithDefaults().JunkScore, v.junk)
	return dm
}

// learned is dm as mailbox m gets it once the spam filter that learns
// judged it with m's model (or the server's): its points join the content
// score for this mailbox alone, which may send it to Junk or keep it out.
// A DMARC policy asking for Junk always wins. dm itself when no model has
// learned enough or the judgement is unsure.
func (ss *session) learned(ctx context.Context, v verdict, dm *deliver.Message, m *config.Mailbox, tokens []uint64) *deliver.Message {
	if len(tokens) == 0 {
		return dm
	}
	j, err := ss.s.opts.Store.Judge(ctx, m.StorageID, tokens)
	if err != nil {
		ss.s.log.Error("smtp: judge with what was learned", "storage_id", m.StorageID, "err", err)
		return dm
	}
	threshold := ss.dir.Config().Filter.WithDefaults().JunkScore
	points, reason := bayes.Points(j.Probability, threshold)
	if j.Model == "" || reason == "" {
		return dm
	}
	total := v.score.Points + points
	junk := slices.Contains(v.score.Reasons, "dmarc-quarantine") || total >= threshold
	model := "mailbox"
	if j.Model == storage.ServerModel {
		model = "server"
	}
	header := fmt.Sprintf("%s: %.2f %+g (%s, %s)\r\n", filter.LearnedHeaderName, j.Probability, points, reason, model)
	test, percent := deliver.SpamValues(total, threshold, junk)
	ss.s.log.Info("smtp: judged with what was learned", "storage_id", m.StorageID, "probability", j.Probability, "points", points, "model", model, "junk", junk)
	return dm.ForMailbox(junk, test, percent, []byte(header))
}

// reserveForward counts one forwarded message against the alias domain's
// hourly sending limit; false (and an event) when it is reached.
func (ss *session) reserveForward(ctx context.Context, fw *forward) bool {
	res, ok, dom, max := ss.reserveDomains(ctx, []string{fw.domain})
	if ok {
		fw.res = res
		return true
	}
	ss.notes = append(ss.notes, config.Event{Kind: config.EventNotForwarded, Address: fw.alias,
		Detail: fmt.Sprintf("a message to %s was not forwarded to %s: the domain %s reached its limit of %d messages per hour",
			fw.alias, strings.Join(fw.targets, ", "), dom, max)})
	return false
}

// reserveReports counts the delivery reports passed back through SRS
// addresses once per message against each SRS domain's hourly sending
// limit, like forwards: otherwise anyone with an alias that forwards could
// make this server send unlimited null-sender mail to an address of their
// choice. nil (and events) when a limit is reached; then none of the
// reports is passed on.
func (ss *session) reserveReports(ctx context.Context) *reservation {
	res, ok, dom, max := ss.reserveDomains(ctx, ss.reportDoms)
	if ok {
		if res == nil {
			// Counting failed: passed on anyway, nothing to take back.
			res = &reservation{}
		}
		return res
	}
	for _, o := range ss.reports {
		ss.notes = append(ss.notes, config.Event{Kind: config.EventNotForwarded, Address: o,
			Detail: fmt.Sprintf("a delivery report for %s was not passed on: the domain %s reached its limit of %d messages per hour",
				o, dom, max)})
	}
	return nil
}

// reserveDomains counts one message against the hourly sending limit of
// every domain in doms for mail that outside mail triggers
// (storage.KeyAutoDomainSends), all or nothing, and returns the reservation (nil
// when counting failed and the message goes anyway). When a limit is
// reached it returns false, that domain and its limit.
func (ss *session) reserveDomains(ctx context.Context, doms []string) (*reservation, bool, string, int) {
	now := ss.s.opts.Now()
	limits := make([]storage.SendLimit, 0, len(doms))
	for _, dom := range doms {
		max := config.DefaultDomainSendPerHour
		if d, ok := ss.dir.Domain(dom); ok && d.SendPerHour > 0 {
			max = d.SendPerHour
		}
		// Counted apart from what the domain's mailboxes send themselves:
		// outside mail must not use that up.
		limits = append(limits, storage.SendLimit{Key: storage.KeyAutoDomainSends + dom, Since: now.Add(-time.Hour), Max: max})
	}
	i, err := ss.s.opts.Store.ReserveSend(ctx, limits, now)
	if err != nil {
		// Counting failed: send anyway rather than lose the message.
		ss.s.log.Error("smtp: count forward", "err", err)
		return nil, true, "", 0
	}
	if i < 0 {
		return &reservation{limits: limits, at: now}, true, "", 0
	}
	return nil, false, doms[i], limits[i].Max
}

// release takes back a reservation of a message that was not queued.
func (ss *session) release(r *reservation) {
	if r == nil || len(r.limits) == 0 {
		return
	}
	if err := ss.s.opts.Store.ReleaseSend(context.Background(), r.limits, r.at); err != nil {
		ss.s.log.Error("smtp: release forward count", "err", err)
	}
}

// forwardSender is the envelope sender of forwarded mail and the mailbox
// that gets its bounces: the null sender stays null; a sender of our own
// domains stays when SPF passed for it on this connection (bounces go to
// its mailbox, if it is one); everyone else gets an SRS address in the
// alias domain. Without the SPF condition, mail forged with one of our
// addresses would leave this server under that address, pass SPF at the
// target and send its bounces into the forged mailbox.
func (ss *session) forwardSender(aliasDomain string) (sender, storageID string) {
	if ss.from == "" {
		return "", ""
	}
	addr := directory.Normalize(ss.from)
	if _, d, ok := config.SplitAddress(addr); ok && ss.ours(d) && ss.spfPassFor(d) {
		if m, ok := ss.dir.Mailbox(addr); ok {
			return ss.from, m.StorageID
		}
		return ss.from, ""
	}
	srs, err := ss.s.opts.SRS.Forward(ss.from, aliasDomain)
	if err != nil {
		return "", ""
	}
	return srs, ""
}

// received is the Received header added on delivery.
func (ss *session) received() []byte {
	var b strings.Builder
	helo := sanitize(ss.conn.Hostname())
	if helo == "" {
		helo = "unknown"
	}
	with := "ESMTP"
	if ss.utf8 {
		with = "UTF8SMTP" // RFC 6531 4.3
	}
	tlsNote := ""
	if ss.tls {
		with += "S"
		tlsNote = " (" + ss.tlsVer + ")"
	}
	id := make([]byte, 8)
	rand.Read(id)
	remote := ss.remote
	if ss.relay != "" {
		// The server that connected, not the client it names.
		remote = ss.relayIP.String()
	}
	fmt.Fprintf(&b, "Received: from %s ([%s])\r\n\tby %s (OwnMail) with %s%s id %s;\r\n\t%s\r\n",
		helo, remote, ss.dir.Hostname(), with, tlsNote, hex.EncodeToString(id),
		ss.s.opts.Now().Format(time.RFC1123Z))
	return []byte(b.String())
}

// sanitize keeps printable ASCII without spaces or angle brackets, so
// client-supplied names cannot break the header.
func sanitize(s string) string {
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() < 255; i++ {
		c := s[i]
		if c > 0x20 && c < 0x7f && c != '<' && c != '>' && c != '(' && c != ')' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// printable keeps printable ASCII (with spaces) up to n bytes.
func printable(s string, n int) string {
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() < n; i++ {
		if c := s[i]; c >= 0x20 && c < 0x7f {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func randomKey() []byte {
	k := make([]byte, 32)
	rand.Read(k)
	return k
}

// heldFlags is what delivery of a held message needs later from the checks
// made when it came in.
type heldFlags struct {
	EnvelopeFrom        string `json:"envelope_from"`
	ForwardSender       string `json:"forward_sender,omitempty"`
	SenderVerified      bool   `json:"sender_verified,omitempty"`
	SenderAuthenticated bool   `json:"sender_authenticated,omitempty"`
	FromAligned         bool   `json:"from_aligned,omitempty"`
	AuthFail            bool   `json:"auth_fail,omitempty"`
	DMARCFail           bool   `json:"dmarc_fail,omitempty"`
	SpamTest            string `json:"spam_test,omitempty"`
	SpamPercent         string `json:"spam_percent,omitempty"`
}

// hold keeps the message for the moderators of group (#154). A group or
// sender with too many messages waiting already gets nothing more: the
// message is dropped for that group, as the sender is never told.
func (ss *session) hold(ctx context.Context, group string, dm *deliver.Message, message func(string) (io.Reader, error)) error {
	_, dom, _ := config.SplitAddress(group)
	fwd, _ := ss.forwardSender(dom)
	flags, _ := json.Marshal(heldFlags{EnvelopeFrom: ss.from, ForwardSender: fwd, SenderVerified: dm.SenderVerified,
		SenderAuthenticated: dm.SenderAuthenticated, FromAligned: dm.FromAligned, AuthFail: dm.AuthFail, DMARCFail: dm.DMARCFail,
		SpamTest: dm.SpamTest, SpamPercent: dm.SpamPercent})
	r, err := message("")
	if err != nil {
		return errLocal
	}
	h, err := ss.s.opts.Store.Hold(ctx, group, directory.Normalize(ss.from), string(flags), r)
	if errors.Is(err, storage.ErrHeldFull) {
		ss.s.log.Info("smtp: too many messages wait for a moderated group; dropped", "group", group, "remote", ss.remote)
		return nil
	}
	if err != nil {
		ss.s.log.Error("smtp: hold message", "group", group, "err", err)
		return errLocal
	}
	if ss.s.opts.Held != nil {
		ss.s.opts.Held(h)
	}
	return nil
}

// ErrGroupGone: a held message's group no longer delivers anywhere.
var ErrGroupGone = errors.New("the group no longer delivers anywhere")

// ErrHeldMailboxFull: a mailbox the held message's group delivers to has
// no room for it; the message keeps waiting.
var ErrHeldMailboxFull = errors.New("a mailbox of the group is full")

// releaseMu makes letting held messages through one at a time, so two
// moderators letting the same one through at once deliver it once.
var releaseMu sync.Mutex

// ReleaseHeld delivers a held message to its group as it is now, as if it
// had just come in, and removes it from what waits. A message decided
// already gives storage.ErrNotHeld.
func (s *Server) ReleaseHeld(ctx context.Context, id string) error {
	return ReleaseHeld(ctx, s.opts, id)
}

// ReleaseHeld is Server.ReleaseHeld with the options of a server that need
// not listen. The message is removed from what waits only once every
// mailbox stored it: when one has no room (ErrHeldMailboxFull) or storing
// fails, it keeps waiting and the moderator is told, as a sender would be.
func ReleaseHeld(ctx context.Context, o Options, id string) error {
	s := struct {
		opts Options
		log  *slog.Logger
	}{o, o.Logger}
	if s.log == nil {
		s.log = slog.Default()
	}
	releaseMu.Lock()
	defer releaseMu.Unlock()
	h, f, err := s.opts.Store.OpenHeld(ctx, id)
	if err != nil {
		return err
	}
	defer f.Close()
	var fl heldFlags
	json.Unmarshal([]byte(h.Flags), &fl)
	dir := s.opts.Directory()
	route, out := dir.Resolve(h.Group)
	if out == directory.Unknown || out == directory.NoPostmaster {
		return ErrGroupGone
	}
	// Room in every mailbox first, so a message that cannot go everywhere
	// is stored nowhere and can be let through again later.
	for _, m := range route.Mailboxes {
		if m.QuotaBytes <= 0 {
			continue
		}
		u, err := s.opts.Store.Usage(ctx, m.StorageID)
		if err != nil {
			return err
		}
		if u.Bytes+h.Size > m.QuotaBytes {
			s.log.Info("smtp: held message not let through: mailbox full", "group", h.Group, "mailbox", m.Address)
			return ErrHeldMailboxFull
		}
	}
	open := func() (io.Reader, error) {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		return f, nil
	}
	dm := &deliver.Message{Dir: dir, Open: open, Size: h.Size, EnvelopeFrom: fl.EnvelopeFrom, SenderVerified: fl.SenderVerified,
		SenderAuthenticated: fl.SenderAuthenticated, FromAligned: fl.FromAligned, AuthFail: fl.AuthFail, DMARCFail: fl.DMARCFail,
		SpamTest: fl.SpamTest, SpamPercent: fl.SpamPercent}
	var pending []*deliver.Pending
	abort := func() {
		for _, p := range pending {
			p.Abort(ctx)
		}
	}
	for _, m := range route.Mailboxes {
		p, err := s.opts.Deliver.Store(ctx, dm, deliver.Recipient{Mailbox: m, Rcpt: h.Group})
		switch {
		case err == nil:
			pending = append(pending, p)
		case errors.Is(err, storage.ErrOverQuota):
			// Full after all: mailboxes that stored it get it twice if it
			// is let through again, which is better than never for this one.
			abort()
			s.log.Info("smtp: held message not let through: mailbox full", "group", h.Group, "mailbox", m.Address)
			return ErrHeldMailboxFull
		default:
			abort()
			return err
		}
	}
	if len(route.External) > 0 && s.opts.Queue != nil {
		r, err := open()
		if err == nil {
			r = io.MultiReader(bytes.NewReader(deliver.ForwardHeader(dir.Hostname(), h.Group, h.Group)), r)
			err = s.opts.Queue.Enqueue(ctx, r, fl.ForwardSender, "", route.External)
		}
		if err != nil {
			abort()
			return err
		}
	}
	// Delivered: no longer waits. A moderator who discarded it meanwhile
	// does not undo the delivery.
	if err := s.opts.Store.DropHeld(ctx, id); err != nil && !errors.Is(err, storage.ErrNotHeld) {
		s.log.Error("smtp: remove a held message let through", "group", h.Group, "err", err)
	}
	for _, p := range pending {
		p.Finish(ctx)
	}
	s.log.Info("smtp: held message let through", "group", h.Group, "mailboxes", len(pending), "external", len(route.External))
	return nil
}

// decodeWords decodes encoded words of a header value; the raw value when
// it cannot.
func decodeWords(v string) string {
	d := mime.WordDecoder{CharsetReader: charset.Reader}
	s, err := d.DecodeHeader(strings.TrimSpace(v))
	if err != nil {
		return strings.TrimSpace(v)
	}
	return s
}

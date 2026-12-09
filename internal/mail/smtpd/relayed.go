package smtpd

import (
	"errors"
	"net/netip"
	"strings"

	"github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownmail/internal/mail/auth"
	"github.com/ownlabs-dev/ownmail/internal/mail/filter"
)

// Mail through a trusted incoming relay (#180): the relay received the
// message from the real client and added a Received field on top. That
// field (and only that one, or the ones the relay added for its own hops)
// names the client that the checks judge. Every field further down was
// written by someone else and may be forged, so it is never read.

// maxRelayHops is how many Received fields of the relay's own hops (a
// content filter on its loopback address, a second relay of the same
// provider) are passed over before giving up.
const maxRelayHops = 5

// relayedClient returns the client the trusted relay received the message
// from: the topmost Received field, passing over fields whose client is a
// loopback address or itself a trusted relay (hops inside the relay). ok
// is false when that field cannot be read.
func relayedClient(fields []field, trusted func(netip.Addr) bool) (ip netip.Addr, helo string, ok bool) {
	hops := 0
	for _, f := range fields {
		if !strings.EqualFold(f.Name, "Received") {
			continue
		}
		ip, helo, ok := parseReceived(f.Value())
		if !ok {
			return netip.Addr{}, "", false
		}
		if ip.IsLoopback() || trusted(ip) {
			if hops++; hops >= maxRelayHops {
				return netip.Addr{}, "", false
			}
			continue
		}
		return ip, helo, true
	}
	return netip.Addr{}, "", false
}

// parseReceived reads the client's address and HELO name from the "from"
// part of a Received field (RFC 5321 4.4). Servers write it differently:
//
//	from helo.example (rdns.example [203.0.113.5])          Postfix, Sendmail, Gmail
//	from helo.example (unknown [IPv6:2001:db8::5])          Postfix, IPv6
//	from rdns.example ([203.0.113.5]:4711 helo=helo.example) Exim
//	from [203.0.113.5] (helo=helo.example)                  Exim, no reverse name
//	from unknown (HELO helo.example) (203.0.113.5)          qmail
//	from host.outbound.example (2603:10a6::5)               Microsoft
//	from helo.example ([203.0.113.5])                       OwnMail
//
// An address in square brackets inside the comment wins over one outside
// (which is an address literal given as HELO), and both over a bare one.
func parseReceived(v string) (ip netip.Addr, helo string, ok bool) {
	v = strings.Join(strings.Fields(v), " ")
	if len(v) < 5 || !strings.EqualFold(v[:5], "from ") {
		return netip.Addr{}, "", false
	}
	rest := v[5:]
	// The from part ends at " by " outside a comment.
	depth, end := 0, len(rest)
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ' ':
			if depth == 0 && len(rest) >= i+4 && strings.EqualFold(rest[i:i+4], " by ") {
				end = i
				i = len(rest)
			}
		}
	}
	clause := rest[:end]
	if i := strings.IndexAny(clause, " ("); i >= 0 {
		helo = clause[:i]
	} else {
		helo = clause
	}
	lower := strings.ToLower(clause)
	if i := strings.Index(lower, "helo="); i >= 0 {
		helo = token(clause[i+len("helo="):])
	} else if i := strings.Index(lower, "(helo "); i >= 0 {
		helo = token(clause[i+len("(helo "):])
	}
	if strings.EqualFold(helo, "unknown") {
		helo = ""
	}
	helo = sanitize(helo)

	var inside, outside, bare netip.Addr
	depth = 0
	for i := 0; i < len(clause); i++ {
		switch c := clause[i]; c {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case '[':
			j := strings.IndexByte(clause[i:], ']')
			if j < 0 {
				break
			}
			if a, ok := parseAddr(clause[i+1 : i+j]); ok {
				if depth > 0 && !inside.IsValid() {
					inside = a
				} else if depth == 0 && !outside.IsValid() {
					outside = a
				}
			}
			i += j
		default:
			if depth > 0 && !bare.IsValid() && (i == 0 || strings.IndexByte(" (", clause[i-1]) >= 0) {
				if a, ok := parseAddr(token(clause[i:])); ok {
					bare = a
				}
			}
		}
	}
	for _, a := range []netip.Addr{inside, outside, bare} {
		if a.IsValid() {
			return a, helo, true
		}
	}
	return netip.Addr{}, "", false
}

// parseAddr reads an address as Received fields write it ("IPv6:" before
// IPv6 addresses is optional).
func parseAddr(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if len(s) > 5 && strings.EqualFold(s[:5], "ipv6:") {
		s = s[5:]
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return a.Unmap().WithZone(""), true
}

// token is s up to the first space, parenthesis or bracket.
func token(s string) string {
	if i := strings.IndexAny(s, " ()[];,"); i >= 0 {
		return s[:i]
	}
	return s
}

// errDropped: a message from a relay was refused by the checks and is not
// kept; the relay is told it was accepted.
var errDropped = errors.New("dropped")

// judgeRelayedClient points the checks at the client the relay names in
// its Received field: SPF, the blocklists, the reverse name and the score
// judge that address and HELO name (the relay's own HELO name is never
// scored). When the field cannot be read, the
// relay's own address is judged, as for any other connection.
func (ss *session) judgeRelayedClient(fields []field) {
	ss.ip, ss.helo, ss.remote = ss.relayIP, "", ss.relayIP.String()
	ss.spfDone, ss.ptrDone, ss.blDone = false, false, false
	ss.spf, ss.rdns, ss.bl = auth.SPFResult{}, filter.ReverseDNS{}, filter.BlocklistResult{}
	if ip, helo, ok := relayedClient(fields, ss.dir.TrustedRelay); ok {
		ss.ip, ss.helo, ss.remote = ip, helo, ip.String()
	} else {
		ss.s.log.Warn("smtp: the relay's Received field names no client; judging the relay's own address",
			"relay", ss.relay, "remote", ss.remote)
	}
	ss.blocklists()
}

// relayedRefusal handles a refusal of a message from a relay that check
// still returns: the relay has accepted it already, and refusing it now
// would make the relay bounce it to a sender who is usually forged.
// Dangerous attachments are not kept at all (errDropped, recorded as
// refused); anything else goes to Junk (check itself turns its other
// refusals into junk, counting every point). Temporary answers stay: the
// relay tries again later.
func (ss *session) relayedRefusal(v verdict, err error) (verdict, error) {
	var se *smtp.SMTPError
	if !errors.As(err, &se) || se.Code < 500 {
		return v, err
	}
	if v.harmful {
		ss.drop(err)
		return v, errDropped
	}
	v.junk, v.why = true, "it came through a relay and would have been refused: "+se.Message
	v.score.Reasons = append(v.score.Reasons, "relay-refused")
	return v, nil
}

// drop records a message from a relay that is not kept as refused for
// each of its recipients.
func (ss *session) drop(err error) {
	ss.s.log.Info("smtp: message from a relay not kept", "relay", ss.relay, "client", ss.remote, "why", errText(err))
	ss.countRefusal(err)
	ss.noteRefused(err)
}

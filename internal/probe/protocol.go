// Package probe is the checking service behind "Reachable from outside"
// (#182): `ownmail probe` connects to the mail ports of a mail server from
// another machine and says, per port and address family, whether they can
// be reached. OwnMail (internal/control, reach.go) asks it when an admin
// presses the button.
//
// It must not become a port scanner for anyone who finds it:
//
//   - it connects only to the host name in the request, and only to the
//     fixed list Ports;
//   - before connecting, it fetches
//     https://<host>/.well-known/ownmail-probe/<token>, which OwnMail
//     serves only while a check of its own runs, and the answer must be the
//     token: whoever asks controls the web server of that name;
//   - it never connects to addresses that are not public (loopback,
//     private networks), also not when the name points there;
//   - requests are limited per host, per requesting address and in total.
//
// The answer carries states and short codes only, never a banner or any
// other text the server sent.
package probe

import (
	"net/netip"
	"strings"
)

// Path is where the probe takes requests (POST, JSON Request).
const Path = "/v1/check"

// TokenPath is the path under which the mail server serves the token of a
// running check; the token follows it.
const TokenPath = "/.well-known/ownmail-probe/"

// TokenLen is the length of a token: hex characters of 16 random bytes.
const TokenLen = 32

// Ports are the only ports the probe connects to: incoming mail (25),
// mail programs sending (465, 587), reading (993) and managing filters
// (4190), and the web (443) for the administration and the setup of mail
// programs. The list is fixed; a request cannot change it.
var Ports = []int{25, 465, 587, 993, 4190, 443}

// Address families.
const (
	IPv4 = "ipv4"
	IPv6 = "ipv6"
)

// States of a port.
const (
	// Open: connects, and everything expected of the port holds.
	Open = "open"
	// Closed: the connection is refused (nothing listens, or a firewall
	// refuses it).
	Closed = "closed"
	// Filtered: no answer at all (a firewall drops it).
	Filtered = "filtered"
	// Mismatch: something answers, but not as expected (another program,
	// the wrong name, no encryption, the wrong certificate); Problem says
	// what.
	Mismatch = "mismatch"
	// NoAddress: the name has no address of this family.
	NoAddress = "no_address"
	// Untested: the probe itself cannot reach addresses of this family.
	Untested = "untested"
)

// Problems of a port in state Mismatch.
const (
	// ProblemOther: the answer is not the one of the expected service.
	ProblemOther = "other_program"
	// ProblemName: the mail server greets with another name.
	ProblemName = "greeting_name"
	// ProblemNoStartTLS: encryption is not offered.
	ProblemNoStartTLS = "no_starttls"
	// ProblemTLS: encryption could not be set up.
	ProblemTLS = "tls"
	// ProblemCertificate: the certificate does not fit the name.
	ProblemCertificate = "certificate"
)

// Certificate fit.
const (
	CertFits  = "fits"
	CertWrong = "wrong"
)

// Error codes of a refused request.
const (
	ErrInvalid     = "invalid_request"
	ErrNoAddress   = "no_public_address"
	ErrToken       = "token_refused"
	ErrTooMany     = "too_many_requests"
	ErrBusy        = "busy"
	ErrUnavailable = "unavailable"
)

// Request asks for a check: the mail server's name and the token it
// serves under TokenPath. Nothing else is sent.
type Request struct {
	Host  string `json:"host"`
	Token string `json:"token"`
}

// Result is the answer to a Request.
type Result struct {
	Host   string      `json:"host"`
	Checks []PortCheck `json:"checks"`
}

// PortCheck is the state of one port over one address family.
type PortCheck struct {
	Port   int    `json:"port"`
	Family string `json:"family"`
	State  string `json:"state"`
	// Problem says what does not fit when State is Mismatch.
	Problem string `json:"problem,omitempty"`
	// Certificate is CertFits or CertWrong once a certificate was seen.
	Certificate string `json:"certificate,omitempty"`
}

// ErrorAnswer is the answer to a refused request.
type ErrorAnswer struct {
	Error string `json:"error"`
}

// ValidToken: s is a token as OwnMail makes them.
func ValidToken(s string) bool {
	if len(s) != TokenLen {
		return false
	}
	for _, c := range s {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// NormalizeHost returns h as a host name the probe connects to, lower
// case and without a final dot; ok is false for anything else (an
// address, a single label, a name with characters a host name cannot
// have).
func NormalizeHost(h string) (string, bool) {
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	if len(h) == 0 || len(h) > 253 || !strings.Contains(h, ".") {
		return "", false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return "", false
	}
	labels := strings.Split(h, ".")
	for _, l := range labels {
		if len(l) == 0 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return "", false
		}
		for _, c := range l {
			if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-') {
				return "", false
			}
		}
	}
	// A top-level label of digits only is an address in disguise.
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", false
	}
	return h, true
}

// KnownState: s is one of the states above.
func KnownState(s string) bool {
	switch s {
	case Open, Closed, Filtered, Mismatch, NoAddress, Untested:
		return true
	}
	return false
}

// KnownProblem: s is "" or one of the problems above.
func KnownProblem(s string) bool {
	switch s {
	case "", ProblemOther, ProblemName, ProblemNoStartTLS, ProblemTLS, ProblemCertificate:
		return true
	}
	return false
}

// PublicAddress: a is reachable from the Internet (not loopback, private,
// link-local, shared or documentation space).
func PublicAddress(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range nonPublic {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("fec0::/10"),
}

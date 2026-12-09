package filter

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Time limits of the reverse DNS checks. The forward lookups of the names
// run at once, so a client costs at most both limits together.
const (
	ptrTimeout     = 10 * time.Second
	forwardTimeout = 5 * time.Second
	// maxPTRNames bounds the names whose addresses are looked up.
	maxPTRNames = 5
)

// ReverseDNS is what the reverse DNS of a client says.
type ReverseDNS struct {
	// Has: the address has a reverse DNS name. Known is false when the
	// lookup failed for another reason than the name not existing.
	Has, Known bool
	// Confirmed: one of the names resolves back to the address
	// (forward-confirmed reverse DNS). ConfirmKnown is false when no
	// forward lookup gave an answer, so nothing can be said.
	Confirmed, ConfirmKnown bool
}

// Score is the points for the reverse DNS: none when the lookups failed.
func (r ReverseDNS) Score() Score {
	var s Score
	switch {
	case !r.Known:
	case !r.Has:
		s.Add(PointsNoPTR, "no-ptr")
	case r.ConfirmKnown && !r.Confirmed:
		s.Add(PointsPTRMismatch, "ptr-mismatch")
	}
	return s
}

// ReverseDNS looks up ip's reverse DNS names and whether one of them
// resolves back to ip.
func (f *Filter) ReverseDNS(ctx context.Context, ip netip.Addr) ReverseDNS {
	ip = ip.Unmap().WithZone("")
	var r ReverseDNS
	pctx, cancel := context.WithTimeout(ctx, ptrTimeout)
	names, err := f.opts.Resolver.LookupAddr(pctx, ip.String())
	cancel()
	if err != nil {
		if de, ok := err.(*net.DNSError); ok && de.IsNotFound {
			r.Known = true
		}
		return r
	}
	r.Known = true
	r.Has = len(names) > 0
	if !r.Has {
		return r
	}
	if len(names) > maxPTRNames {
		names = names[:maxPTRNames]
	}
	fctx, cancel := context.WithTimeout(ctx, forwardTimeout)
	defer cancel()
	type answer struct{ confirmed, known bool }
	answers := make([]answer, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			addrs, err := f.opts.Resolver.LookupIPAddr(fctx, n)
			if err != nil {
				de, ok := err.(*net.DNSError)
				answers[i].known = ok && de.IsNotFound
				return
			}
			answers[i].known = true
			for _, a := range addrs {
				if got, ok := netip.AddrFromSlice(a.IP); ok && got.Unmap() == ip {
					answers[i].confirmed = true
					return
				}
			}
		}()
	}
	wg.Wait()
	for _, a := range answers {
		r.Confirmed = r.Confirmed || a.confirmed
		r.ConfirmKnown = r.ConfirmKnown || a.known
	}
	return r
}

// HeloScore is the points for the name a client greeted with (HELO or
// EHLO): a name that is neither a full domain name nor an address literal
// (RFC 5321 4.1.4), or one of ours (our host name or a mail domain, which
// an outside client has no business using). ours tells whether a domain
// (lower case, without a final dot) is ours. Callers skip local clients.
func HeloScore(helo string, ours func(string) bool) Score {
	var s Score
	name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(helo), "."))
	switch {
	case addressLiteral(name):
	case !fullDomainName(name):
		s.Add(PointsBadHelo, "helo-bad")
	case ours != nil && ours(name):
		s.Add(PointsOwnHelo, "helo-ours")
	}
	return s
}

// addressLiteral tells whether s is "[192.0.2.1]" or "[IPv6:2001:db8::1]".
func addressLiteral(s string) bool {
	if len(s) < 3 || s[0] != '[' || s[len(s)-1] != ']' {
		return false
	}
	s = s[1 : len(s)-1]
	if v6, ok := strings.CutPrefix(s, "ipv6:"); ok {
		ip, err := netip.ParseAddr(v6)
		return err == nil && ip.Is6() && ip.Zone() == ""
	}
	ip, err := netip.ParseAddr(s)
	return err == nil && ip.Is4()
}

// fullDomainName tells whether s (lower case, no final dot) is a domain
// name of at least two labels under a top-level domain with a letter, not
// a bare address and not localhost.
func fullDomainName(s string) bool {
	if len(s) > 253 || s == "localhost.localdomain" || strings.HasSuffix(s, ".localhost") {
		return false
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range []byte(l) {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	tld := labels[len(labels)-1]
	return strings.ContainsFunc(tld, func(r rune) bool { return r >= 'a' && r <= 'z' })
}

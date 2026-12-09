package filter

import (
	"io"
	"mime"
	"net/mail"
	"net/textproto"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// CheckHeader scores the header of an incoming message and returns the
// domains of its From addresses (lowercase, without duplicates) for DMARC.
// rcptDomains are the domains of the message's local recipients; own tells
// whether a domain is one of this server's.
//
// unreadable reports a From field that is present but cannot be parsed (or
// has an address without a domain). Such a value contributes no domain, so
// the caller must not let it pass the domain-based checks (DMARC, the
// refusal of forged own domains) unnoticed.
func CheckHeader(h textproto.MIMEHeader, rcptDomains []string, own func(string) bool) (sc Score, domains []string, unreadable bool) {
	if strings.TrimSpace(h.Get("Message-Id")) == "" {
		sc.Add(PointsNoMessageID, "no-message-id")
	}
	if d := strings.TrimSpace(h.Get("Date")); d == "" {
		sc.Add(PointsNoDate, "no-date")
	} else if _, err := mail.ParseDate(d); err != nil {
		sc.Add(PointsNoDate, "bad-date")
	}
	values := h.Values("From")
	switch {
	case len(values) == 0:
		sc.Add(PointsBadFrom, "no-from")
		return sc, nil, false
	case len(values) > 1:
		sc.Add(PointsBadFrom, "multiple-from")
	}
	spoofed, bad := false, false
	for _, v := range values {
		list, err := (&mail.AddressParser{WordDecoder: wordDecoder}).ParseList(v)
		if err != nil || len(list) == 0 {
			bad = true
			continue
		}
		for _, a := range list {
			i := strings.LastIndexByte(a.Address, '@')
			if i < 0 {
				bad = true
				continue
			}
			// An internationalized domain is compared and looked up as
			// its A-label (RFC 8616), like the envelope's.
			d := config.ASCIIDomain(a.Address[i+1:])
			if !contains(domains, d) {
				domains = append(domains, d)
			}
			if own(d) || a.Name == "" {
				continue
			}
			name := strings.ToLower(a.Name)
			for _, rd := range rcptDomains {
				if strings.Contains(name, "@"+rd) {
					spoofed = true
				}
			}
		}
	}
	if bad {
		sc.Add(PointsBadFrom, "bad-from")
	}
	if spoofed {
		sc.Add(PointsSpoofedName, "spoofed-name")
	}
	return sc, domains, bad
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var wordDecoder = &mime.WordDecoder{CharsetReader: func(_ string, r io.Reader) (io.Reader, error) {
	// Unknown charsets: keep the bytes; only addresses and ASCII
	// fragments matter here.
	return r, nil
}}

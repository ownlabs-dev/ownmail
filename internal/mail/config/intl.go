package config

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
	"golang.org/x/text/unicode/norm"
)

// Internationalized addresses (SMTPUTF8, RFC 6531/6532).
//
// Domains are kept, configured and looked up in their ASCII form: an
// internationalized domain name becomes its A-label ("bücher.de" →
// "xn--bcher-kva.de"), so both spellings name the same domain. Local parts
// of addresses elsewhere may contain UTF-8; they are compared in Unicode
// normalization form C and lowercase (directory.Normalize). Addresses of
// our own mailboxes and aliases stay ASCII (ValidAddress).

// MaxIntlLocalBytes and MaxIntlAddressBytes bound an address with
// non-ASCII characters, in octets (RFC 5321 4.5.3.1, which counts octets
// for UTF-8 addresses too, RFC 6531 3.3).
const (
	MaxIntlLocalBytes   = 64
	MaxIntlAddressBytes = 254
)

// IsASCII tells whether s has only ASCII characters.
func IsASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// ASCIIDomain returns the domain d lowercase, with internationalized labels
// as A-labels (IDNA2008 with the UTS #46 mapping for lookups). A name that
// is ASCII already comes back only lowercased; one that cannot be converted
// comes back lowercased too, so it never matches a configured domain and
// fails in DNS.
func ASCIIDomain(d string) string {
	d = strings.ToLower(d)
	if IsASCII(d) {
		return d
	}
	a, err := idna.Lookup.ToASCII(d)
	if err != nil {
		return d
	}
	return a
}

// EnvelopeAddress returns an address from an SMTP envelope in the form it
// is kept and passed on in: the domain as ASCIIDomain gives it, a local
// part with non-ASCII characters in normalization form C (RFC 6532 3.1),
// its case kept. ASCII addresses come back unchanged.
func EnvelopeAddress(addr string) string {
	if IsASCII(addr) {
		return addr
	}
	local, dom, ok := SplitAddress(addr)
	if !ok {
		return norm.NFC.String(addr)
	}
	return norm.NFC.String(local) + "@" + ASCIIDomain(norm.NFC.String(dom))
}

// ValidIntlAddress tells whether an address from outside (the envelope of
// SMTP, already normalized) is acceptable when it has non-ASCII
// characters: valid UTF-8 without control characters, spaces or the
// characters that end an address, a local part of at most
// MaxIntlLocalBytes and a whole address of at most MaxIntlAddressBytes
// octets. ASCII addresses are not checked here (they pass as before).
func ValidIntlAddress(addr string) bool {
	if IsASCII(addr) {
		return true
	}
	if len(addr) > MaxIntlAddressBytes || !utf8.ValidString(addr) {
		return false
	}
	local, dom, ok := SplitAddress(addr)
	if !ok || len(local) > MaxIntlLocalBytes || dom == "" {
		return false
	}
	for _, r := range addr {
		switch {
		case r < 0x20, r == 0x7f, r >= 0x80 && r < 0xa0: // C0, DEL, C1
			return false
		case r == ' ', r == '<', r == '>', r == '\\', r == '"':
			return false
		case r == 0x2028, r == 0x2029, r == 0xfeff, r == utf8.RuneError:
			return false
		}
	}
	// The domain must have become ASCII (normalized); a name that could
	// not be converted is no domain.
	return IsASCII(dom)
}

// ValidOutsideAddress tells whether a normalized address of someone
// elsewhere can be sent to: ValidAddress, or one with non-ASCII characters
// that ValidIntlAddress accepts, in a valid (ASCII) domain.
func ValidOutsideAddress(addr string) bool {
	if IsASCII(addr) {
		return ValidAddress(addr)
	}
	_, dom, ok := SplitAddress(addr)
	return ok && ValidIntlAddress(addr) && ValidDomain(dom)
}

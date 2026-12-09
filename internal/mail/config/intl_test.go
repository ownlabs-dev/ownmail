package config

import (
	"strings"
	"testing"
)

func TestASCIIDomain(t *testing.T) {
	for in, want := range map[string]string{
		"example.org":       "example.org",
		"Example.ORG":       "example.org",
		"bücher.de":         "xn--bcher-kva.de",
		"BÜCHER.de":         "xn--bcher-kva.de",
		"xn--bcher-kva.de":  "xn--bcher-kva.de",
		"παράδειγμα.δοκιμή": "xn--hxajbheg2az3al.xn--jxalpdlp",
		"bü\xffcher.de":     "bü\ufffdcher.de", // not convertible: no domain
		"例え.テスト":            "xn--r8jz45g.xn--zckzah",
	} {
		if got := ASCIIDomain(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestEnvelopeAddress(t *testing.T) {
	for in, want := range map[string]string{
		"alice@example.org":        "alice@example.org",
		"Alice@Example.org":        "Alice@Example.org", // ASCII: unchanged
		"Jörg@bücher.de":           "Jörg@xn--bcher-kva.de",
		"jo\u0308rg@example.de":    "jörg@example.de", // NFD → NFC
		"alice@xn--bcher-kva.de":   "alice@xn--bcher-kva.de",
		"δοκιμή@παράδειγμα.δοκιμή": "δοκιμή@xn--hxajbheg2az3al.xn--jxalpdlp",
	} {
		if got := EnvelopeAddress(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestValidIntlAddress(t *testing.T) {
	for in, want := range map[string]bool{
		"alice@example.org":                      true, // ASCII: not this check's business
		"jörg@example.de":                        true,
		"δοκιμή@xn--hxajbheg2az3al.xn--jxalpdlp": true,
		"jörg@bücher.de":                         false, // not normalized
		"j\xffrg@example.de":                     false,
		"jö rg@example.de":                       false,
		"jö\u0085@example.de":                    false, // C1 control
		"jö @example.de":                         false,
		"jö<@example.de":                         false,
		"jörg@":                                  false,
		"@bü.de":                                 false,
		strings.Repeat("ö", 32) + "@example.de":  true, // 64 octets
		strings.Repeat("ö", 33) + "@example.de":  false,
		"ö@" + strings.Repeat("a", 252):          false,
	} {
		if got := ValidIntlAddress(in); got != want {
			t.Errorf("%q: %v", in, got)
		}
	}
	for in, want := range map[string]bool{
		"alice@example.org":     true,
		"Alice@example.org":     false, // not normalized
		"jörg@example.de":       true,
		"jörg@localhost":        false,
		"jörg@xn--bcher-kva.de": true,
	} {
		if got := ValidOutsideAddress(in); got != want {
			t.Errorf("outside %q: %v", in, got)
		}
	}
}

package filter

import (
	"context"
	"net"
	"net/netip"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
)

func TestReverseDNS(t *testing.T) {
	f := New(Options{Resolver: &mailtest.Resolver{
		PTR: map[string][]string{
			"192.0.2.1":   {"mx.sender.test."},
			"192.0.2.2":   {"forged.test."},
			"192.0.2.3":   {"gone.test."},
			"192.0.2.4":   {"slow.test."},
			"192.0.2.5":   {"other.test.", "mx2.sender.test."},
			"2001:db8::1": {"v6.sender.test."},
		},
		IP: map[string][]net.IPAddr{
			"mx.sender.test.":  ip4("192.0.2.1"),
			"forged.test.":     ip4("198.51.100.1"),
			"other.test.":      ip4("198.51.100.2"),
			"mx2.sender.test.": ip4("192.0.2.5"),
			"v6.sender.test.":  {{IP: net.ParseIP("2001:db8::1")}},
		},
		Fail: map[string]bool{"192.0.2.9": true, "slow.test.": true},
	}})
	ctx := context.Background()
	for _, c := range []struct {
		ip    string
		want  ReverseDNS
		score string
	}{
		{"192.0.2.1", ReverseDNS{Has: true, Known: true, Confirmed: true, ConfirmKnown: true}, "0"},
		{"::ffff:192.0.2.1", ReverseDNS{Has: true, Known: true, Confirmed: true, ConfirmKnown: true}, "0"},
		{"192.0.2.2", ReverseDNS{Has: true, Known: true, ConfirmKnown: true}, "1 (ptr-mismatch)"},
		{"192.0.2.3", ReverseDNS{Has: true, Known: true, ConfirmKnown: true}, "1 (ptr-mismatch)"}, // name does not exist
		{"192.0.2.4", ReverseDNS{Has: true, Known: true}, "0"},                                    // forward lookup failed
		{"192.0.2.5", ReverseDNS{Has: true, Known: true, Confirmed: true, ConfirmKnown: true}, "0"},
		{"2001:db8::1", ReverseDNS{Has: true, Known: true, Confirmed: true, ConfirmKnown: true}, "0"},
		{"192.0.2.8", ReverseDNS{Known: true}, "1.5 (no-ptr)"},
		{"192.0.2.9", ReverseDNS{}, "0"}, // reverse lookup failed
	} {
		got := f.ReverseDNS(ctx, netip.MustParseAddr(c.ip))
		if got != c.want || got.Score().String() != c.score {
			t.Errorf("%s: %+v %s, want %+v %s", c.ip, got, got.Score(), c.want, c.score)
		}
	}
}

func TestHeloScore(t *testing.T) {
	ours := func(d string) bool { return d == "example.org" || d == "mail.example.net" }
	for helo, want := range map[string]string{
		"mx.sender.test":        "0",
		"MX.Sender.Test.":       "0",
		"[192.0.2.1]":           "0",
		"[IPv6:2001:db8::1]":    "0",
		"xn--bcher-kva.example": "0",
		"":                      "1 (helo-bad)",
		"localhost":             "1 (helo-bad)",
		"localhost.localdomain": "1 (helo-bad)",
		"foo.localhost":         "1 (helo-bad)",
		"desktop-pc":            "1 (helo-bad)",
		"192.0.2.1":             "1 (helo-bad)",
		"[192.0.2.300]":         "1 (helo-bad)",
		"[2001:db8::1]":         "1 (helo-bad)",
		"[IPv6:192.0.2.1]":      "1 (helo-bad)",
		"bad..name.test":        "1 (helo-bad)",
		"-bad.test":             "1 (helo-bad)",
		"sp ace.test":           "1 (helo-bad)",
		"example.org":           "2 (helo-ours)",
		"MAIL.example.net.":     "2 (helo-ours)",
		"sub.example.org":       "0",
	} {
		if got := HeloScore(helo, ours).String(); got != want {
			t.Errorf("%q: %s, want %s", helo, got, want)
		}
	}
}

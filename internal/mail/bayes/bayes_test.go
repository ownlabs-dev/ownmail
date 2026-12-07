package bayes

import (
	"slices"
	"strings"
	"testing"
)

func TestTokens(t *testing.T) {
	msg := "From: Winner <prize@lottery.example>\r\nSubject: Free money\r\nContent-Type: text/html\r\n\r\n" +
		"<p>FREE money 12345678 at <a href=\"x\">https://claim.lottery.example/x</a> ok</p>\r\n"
	got := Tokens(strings.NewReader(msg))
	has := func(prefix, word string) bool { return slices.Contains(got, hash(prefix+word)) }
	for _, w := range [][2]string{{"h:", "free"}, {"h:", "money"}, {"d:", "lottery.example"}, {"", "free"}, {"u:", "claim.lottery.example"}} {
		if !has(w[0], w[1]) {
			t.Errorf("missing %q%q", w[0], w[1])
		}
	}
	// Short words, long numbers and HTML are not tokens; nothing twice.
	for _, w := range [][2]string{{"", "ok"}, {"", "12345678"}, {"", "href"}} {
		if has(w[0], w[1]) {
			t.Errorf("has %q%q", w[0], w[1])
		}
	}
	seen := map[uint64]bool{}
	for _, tok := range got {
		if seen[tok] {
			t.Fatal("token twice")
		}
		seen[tok] = true
	}
}

func TestProbability(t *testing.T) {
	spam, ham, unknown := uint64(1), uint64(2), uint64(3)
	counts := map[uint64]Counts{spam: {Spam: 90, Ham: 1}, ham: {Spam: 1, Ham: 90}}
	if p := Probability([]uint64{spam}, counts, 100, 100); p < 0.9 {
		t.Errorf("spam token: %v", p)
	}
	if p := Probability([]uint64{ham}, counts, 100, 100); p > 0.1 {
		t.Errorf("ham token: %v", p)
	}
	if p := Probability([]uint64{spam, ham}, counts, 100, 100); p < 0.3 || p > 0.7 {
		t.Errorf("both: %v, want unsure", p)
	}
	if p := Probability([]uint64{unknown}, counts, 100, 100); p != 0.5 {
		t.Errorf("unknown: %v", p)
	}
	if p := Probability([]uint64{spam}, counts, 0, 100); p != 0.5 {
		t.Errorf("untrained: %v", p)
	}
}

func TestPoints(t *testing.T) {
	for _, c := range []struct {
		p    float64
		want float64
	}{{0.999, 5}, {0.95, 2.5}, {0.5, 0}, {0.05, -1.5}, {0.001, -3}} {
		if got, _ := Points(c.p, 5); got != c.want {
			t.Errorf("%v: %v, want %v", c.p, got, c.want)
		}
	}
}

func TestTrained(t *testing.T) {
	if Trained(MinTrained-1, 100) || !Trained(MinTrained, MinTrained) {
		t.Fatal("trained")
	}
}

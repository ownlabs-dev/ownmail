// Package bayes is the spam filter that learns: it turns a message into
// tokens, and judges a message by how often its tokens were seen in mail
// people moved into Junk (spam) and out of it (ham).
//
// Tokens are 64-bit hashes of words, never the words: what is stored says
// nothing readable about anyone's mail. The judgement combines the
// tokens' probabilities the way SpamBayes does (Gary Robinson's
// per-token estimate, Fisher's chi-square combination), which stays
// unsure instead of guessing when the tokens disagree.
package bayes

import (
	"hash/fnv"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/ownlabs-dev/ownmail/internal/mail/msgtext"
)

// Bounds of what is read of a message.
const (
	maxScan   = 4 << 20   // bytes of the message read
	maxBody   = 256 << 10 // bytes of its text looked at
	maxTokens = 1500      // distinct tokens kept
	minRunes  = 3
	maxRunes  = 24
)

// Tokens returns the distinct tokens of the message in r: the words of the
// header fields people see (subject, addresses), the domains of those
// addresses, and the words of the text. Header words and domains are kept
// apart from text words ("free" in a subject is not "free" in the text).
func Tokens(r io.Reader) []uint64 {
	x := msgtext.Extract(io.LimitReader(r, maxScan), maxBody)
	seen := map[uint64]bool{}
	var out []uint64
	add := func(prefix, word string) {
		if len(out) >= maxTokens {
			return
		}
		h := hash(prefix + word)
		if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	for _, m := range domainRe.FindAllStringSubmatch(strings.ToLower(x.Head), -1) {
		add("d:", m[1])
	}
	for _, w := range words(x.Head) {
		add("h:", w)
	}
	for _, m := range urlRe.FindAllStringSubmatch(strings.ToLower(x.Body), -1) {
		add("u:", m[1])
	}
	for _, w := range words(x.Body) {
		add("", w)
	}
	return out
}

var (
	domainRe = regexp.MustCompile(`@([a-z0-9][a-z0-9.-]*\.[a-z]{2,})`)
	urlRe    = regexp.MustCompile(`https?://([a-z0-9][a-z0-9.-]*\.[a-z]{2,})`)
)

// words splits s into lowercase words of minRunes to maxRunes letters or
// digits, leaving out long numbers (dates, amounts, ids), which say
// nothing about the kind of mail.
func words(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		n := len([]rune(w))
		if n < minRunes || n > maxRunes {
			continue
		}
		if n > 4 && strings.IndexFunc(w, func(r rune) bool { return !unicode.IsDigit(r) }) < 0 {
			continue
		}
		out = append(out, w)
	}
	return out
}

func hash(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

// Counts are how many spam and ham messages a token was seen in.
type Counts struct{ Spam, Ham int64 }

// MinTrained is how many spam and how many ham messages a model must have
// learned before its judgement counts.
const MinTrained = 30

// Trained tells whether a model that learned spam and ham messages judges.
func Trained(spam, ham int64) bool { return spam >= MinTrained && ham >= MinTrained }

// Constants of the judgement (SpamBayes' defaults).
const (
	unknownStrength = 0.45 // how much a token's few sightings are doubted
	unknownProb     = 0.5  // what a token never seen says
	minDistance     = 0.1  // tokens nearer to 0.5 are left out
	maxDiscrim      = 150  // at most this many tokens decide
)

// Probability judges tokens with the counts of a model that learned nspam
// spam and nham ham messages: near 1 spam, near 0 ham, 0.5 unsure. Tokens
// without counts are left out.
func Probability(tokens []uint64, counts map[uint64]Counts, nspam, nham int64) float64 {
	if nspam <= 0 || nham <= 0 {
		return 0.5
	}
	var probs []float64
	for _, t := range tokens {
		c, ok := counts[t]
		if !ok || c.Spam+c.Ham <= 0 {
			continue
		}
		spamRatio := float64(min(c.Spam, nspam)) / float64(nspam)
		hamRatio := float64(min(c.Ham, nham)) / float64(nham)
		p := spamRatio / (spamRatio + hamRatio)
		n := float64(c.Spam + c.Ham)
		f := (unknownStrength*unknownProb + n*p) / (unknownStrength + n)
		if math.Abs(f-0.5) >= minDistance {
			probs = append(probs, f)
		}
	}
	if len(probs) == 0 {
		return 0.5
	}
	slices.SortFunc(probs, func(a, b float64) int {
		da, db := math.Abs(a-0.5), math.Abs(b-0.5)
		switch {
		case da > db:
			return -1
		case da < db:
			return 1
		}
		return 0
	})
	if len(probs) > maxDiscrim {
		probs = probs[:maxDiscrim]
	}
	var lnS, lnH float64
	for _, f := range probs {
		f = min(max(f, 1e-6), 1-1e-6)
		lnS += math.Log(1 - f)
		lnH += math.Log(f)
	}
	n := len(probs)
	s := 1 - chi2Q(-2*lnS, 2*n)
	h := 1 - chi2Q(-2*lnH, 2*n)
	return (s - h + 1) / 2
}

// chi2Q is the probability that a chi-square value of v (even) degrees of
// freedom is at least x2.
func chi2Q(x2 float64, v int) float64 {
	m := x2 / 2
	sum := math.Exp(-m)
	term := sum
	for i := 1; i < v/2; i++ {
		term *= m / float64(i)
		sum += term
	}
	return min(sum, 1)
}

// Points are what a judgement adds to the content score, with its reason,
// as parts of the Junk threshold: certain spam reaches it on its own,
// likely spam half of it; likely ham takes 30% of it off, certain ham 60%;
// nothing when unsure.
func Points(p, threshold float64) (float64, string) {
	switch {
	case p >= 0.99:
		return threshold, "learned-spam"
	case p >= 0.9:
		return threshold * 0.5, "learned-likely-spam"
	case p <= 0.01:
		return -threshold * 0.6, "learned-ham"
	case p <= 0.1:
		return -threshold * 0.3, "learned-likely-ham"
	}
	return 0, ""
}

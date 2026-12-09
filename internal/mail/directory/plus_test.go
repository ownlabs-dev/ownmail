package directory

import (
	"slices"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
)

// Tagged addresses (#178): "name+tag@" goes where "name@" goes when the
// whole address is neither a mailbox nor an alias, before the catch-all;
// for aliases and groups too. Exact addresses win.
func TestResolvePlusAddressing(t *testing.T) {
	cfg := testConfig()
	cfg.Mailboxes = append(cfg.Mailboxes,
		config.Mailbox{StorageID: mailtest.ID('4'), Address: "first+exact@a.test", PasswordHash: mailtest.Hash})
	cfg.Aliases = append(cfg.Aliases,
		config.Alias{Address: "only+alias@b.test", Targets: []string{"first@a.test"}},
		config.Alias{Address: "tagged@a.test", Targets: []string{"second+from-alias@a.test"}})
	d := New(cfg)
	cases := []struct {
		addr string
		out  Outcome
		to   []string
	}{
		{"first+news@a.test", Deliver, []string{"first@a.test"}},
		{"first+a+b@a.test", Deliver, []string{"first@a.test"}},         // first separator
		{"first+@a.test", Deliver, []string{"first@a.test"}},            // empty tag
		{"first+exact@a.test", Deliver, []string{"first+exact@a.test"}}, // exact wins
		{"team+x@a.test", Deliver, []string{"first@a.test", "second@a.test"}},
		{"tagged@a.test", Deliver, []string{"second@a.test"}}, // alias target with a tag
		{"only+news@b.test", Deliver, []string{"only@b.test"}},
		{"only+alias@b.test", Deliver, []string{"first@a.test"}}, // exact alias wins
		{"nobody+news@b.test", Deliver, []string{"only@b.test"}}, // catch-all
		{"out+x@b.test", ForwardOnly, nil},
		{"nobody+news@a.test", Unknown, nil},
		{"+news@a.test", Unknown, nil},
		{"first+news@other.test", Unknown, nil},
	}
	for _, c := range cases {
		r, out := d.Resolve(c.addr)
		if out != c.out || !slices.Equal(ids(r), c.to) {
			t.Errorf("%s: %v %v, want %v %v", c.addr, out, ids(r), c.out, c.to)
		}
	}
	if g, ok := d.Group("team+x@a.test"); !ok || g.Address != "team@a.test" {
		t.Errorf("group of a tagged address: %v %v", g, ok)
	}
}

// A domain that turned tagged addresses off resolves only exact addresses
// and its catch-all.
func TestResolvePlusAddressingOff(t *testing.T) {
	cfg := testConfig()
	for i := range cfg.Domains {
		cfg.Domains[i].NoPlusAddressing = true
	}
	d := New(cfg)
	for addr, want := range map[string]Outcome{"first+news@a.test": Unknown, "team+x@a.test": Unknown, "first@a.test": Deliver} {
		if _, out := d.Resolve(addr); out != want {
			t.Errorf("%s: %v, want %v", addr, out, want)
		}
	}
	if r, _ := d.Resolve("only+news@b.test"); !slices.Equal(ids(r), []string{"only@b.test"}) {
		t.Errorf("catch-all: %v", ids(r))
	}
	if _, ok := d.Group("team+x@a.test"); ok {
		t.Error("group found for a tagged address")
	}
	first, _ := d.Mailbox("first@a.test")
	if d.MaySendAs(first, "first+news@a.test") {
		t.Error("may send from a tagged address with tags off")
	}
}

// A mailbox may send from its own addresses and aliases with a tag, and
// nothing else gets through by adding one.
func TestMaySendAsPlus(t *testing.T) {
	d := New(testConfig())
	first, _ := d.Mailbox("first@a.test")
	only, _ := d.Mailbox("only@b.test")
	for addr, want := range map[string]bool{
		"first+news@a.test": true,
		"team+x@a.test":     true, // an alias that delivers to first
		"second+x@a.test":   false,
		"nobody+x@b.test":   false, // catch-all
		"first+x@b.test":    false,
		"first+news@x.test": false,
	} {
		if got := d.MaySendAs(first, addr); got != want {
			t.Errorf("first as %s: %v, want %v", addr, got, want)
		}
	}
	if d.MaySendAs(only, "anything+x@b.test") {
		t.Error("catch-all with a tag")
	}
	if mode, _ := d.SendMode(first, "first+news@a.test"); mode != SendOwn {
		t.Errorf("send mode: %v", mode)
	}
}

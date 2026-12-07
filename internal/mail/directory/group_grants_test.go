package directory

import (
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// A grant to a group reaches its personal members of the organisation,
// also through a group inside it, never a shared mailbox, an outside
// address, another organisation or a catch-all; a member with its own
// grant gets the wider rights of both. Groups of other organisations and
// grants on personal mailboxes are ignored.
func TestGroupGrants(t *testing.T) {
	d := New(&config.Config{
		Hostname: "mail.example.com",
		Domains: []config.Domain{
			{Name: "example.com", Organisation: "org-acme"},
			{Name: "example.de", Organisation: "org-acme"},
			{Name: "other.example"},
		},
		Mailboxes: []config.Mailbox{
			{StorageID: sid('a'), Address: "anna@example.com", PasswordHash: h},
			{StorageID: sid('b'), Address: "ben@example.de", PasswordHash: h},
			{StorageID: sid('c'), Address: "carl@other.example", PasswordHash: h},
			{StorageID: sid('e'), Address: "eva@example.com", PasswordHash: h},
			{StorageID: sid('f'), Address: "fritz@example.com", PasswordHash: h},
			{StorageID: sid('s'), Address: "support@example.com", Kind: config.KindShared},
			{StorageID: sid('d'), Address: "team@example.com", Kind: config.KindShared,
				Grants: []config.Grant{{StorageID: sid('a'), Rights: []string{config.RightSendAs}}},
				GroupGrants: []config.GroupGrant{
					{Group: "staff@example.com", Rights: []string{config.RightRead}},
					{Group: "board@example.com", Rights: []string{config.RightWrite}},
					{Group: "foreign@other.example", Rights: []string{config.RightRead}},
					{Group: "nobody@example.com", Rights: []string{config.RightRead}},
				}},
			{StorageID: sid('g'), Address: "gina@example.com", PasswordHash: h,
				GroupGrants: []config.GroupGrant{{Group: "staff@example.com", Rights: []string{config.RightRead}}}},
		},
		Aliases: []config.Alias{
			{Address: "staff@example.com", Targets: []string{"anna@example.com", "sales@example.com", "support@example.com", "carl@other.example", "x@outside.example"}},
			{Address: "sales@example.com", Targets: []string{"ben@example.de", "staff@example.com"}},
			{Address: "board@example.com", Targets: []string{"eva@example.com"}},
			{Address: "foreign@other.example", Targets: []string{"carl@other.example"}},
			{Address: "*@example.com", Targets: []string{"fritz@example.com"}},
		},
	})
	team := sid('d')
	for who, want := range map[byte]config.Rights{
		'a': config.Read | config.SendAs, // own grant and the group's add up
		'b': config.Read,                 // through sales@ inside staff@
		'e': config.Read | config.Write,  // write brings read
		'c': 0,                           // another organisation
		'f': 0,                           // only the catch-all
		's': 0,                           // a shared mailbox in the group
	} {
		if got := d.Rights(team, sid(who)); got != want {
			t.Errorf("%c: %v, want %v", who, got, want)
		}
	}
	if a := d.Access(sid('a')); len(a) != 1 || a[0].Rights != config.Read|config.SendAs {
		t.Errorf("anna's access: %+v", a)
	}
	if g := d.Grantees(team); len(g) != 3 || g[0].Mailbox.Address != "anna@example.com" || g[1].Mailbox.Address != "ben@example.de" {
		t.Errorf("grantees: %+v", g)
	}
	if r := d.Rights(sid('g'), sid('a')); r != 0 {
		t.Errorf("a personal mailbox's group grant counted: %v", r)
	}
	ig := strings.Join(d.Ignored(), "\n")
	for _, want := range []string{"foreign@other.example ignored: the group belongs to another organisation",
		"nobody@example.com ignored: there is no such group", "gina@example.com: grant to the group staff@example.com ignored"} {
		if !strings.Contains(ig, want) {
			t.Errorf("ignored lacks %q:\n%s", want, ig)
		}
	}
}

func TestCheckGroupGrants(t *testing.T) {
	shared := config.Mailbox{StorageID: sid('d'), Address: "team@example.com", Kind: config.KindShared}
	ok := []config.GroupGrant{{Group: "staff@example.com", Rights: []string{config.RightRead}}}
	if err := config.CheckGroupGrants(shared, ok); err != nil {
		t.Fatal(err)
	}
	personal := config.Mailbox{StorageID: sid('a'), Address: "anna@example.com", PasswordHash: h}
	for name, tc := range map[string]struct {
		m config.Mailbox
		g []config.GroupGrant
	}{
		"personal":  {personal, ok},
		"twice":     {shared, append(ok, ok[0])},
		"no rights": {shared, []config.GroupGrant{{Group: "staff@example.com", Rights: []string{"fly"}}}},
		"catch-all": {shared, []config.GroupGrant{{Group: "*@example.com", Rights: []string{config.RightRead}}}},
	} {
		if err := config.CheckGroupGrants(tc.m, tc.g); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

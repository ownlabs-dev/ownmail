package directory

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// Shared mailboxes, delegation and distribution groups (G3). The rules are
// checked here again on every load, whatever the panel pushed and whatever
// mailboxes set for themselves: a grant only counts when the mailbox it
// names exists, is personal and belongs to the same organisation as the
// mailbox it is on (config.GrantProblem). Grants that do not fit are
// ignored and listed by Ignored, so the service can log them.

// Access is a mailbox someone has rights on through a grant.
type Access struct {
	Mailbox *config.Mailbox
	Rights  config.Rights
}

// Grantee is a mailbox that has rights on another one.
type Grantee struct {
	Mailbox *config.Mailbox
	Rights  config.Rights
}

type grantKey struct{ owner, grantee string }

// buildGrants fills the grant tables of d from its configuration.
func (d *Directory) buildGrants() {
	d.rights = map[grantKey]config.Rights{}
	d.access = map[string][]Access{}
	d.grantees = map[string][]Grantee{}
	orgs := map[string]string{}
	for name := range d.domains {
		orgs[name], _ = d.Organisation(name)
	}
	for _, m := range d.byStorage {
		for _, g := range m.Grants {
			r, err := config.ParseRights(g.Rights)
			problem := config.GrantProblem(*m, g, d.byStorage, orgs)
			if err != nil {
				problem = err.Error()
			}
			if g.StorageID == m.StorageID {
				problem = "a mailbox cannot be given rights on itself"
			}
			if problem != "" {
				d.ignored = append(d.ignored, fmt.Sprintf("mailbox %s: grant to %s ignored: %s", m.Address, g.StorageID, problem))
				continue
			}
			k := grantKey{m.StorageID, g.StorageID}
			if _, dup := d.rights[k]; dup {
				d.ignored = append(d.ignored, fmt.Sprintf("mailbox %s: second grant to %s ignored", m.Address, g.StorageID))
				continue
			}
			d.rights[k] = r
			grantee := d.byStorage[g.StorageID]
			d.access[g.StorageID] = append(d.access[g.StorageID], Access{Mailbox: m, Rights: r})
			d.grantees[m.StorageID] = append(d.grantees[m.StorageID], Grantee{Mailbox: grantee, Rights: r})
		}
	}
	for _, m := range d.byStorage {
		for _, g := range m.GroupGrants {
			d.addGroupGrant(m, g, orgs)
		}
	}
	for _, l := range d.access {
		slices.SortFunc(l, func(a, b Access) int { return strings.Compare(a.Mailbox.Address, b.Mailbox.Address) })
	}
	for _, l := range d.grantees {
		slices.SortFunc(l, func(a, b Grantee) int { return strings.Compare(a.Mailbox.Address, b.Mailbox.Address) })
	}
	slices.Sort(d.ignored)
}

// addGroupGrant gives every member of g's group rights on m: the personal
// mailboxes of m's organisation the group delivers to, also through
// groups inside it. A member that has rights already (its own grant or
// another group's) gets the wider of both: the rights add up.
func (d *Directory) addGroupGrant(m *config.Mailbox, g config.GroupGrant, orgs map[string]string) {
	r, err := config.ParseRights(g.Rights)
	_, od, _ := config.SplitAddress(m.Address)
	_, gd, _ := config.SplitAddress(g.Group)
	problem := ""
	switch {
	case err != nil:
		problem = err.Error()
	case !m.NoSignIn():
		problem = "only shared mailboxes and resources give access to groups"
	case d.aliases[g.Group] == nil:
		problem = "there is no such group"
	case orgs[od] == "" || orgs[od] != orgs[gd]:
		problem = "the group belongs to another organisation"
	}
	if problem != "" {
		d.ignored = append(d.ignored, fmt.Sprintf("mailbox %s: grant to the group %s ignored: %s", m.Address, g.Group, problem))
		return
	}
	for _, member := range d.groupMembers(g.Group) {
		_, md, _ := config.SplitAddress(member.Address)
		if member.StorageID == m.StorageID || member.NoSignIn() || orgs[md] != orgs[od] {
			continue
		}
		d.addRights(m, member, r)
	}
}

// addRights adds r to what grantee may do with owner.
func (d *Directory) addRights(owner, grantee *config.Mailbox, r config.Rights) {
	k := grantKey{owner.StorageID, grantee.StorageID}
	if have, ok := d.rights[k]; ok {
		r |= have
		d.rights[k] = r
		for i := range d.access[grantee.StorageID] {
			if a := &d.access[grantee.StorageID][i]; a.Mailbox.StorageID == owner.StorageID {
				a.Rights = r
			}
		}
		for i := range d.grantees[owner.StorageID] {
			if a := &d.grantees[owner.StorageID][i]; a.Mailbox.StorageID == grantee.StorageID {
				a.Rights = r
			}
		}
		return
	}
	d.rights[k] = r
	d.access[grantee.StorageID] = append(d.access[grantee.StorageID], Access{Mailbox: owner, Rights: r})
	d.grantees[owner.StorageID] = append(d.grantees[owner.StorageID], Grantee{Mailbox: grantee, Rights: r})
}

// groupMembers returns the mailboxes the group address delivers to,
// through groups inside it as deep as mail goes (MaxAliasDepth). Unlike
// delivery, a catch-all never counts: access goes only to the members
// named.
func (d *Directory) groupMembers(group string) []*config.Mailbox {
	var out []*config.Mailbox
	seen := map[string]bool{}
	var walk func(addr string, depth int)
	walk = func(addr string, depth int) {
		addr = Normalize(addr)
		if seen[addr] {
			return
		}
		seen[addr] = true
		if m, ok := d.mailboxes[addr]; ok {
			out = append(out, m)
			return
		}
		next, ok := d.aliases[addr]
		if !ok || depth >= MaxAliasDepth {
			return
		}
		for _, t := range next {
			walk(t, depth+1)
		}
	}
	walk(group, 0)
	return out
}

// GroupMembers returns the mailboxes a grant to the group address reaches
// (see groupMembers), for showing them.
func (d *Directory) GroupMembers(group string) []*config.Mailbox {
	return d.groupMembers(Normalize(group))
}

// Ignored lists the grants of the configuration that do not count, one line
// each, without secrets.
func (d *Directory) Ignored() []string { return d.ignored }

// Rights returns what the mailbox grantee may do with the mailbox owner (both
// storage ids): every right on itself (unless it is shared: nobody signs in
// to it), else what a grant gives, else nothing.
func (d *Directory) Rights(owner, grantee string) config.Rights {
	if owner == grantee {
		if m, ok := d.byStorage[owner]; ok && !m.NoSignIn() {
			return config.AllRights
		}
		return 0
	}
	return d.rights[grantKey{owner, grantee}]
}

// Access lists the mailboxes grantee (a storage id) has rights on, sorted by
// address.
func (d *Directory) Access(grantee string) []Access { return d.access[grantee] }

// Grantees lists the mailboxes that have rights on owner (a storage id),
// sorted by address.
func (d *Directory) Grantees(owner string) []Grantee { return d.grantees[owner] }

// SendMode says how a mailbox may use an address as its sender.
type SendMode int

const (
	// SendDenied: not at all.
	SendDenied SendMode = iota
	// SendOwn: its own address or one of its aliases (MaySendAs).
	SendOwn
	// SendAsGrant: the address (or an alias) of a mailbox it may send as.
	SendAsGrant
	// SendOnBehalfGrant: the address of a mailbox it may send on behalf of;
	// From only with a Sender header of its own.
	SendOnBehalfGrant
)

// SendMode tells how mailbox m may send as addr (normalized) and for which
// mailbox: its own address and aliases (m itself), the address of a mailbox
// it has the send-as right on or an alias that delivers to that mailbox
// alone, or exactly the address of a mailbox it has the send-on-behalf
// right on.
func (d *Directory) SendMode(m *config.Mailbox, addr string) (SendMode, *config.Mailbox) {
	// A tagged address ("bob+news@") counts as the address without the
	// tag (recipient).
	addr = d.recipient(addr)
	if d.MaySendAs(m, addr) {
		return SendOwn, m
	}
	var owners []*config.Mailbox
	if o, ok := d.mailboxes[addr]; ok {
		owners = []*config.Mailbox{o}
	} else if local, _, ok := config.SplitAddress(addr); ok && local != "*" {
		if targets, ok := d.aliases[addr]; ok {
			r, _ := d.expand(targets)
			// Only an alias of that one mailbox: send-as on one member
			// does not cover a group.
			if len(r.Mailboxes) == 1 && len(r.External) == 0 {
				owners = r.Mailboxes
			}
		}
	}
	var behalf *config.Mailbox
	for _, o := range owners {
		r := d.Rights(o.StorageID, m.StorageID)
		if r.Has(config.SendAs) {
			return SendAsGrant, o
		}
		if r.Has(config.SendOnBehalf) && o.Address == addr && behalf == nil {
			behalf = o
		}
	}
	if behalf != nil {
		return SendOnBehalfGrant, behalf
	}
	return SendDenied, nil
}

// Group returns the alias mail to addr (normalized) reaches by its
// address, if there is one: the alias with that address, or for a tagged
// address ("team+x@") the alias without the tag, so its sender policy and
// moderators hold for every tag. Compare g.Address where only the exact
// address counts.
func (d *Directory) Group(addr string) (*config.Alias, bool) {
	a, ok := d.groups[d.recipient(addr)]
	return a, ok
}

// Moderators returns the moderators of group g that count: personal
// mailboxes of the group's organisation. None means the group is not
// moderated: what its sender policy refuses is refused.
func (d *Directory) Moderators(g *config.Alias) []*config.Mailbox {
	_, gd, _ := config.SplitAddress(g.Address)
	org, _ := d.Organisation(gd)
	var out []*config.Mailbox
	for _, a := range g.Moderators {
		m, ok := d.mailboxes[Normalize(a)]
		if !ok || m.NoSignIn() || slices.Contains(out, m) {
			continue
		}
		_, md, _ := config.SplitAddress(m.Address)
		if o, _ := d.Organisation(md); o == "" || o != org {
			continue
		}
		out = append(out, m)
	}
	return out
}

// Moderates returns the addresses of the groups mailbox m (a storage id)
// moderates, sorted.
func (d *Directory) Moderates(storageID string) []string {
	var out []string
	for addr, g := range d.groups {
		for _, m := range d.Moderators(g) {
			if m.StorageID == storageID {
				out = append(out, addr)
				break
			}
		}
	}
	slices.Sort(out)
	return out
}

// GroupAllows tells whether sender (a normalized address, "" for the null
// sender) may write to the alias g under its sender policy. boxes are the
// mailboxes the sender is known to act as (the signed-in mailbox and the one
// it sends for); they count as members when the group delivers to them.
// The organisation is that of the sender address's domain, which must be
// one of ours. Whether the sender really is who it claims is up to the
// caller (a sign-in at submission, an aligned SPF or DKIM pass on port 25).
func (d *Directory) GroupAllows(g *config.Alias, sender string, boxes ...*config.Mailbox) bool {
	switch g.SenderPolicy {
	case "", config.SenderAnyone:
		return true
	case config.SenderChosen:
		// Chosen senders, also outside the organisation: the address, its
		// domain, or a mailbox the sender acts as.
		if config.SenderListed(g.Senders, sender) {
			return true
		}
		for _, b := range boxes {
			if b != nil && config.SenderListed(g.Senders, b.Address) {
				return true
			}
		}
		return false
	case config.SenderMembers:
		// An outside address the group delivers to is a member too.
		if slices.Contains(g.Targets, sender) {
			return true
		}
	}
	_, gd, _ := config.SplitAddress(g.Address)
	groupOrg, ok := d.Organisation(gd)
	if !ok {
		return false
	}
	_, sd, ok := config.SplitAddress(sender)
	if !ok {
		return false
	}
	senderOrg, ok := d.Organisation(sd)
	if !ok || senderOrg != groupOrg {
		return false
	}
	if g.SenderPolicy == config.SenderOrganisation {
		return true
	}
	// Members: the sender address is a target, or a mailbox it acts as (or
	// that owns the address) receives the group's mail.
	if slices.Contains(g.Targets, sender) {
		return true
	}
	r, _ := d.expand(g.Targets)
	for _, m := range r.Mailboxes {
		if d.MaySendAs(m, sender) {
			return true
		}
		for _, b := range boxes {
			if b != nil && b.StorageID == m.StorageID {
				return true
			}
		}
	}
	return false
}

// MayShareCollection tells whether a calendar or address book of the
// mailbox owner may be shared with the mailbox receiver (both storage
// ids), checked again on every request (G4b): both exist, are personal,
// are not the same and belong to the same organisation.
func (d *Directory) MayShareCollection(owner, receiver string) bool {
	if owner == receiver {
		return false
	}
	o, ok := d.byStorage[owner]
	r, ok2 := d.byStorage[receiver]
	if !ok || !ok2 || o.NoSignIn() || r.NoSignIn() {
		return false
	}
	oo, ok := d.OrganisationOf(owner)
	ro, ok2 := d.OrganisationOf(receiver)
	return ok && ok2 && oo == ro
}

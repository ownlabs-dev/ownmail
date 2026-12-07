package control

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// Shared mailboxes, delegation and distribution groups (G3 in
// docs/Groupware.md).
//
// Who may do what (the checks are all here):
//   - Making a mailbox shared or personal, keeping copies of sent mail, and
//     giving or taking access to a shared mailbox: whoever may change the
//     mailbox (its domain's owner, admins; needMailWrite on a visible
//     mailbox).
//   - Access is only ever given to personal mailboxes of the same
//     organisation (config.Domain.Organisation; a domain without one is its
//     own). Admins cannot cross that line either. A mailbox outside the
//     organisation answers like one that does not exist.
//   - A personal mailbox is shared by the person themselves, from the
//     self-service area (recorded from the mail service's events). The
//     domain owner and admins see those grants and may take them away
//     (people who left), but not give them.
//   - Distribution groups are aliases with a sender policy: whoever may
//     change the alias.

// MailboxGrant is a mailbox that has access to the mailbox shown.
type MailboxGrant struct {
	MailboxID   string   `json:"mailbox_id"`
	Address     string   `json:"address"`
	DisplayName string   `json:"display_name"`
	Rights      []string `json:"rights"`
	// Active is false when the grant does not count (the two mailboxes are
	// no longer in the same organisation).
	Active bool `json:"active"`
}

// MailboxGroupGrant is a distribution group whose members have access to
// the mailbox shown: every personal mailbox of the organisation it
// delivers to, also through groups inside it, as its members change.
type MailboxGroupGrant struct {
	GroupID string   `json:"group_id"`
	Address string   `json:"address"`
	Rights  []string `json:"rights"`
	// Active is false when the grant does not count (the group is no
	// longer in the mailbox's organisation).
	Active bool `json:"active"`
}

// MailboxAccess is a mailbox the mailbox shown has access to.
type MailboxAccess struct {
	MailboxID string   `json:"mailbox_id"`
	Address   string   `json:"address"`
	Kind      string   `json:"kind"`
	Rights    []string `json:"rights"`
	Active    bool     `json:"active"`
}

// AliasGroup are the distribution group settings of an alias.
type AliasGroup struct {
	// SenderPolicy is config.SenderAnyone ("" too), SenderOrganisation,
	// SenderMembers or SenderChosen.
	SenderPolicy      string
	HideFromDirectory bool
	// Senders are the addresses and domains that may write under
	// SenderChosen; kept only with that policy.
	Senders []string
	// Moderators are personal mailboxes of the organisation (addresses)
	// that let through, or discard, mail the policy refuses (#154); kept
	// only with a policy that refuses someone.
	Moderators []string
}

// mailboxKind normalizes a kind; "" is personal.
func mailboxKind(k string) (string, error) {
	switch v := strings.ToLower(strings.TrimSpace(k)); v {
	case "", config.KindPersonal:
		return config.KindPersonal, nil
	case config.KindShared, config.KindResource:
		return v, nil
	}
	return "", coded(Invalid, "mailbox_kind", "a mailbox is personal, shared or a room or equipment")
}

// senderPolicy normalizes a sender policy; "" is anyone.
func senderPolicy(p string) (string, error) {
	switch v := strings.ToLower(strings.TrimSpace(p)); v {
	case "", config.SenderAnyone:
		return config.SenderAnyone, nil
	case config.SenderOrganisation, config.SenderMembers, config.SenderChosen:
		return v, nil
	}
	return "", coded(Invalid, "who_may_write", "who may write to the address is anyone, the organisation, the members or chosen senders")
}

// grantRights checks and normalizes the rights of a grant.
func grantRights(names []string) ([]string, error) {
	clean := make([]string, 0, len(names))
	for _, n := range names {
		n = strings.ToLower(strings.TrimSpace(n))
		if n != "" && !contains(clean, n) {
			clean = append(clean, n)
		}
	}
	r, err := config.ParseRights(clean)
	if err != nil {
		return nil, coded(Invalid, "rights_needed", "choose what the mailbox may do: read, write, manage, send-as, send-on-behalf")
	}
	return r.Names(), nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// organisations maps every mail domain to its organisation as the mail
// service sees it.
func (s *Service) organisations(ctx context.Context) (map[string]string, error) {
	domains, err := s.store.MailDomains(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	out := make(map[string]string, len(domains))
	for _, d := range domains {
		out[d.Domain] = d.OrganisationID
		if d.OrganisationID == "" {
			out[d.Domain] = config.StandaloneOrganisation(d.Domain)
		}
	}
	return out, nil
}

// addSharing fills the grants of the views: who has access to each
// mailbox, and what each has access to.
func (s *Service) addSharing(ctx context.Context, views []Mailbox) ([]Mailbox, error) {
	grants, err := s.store.MailboxGrants(ctx, "", "")
	if err != nil {
		return nil, storeError(err)
	}
	orgs, err := s.organisations(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]int, len(views))
	for i := range views {
		byID[views[i].ID] = i
	}
	for _, g := range grants {
		active := orgs[g.MailboxDomain] != "" && orgs[g.MailboxDomain] == orgs[g.GranteeDomain]
		if i, ok := byID[g.MailboxID]; ok {
			views[i].SharedWith = append(views[i].SharedWith, MailboxGrant{
				MailboxID: g.GranteeID, Address: g.GranteeAddress, DisplayName: g.GranteeName, Rights: g.Rights, Active: active,
			})
		}
		if i, ok := byID[g.GranteeID]; ok {
			views[i].AccessTo = append(views[i].AccessTo, MailboxAccess{
				MailboxID: g.MailboxID, Address: g.MailboxAddress, Kind: g.MailboxKind, Rights: g.Rights, Active: active,
			})
		}
	}
	groupGrants, err := s.store.MailboxGroupGrants(ctx, "")
	if err != nil {
		return nil, storeError(err)
	}
	for _, g := range groupGrants {
		if i, ok := byID[g.MailboxID]; ok {
			md := views[i].Domain
			views[i].SharedWithGroups = append(views[i].SharedWithGroups, MailboxGroupGrant{
				GroupID: g.AliasID, Address: g.Group, Rights: g.Rights, Active: orgs[md] != "" && orgs[md] == orgs[g.GroupDomain],
			})
		}
	}
	if err := s.addBookers(ctx, views); err != nil {
		return nil, err
	}
	s.offerMailboxExclusion(ctx, views)
	return views, nil
}

// mailboxWithSharing is one mailbox's view with its grants.
func (s *Service) mailboxWithSharing(ctx context.Context, m store.Mailbox, usage map[string]config.MailboxStatus) (Mailbox, error) {
	v, err := s.addSharing(ctx, []Mailbox{mailboxView(m, usage)})
	if err != nil {
		return Mailbox{}, err
	}
	return v[0], nil
}

// SetMailboxKind makes a mailbox shared, personal or a resource (a room
// or equipment). A personal mailbox made shared or a resource loses its
// password and app passwords (mail programs and the self-service area are
// signed out) and the access it had to other mailboxes; one made personal
// needs a password. A resource made something else loses its booking
// policy; one is made a resource only once the mail service knows the
// kind, with the policy of a room until it is set.
func (s *Service) SetMailboxKind(ctx context.Context, a Actor, id string, kind, password string) (view Mailbox, _ error) {
	m, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return Mailbox{}, err
	}
	if err := needMailWrite(a); err != nil {
		return Mailbox{}, err
	}
	if password != "" {
		if err := needPerson(a, "giving a mailbox a password"); err != nil {
			return Mailbox{}, err
		}
	}
	k, err := mailboxKind(kind)
	if err != nil {
		return Mailbox{}, err
	}
	if k == m.Kind {
		return s.mailboxWithSharing(ctx, m, nil)
	}
	addr := m.LocalPart + "@" + m.Domain
	switch k {
	case config.KindShared, config.KindResource:
		if password != "" {
			return Mailbox{}, coded(Invalid, "shared_has_no_password", "nobody signs in to a shared mailbox or a room or equipment, so it has no password")
		}
		booking := ""
		if k == config.KindResource {
			if err := s.needResourceKind(ctx); err != nil {
				return Mailbox{}, err
			}
			booking = storedBooking{Type: config.ResourceRoom}.encode()
		}
		detail := "now shared"
		if k == config.KindResource {
			detail = "now a room or equipment"
		}
		if !store.NoSignInKind(m.Kind) {
			// What the mailbox changed itself is recorded first.
			s.catchUpMailEvents(ctx)
			detail += ": its password and app passwords were removed and it was signed out everywhere"
		} else if m.Kind == config.KindResource {
			detail += ": its booking rules were removed"
		}
		if err := s.store.MakeMailboxNoSignIn(ctx, m.ID, k, booking); err != nil {
			return Mailbox{}, storeError(err)
		}
		s.record(ctx, a, "mail.mailbox.kind", addr, detail)
	default:
		if err := validatePassword(password); err != nil {
			return Mailbox{}, err
		}
		hash, err := hashPassword(password)
		if err != nil {
			return Mailbox{}, newError(Internal, err)
		}
		if err := s.store.MakeMailboxPersonal(ctx, m.ID, hash); err != nil {
			return Mailbox{}, storeError(err)
		}
		s.record(ctx, a, "mail.mailbox.kind", addr, "now personal, with a new password")
	}
	next, err := s.store.Mailbox(ctx, m.ID)
	if err != nil {
		return Mailbox{}, storeError(err)
	}
	v, err := s.mailboxWithSharing(ctx, next, nil)
	if err != nil {
		return Mailbox{}, err
	}
	return v, s.mailChanged(ctx, m.Domain)
}

// SetMailboxKeepSentCopy switches whether a shared mailbox keeps a copy of
// the mail sent as or on behalf of it in its Sent folder.
func (s *Service) SetMailboxKeepSentCopy(ctx context.Context, a Actor, id string, on bool) (view Mailbox, _ error) {
	m, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return Mailbox{}, err
	}
	if err := needMailWrite(a); err != nil {
		return Mailbox{}, err
	}
	if m.Kind != config.KindShared {
		return Mailbox{}, coded(Invalid, "sent_copy_shared_only", "only shared mailboxes keep copies of the mail sent for them")
	}
	if m.KeepSentCopy != on {
		if err := s.store.SetMailboxKeepSentCopy(ctx, m.ID, on); err != nil {
			return Mailbox{}, storeError(err)
		}
		detail := "off"
		if on {
			detail = "on"
		}
		s.record(ctx, a, "mail.mailbox.keep-sent-copy", m.LocalPart+"@"+m.Domain, detail)
		m.KeepSentCopy = on
		v, err := s.mailboxWithSharing(ctx, m, nil)
		if err != nil {
			return Mailbox{}, err
		}
		return v, s.mailChanged(ctx, m.Domain)
	}
	return s.mailboxWithSharing(ctx, m, nil)
}

// SetMailboxGrant gives the personal mailbox with address grantee access to
// the shared mailbox id with rights, or changes its rights.
func (s *Service) SetMailboxGrant(ctx context.Context, a Actor, id string, grantee string, rights []string) (view Mailbox, _ error) {
	m, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return Mailbox{}, err
	}
	if err := needMailWrite(a); err != nil {
		return Mailbox{}, err
	}
	// Shared mailboxes and resources (whose Write holders approve
	// bookings) get their grants here.
	if !store.NoSignInKind(m.Kind) {
		return Mailbox{}, coded(Invalid, "share_personal_self", "people share a personal mailbox themselves, in their own settings; make the mailbox shared to give access to it here")
	}
	r, err := grantRights(rights)
	if err != nil {
		return Mailbox{}, err
	}
	if group, ok, err := s.groupFor(ctx, a, m, grantee); err != nil {
		return Mailbox{}, err
	} else if ok {
		return s.setGroupGrant(ctx, a, m, group, r)
	}
	g, err := s.granteeFor(ctx, a, m, grantee)
	if err != nil {
		return Mailbox{}, err
	}
	existed, err := s.store.SetMailboxGrant(ctx, m.ID, g.ID, r, config.MaxGrants)
	if err != nil {
		return Mailbox{}, storeError(err)
	}
	action := "mail.mailbox.grant"
	if existed {
		action = "mail.mailbox.grant-change"
	}
	s.record(ctx, a, action, m.LocalPart+"@"+m.Domain, g.LocalPart+"@"+g.Domain+": "+strings.Join(r, ", "))
	v, err := s.mailboxWithSharing(ctx, m, nil)
	if err != nil {
		return Mailbox{}, err
	}
	return v, s.mailChanged(ctx, m.Domain)
}

// granteeFor finds the personal mailbox address in the organisation of m,
// in a domain the actor manages. Anything else answers the same, so
// nothing outside the organisation or the actor's domains shows.
func (s *Service) granteeFor(ctx context.Context, a Actor, m store.Mailbox, address string) (store.Mailbox, error) {
	addr := strings.ToLower(strings.TrimSpace(address))
	notHere := coded(Invalid, "personal_mailbox_unknown", "there is no personal mailbox {address} in this organisation", "address", strings.TrimSpace(address))
	local, domain, ok := config.SplitAddress(addr)
	if !ok || !config.ValidAddress(addr) {
		return store.Mailbox{}, coded(Invalid, "address_invalid", `"{address}" is not a valid e-mail address`, "address", strings.TrimSpace(address))
	}
	g, err := s.store.MailboxByAddress(ctx, domain, local)
	if errors.Is(err, store.ErrNotFound) {
		return store.Mailbox{}, notHere
	}
	if err != nil {
		return store.Mailbox{}, storeError(err)
	}
	orgs, err := s.organisations(ctx)
	if err != nil {
		return store.Mailbox{}, err
	}
	if orgs[g.Domain] == "" || orgs[g.Domain] != orgs[m.Domain] || !a.seesDomain(g.Domain) {
		return store.Mailbox{}, notHere
	}
	if g.ID == m.ID {
		return store.Mailbox{}, coded(Invalid, "access_to_self", "a mailbox cannot be given access to itself")
	}
	if store.NoSignInKind(g.Kind) {
		return store.Mailbox{}, coded(Invalid, "access_to_shared", "nobody signs in to {address}; give access to the people themselves instead", "address", addr)
	}
	return g, nil
}

// groupFor finds the distribution group with address in the organisation
// of m, in a domain the actor manages; ok false when address is no alias
// there (it may still be a mailbox).
func (s *Service) groupFor(ctx context.Context, a Actor, m store.Mailbox, address string) (store.MailAlias, bool, error) {
	addr := strings.ToLower(strings.TrimSpace(address))
	local, domain, ok := config.SplitAddress(addr)
	if !ok || local == "*" || !a.seesDomain(domain) {
		return store.MailAlias{}, false, nil
	}
	aliases, err := s.store.MailAliases(ctx, domain)
	if err != nil {
		return store.MailAlias{}, false, storeError(err)
	}
	for _, al := range aliases {
		if al.LocalPart != local {
			continue
		}
		orgs, err := s.organisations(ctx)
		if err != nil {
			return store.MailAlias{}, false, err
		}
		if orgs[domain] == "" || orgs[domain] != orgs[m.Domain] {
			return store.MailAlias{}, false, nil
		}
		return al, true, nil
	}
	return store.MailAlias{}, false, nil
}

// setGroupGrant gives the members of group r on the shared mailbox or
// resource m.
func (s *Service) setGroupGrant(ctx context.Context, a Actor, m store.Mailbox, group store.MailAlias, r []string) (Mailbox, error) {
	existed, err := s.store.SetMailboxGroupGrant(ctx, m.ID, group.ID, r, config.MaxGrants)
	if err != nil {
		return Mailbox{}, storeError(err)
	}
	action := "mail.mailbox.grant"
	if existed {
		action = "mail.mailbox.grant-change"
	}
	s.record(ctx, a, action, m.LocalPart+"@"+m.Domain, group.LocalPart+"@"+group.Domain+": "+strings.Join(r, ", "))
	v, err := s.mailboxWithSharing(ctx, m, nil)
	if err != nil {
		return Mailbox{}, err
	}
	return v, s.mailChanged(ctx, m.Domain)
}

// RemoveMailboxGrant takes the access of mailbox granteeID to mailbox id
// away (a shared mailbox, or a personal one its owner shared).
func (s *Service) RemoveMailboxGrant(ctx context.Context, a Actor, id, granteeID string) (view Mailbox, _ error) {
	m, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return Mailbox{}, err
	}
	if err := needMailWrite(a); err != nil {
		return Mailbox{}, err
	}
	grants, err := s.store.MailboxGrants(ctx, m.ID, "")
	if err != nil {
		return Mailbox{}, storeError(err)
	}
	var found *store.MailboxGrant
	for i := range grants {
		if grants[i].GranteeID == granteeID {
			found = &grants[i]
		}
	}
	if found == nil {
		return s.removeGroupGrant(ctx, a, m, granteeID)
	}
	if !store.NoSignInKind(m.Kind) {
		// Recorded first, so a change the person made meanwhile is not
		// pushed back over this one.
		s.catchUpMailEvents(ctx)
	}
	if err := s.store.DeleteMailboxGrant(ctx, m.ID, found.GranteeID); err != nil {
		return Mailbox{}, storeError(err)
	}
	s.record(ctx, a, "mail.mailbox.grant-remove", m.LocalPart+"@"+m.Domain, found.GranteeAddress)
	v, err := s.mailboxWithSharing(ctx, m, nil)
	if err != nil {
		return Mailbox{}, err
	}
	return v, s.mailChanged(ctx, m.Domain)
}

// removeGroupGrant takes the access of the group aliasID to m away.
func (s *Service) removeGroupGrant(ctx context.Context, a Actor, m store.Mailbox, aliasID string) (Mailbox, error) {
	grants, err := s.store.MailboxGroupGrants(ctx, m.ID)
	if err != nil {
		return Mailbox{}, storeError(err)
	}
	i := slices.IndexFunc(grants, func(g store.MailboxGroupGrant) bool { return g.AliasID == aliasID })
	if i < 0 {
		return Mailbox{}, coded(NotFound, "access_not_found", "this mailbox has no such access")
	}
	if err := s.store.DeleteMailboxGroupGrant(ctx, m.ID, aliasID); err != nil {
		return Mailbox{}, storeError(err)
	}
	s.record(ctx, a, "mail.mailbox.grant-remove", m.LocalPart+"@"+m.Domain, grants[i].Group)
	v, err := s.mailboxWithSharing(ctx, m, nil)
	if err != nil {
		return Mailbox{}, err
	}
	return v, s.mailChanged(ctx, m.Domain)
}

// configGroupGrants are the group grants of the configuration, by mailbox
// id.
func configGroupGrants(grants []store.MailboxGroupGrant) map[string][]config.GroupGrant {
	out := map[string][]config.GroupGrant{}
	for _, g := range grants {
		out[g.MailboxID] = append(out[g.MailboxID], config.GroupGrant{Group: g.Group, Rights: g.Rights})
	}
	return out
}

// configGrants are the grants of the configuration, by mailbox id.
func configGrants(grants []store.MailboxGrant) map[string][]config.Grant {
	out := map[string][]config.Grant{}
	for _, g := range grants {
		out[g.MailboxID] = append(out[g.MailboxID], config.Grant{StorageID: g.GranteeStorage, Rights: g.Rights})
	}
	return out
}

// groupDetail describes the group settings of an alias for the activity log.
func groupDetail(policy string, senders []string, hide bool, mods []string) string {
	d := ""
	switch policy {
	case config.SenderOrganisation:
		d = "only the organisation may write to it"
	case config.SenderMembers:
		d = "only its members may write to it"
	case config.SenderChosen:
		d = "only " + strings.Join(senders, ", ") + " may write to it"
		if len(d) > 300 {
			d = d[:297] + "…"
		}
	}
	if len(mods) > 0 && d != "" {
		d += "; others wait for " + strings.Join(mods, ", ")
	}
	if hide {
		if d != "" {
			d += "; "
		}
		d += "hidden from the address book"
	}
	return d
}

package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// Mailbox is what callers see of a mailbox; never its password hash.
type Mailbox struct {
	ID          string    `json:"id"`
	Address     string    `json:"address"`
	Domain      string    `json:"domain"`
	LocalPart   string    `json:"local_part"`
	QuotaBytes  int64     `json:"quota_bytes"`
	SendPerHour int       `json:"send_per_hour"`
	SendPerDay  int       `json:"send_per_day"`
	CreatedAt   time.Time `json:"created_at"`
	// DisplayName is shown as the sender's name; may be empty.
	DisplayName string `json:"display_name"`
	// AppPasswordsOnly: mail programs sign in only with app passwords.
	AppPasswordsOnly bool `json:"app_passwords_only"`
	// Usage is what the mail service reports; nil when it could not be
	// asked (or is not set up).
	Usage *MailboxUsage `json:"usage"`
	// Kind is "personal", "shared" or "resource" (a room or equipment).
	// KeepSentCopy: a shared mailbox keeps a copy of the mail sent for it.
	Kind         string `json:"kind"`
	KeepSentCopy bool   `json:"keep_sent_copy"`
	// Booking is the booking policy of a resource; null for other kinds.
	Booking *ResourceBooking `json:"booking"`
	// SharedWith are the mailboxes that have access to this one; AccessTo
	// those this one has access to.
	SharedWith []MailboxGrant  `json:"shared_with"`
	AccessTo   []MailboxAccess `json:"access_to"`
	// SharedWithGroups are the distribution groups whose members have
	// access to this one (shared mailboxes and resources only).
	SharedWithGroups []MailboxGroupGrant `json:"shared_with_groups"`
	// BackupExcluded: its mail, calendars and contacts are left out of
	// every backup. BackupExclusionOffered: the switch for it is offered
	// (a backup target backs up mail, or the mailbox is left out).
	BackupExcluded         bool `json:"backup_excluded"`
	BackupExclusionOffered bool `json:"backup_exclusion_offered"`
	// MayUseAI: the mailbox may be used from AI programs (on by default).
	// It only works while the mail domain's may_use_ai is on too.
	MayUseAI bool `json:"may_use_ai"`
}

// MailboxUsage is the stored mail and the sending block of a mailbox, as
// reported by the mail service.
type MailboxUsage struct {
	UsedBytes     int64      `json:"used_bytes"`
	Messages      int        `json:"messages"`
	Blocked       bool       `json:"blocked"`
	BlockedReason string     `json:"blocked_reason"`
	BlockedAt     *time.Time `json:"blocked_at"`
	// OutOfOffice: an out-of-office reply is on now (not its text).
	OutOfOffice bool `json:"out_of_office"`
	// TwoFactor: the mailbox signs in to the mailbox area with a code from
	// an authenticator app as well (mail programs need none).
	TwoFactor bool `json:"two_factor"`
	// NearlyFull: the mailbox stores at least config.NearlyFullPercent of
	// its quota (never without a quota).
	NearlyFull bool `json:"nearly_full"`
}

// MailboxInput is a mailbox to create. Nil limits mean the defaults. A
// shared mailbox (Kind) has no password.
type MailboxInput struct {
	LocalPart    string
	Kind         string
	KeepSentCopy bool
	Password     string
	DisplayName  string
	QuotaBytes   *int64
	SendPerHour  *int
	SendPerDay   *int
}

// MailboxLimits changes a mailbox's quota and send limits; nil fields stay.
type MailboxLimits struct {
	QuotaBytes  *int64
	SendPerHour *int
	SendPerDay  *int
}

// MailAlias is what callers see of an alias.
type MailAlias struct {
	ID        string    `json:"id"`
	Address   string    `json:"address"`
	Domain    string    `json:"domain"`
	LocalPart string    `json:"local_part"`
	CatchAll  bool      `json:"catch_all"`
	Targets   []string  `json:"targets"`
	CreatedAt time.Time `json:"created_at"`
	// SenderPolicy says who may write to the address: "anyone",
	// "organisation", "members" or "chosen" (Senders, addresses and
	// domains). HideFromDirectory leaves it out of the organisation's
	// address book.
	SenderPolicy      string   `json:"sender_policy"`
	Senders           []string `json:"senders"`
	HideFromDirectory bool     `json:"hide_from_directory"`
	// Moderators decide on mail the policy refuses instead of it being
	// refused; the sender is not told.
	Moderators []string `json:"moderators"`
}

func mailboxView(m store.Mailbox, usage map[string]config.MailboxStatus) Mailbox {
	v := Mailbox{
		ID: m.ID, Address: m.LocalPart + "@" + m.Domain, Domain: m.Domain, LocalPart: m.LocalPart,
		QuotaBytes: m.QuotaBytes, SendPerHour: m.SendPerHour, SendPerDay: m.SendPerDay, CreatedAt: m.CreatedAt,
		DisplayName: m.DisplayName, AppPasswordsOnly: m.AppPasswordsOnly,
		Kind: m.Kind, KeepSentCopy: m.KeepSentCopy, SharedWith: []MailboxGrant{}, AccessTo: []MailboxAccess{}, SharedWithGroups: []MailboxGroupGrant{},
		BackupExcluded: m.BackupExcluded, MayUseAI: !m.NoMCP, Booking: bookingView(m),
	}
	if v.Kind == "" {
		v.Kind = config.KindPersonal
	}
	if usage != nil {
		u := MailboxUsage{}
		if st, ok := usage[m.StorageID]; ok {
			u = MailboxUsage{UsedBytes: st.UsedBytes, Messages: st.Messages, Blocked: st.Blocked, BlockedReason: st.BlockedReason, OutOfOffice: st.OutOfOffice, TwoFactor: st.TwoFactor,
				NearlyFull: config.NearlyFull(st.UsedBytes, m.QuotaBytes)}
			if !st.BlockedAt.IsZero() {
				t := st.BlockedAt
				u.BlockedAt = &t
			}
		}
		v.Usage = &u
	}
	return v
}

func aliasView(a store.MailAlias) MailAlias {
	return MailAlias{
		ID: a.ID, Address: a.LocalPart + "@" + a.Domain, Domain: a.Domain, LocalPart: a.LocalPart, CatchAll: a.LocalPart == "*",
		Targets: slices.Clone(a.Targets), CreatedAt: a.CreatedAt,
		SenderPolicy: a.SenderPolicy, Senders: append([]string{}, a.Senders...), HideFromDirectory: a.HideFromDirectory,
		Moderators: append([]string{}, a.Moderators...),
	}
}

// mailUsage asks the mail service for the usage of every mailbox, by
// storage id; nil if it cannot be asked quickly.
func (s *Service) mailUsage(ctx context.Context) map[string]config.MailboxStatus {
	if s.mail == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, mailStatusTimeout)
	defer cancel()
	st, err := s.mail.Status(ctx)
	if err != nil {
		return nil
	}
	out := make(map[string]config.MailboxStatus, len(st.Mailboxes))
	for _, m := range st.Mailboxes {
		out[m.StorageID] = m
	}
	return out
}

// visibleMailbox returns a mailbox the actor may see; others answer
// NotFound like missing ones.
func (s *Service) visibleMailbox(ctx context.Context, a Actor, mailboxID string) (store.Mailbox, error) {
	if err := needMailRead(a); err != nil {
		return store.Mailbox{}, err
	}
	id := mailboxID
	m, err := s.store.Mailbox(ctx, id)
	if err != nil {
		return store.Mailbox{}, storeError(err)
	}
	if !a.seesDomain(m.Domain) {
		return store.Mailbox{}, coded(NotFound, "mailbox_not_found", "mailbox not found")
	}
	return m, nil
}

// mailDomainActive tells whether changes to the domain's mailboxes and
// aliases must be pushed; those of inactive domains are not in the
// configuration.
func (s *Service) mailDomainActive(ctx context.Context, domain string) bool {
	d, err := s.store.MailDomain(ctx, domain)
	return err != nil || d.Active // when in doubt, push
}

// mailChanged pushes after a change of a mailbox or alias of domain.
func (s *Service) mailChanged(ctx context.Context, domain string) error {
	if !s.mailDomainActive(ctx, domain) {
		return nil
	}
	return s.mailSaved(ctx)
}

// ---- mailboxes ----

// Mailboxes lists the mailboxes of a mail domain in the order they were
// created ("" domain: of every domain the actor may see).
func (s *Service) Mailboxes(ctx context.Context, a Actor, domain string) ([]Mailbox, error) {
	if err := needMailRead(a); err != nil {
		return nil, err
	}
	d := ""
	if strings.TrimSpace(domain) != "" {
		md, err := s.visibleMailDomain(ctx, a, domain)
		if err != nil {
			return nil, err
		}
		d = md.Domain
	}
	list, err := s.store.Mailboxes(ctx, d)
	if err != nil {
		return nil, storeError(err)
	}
	usage := s.mailUsage(ctx)
	out := []Mailbox{}
	for _, m := range list {
		if a.seesDomain(m.Domain) {
			out = append(out, mailboxView(m, usage))
		}
	}
	return s.addSharing(ctx, out)
}

// MailboxOf returns one mailbox.
func (s *Service) MailboxOf(ctx context.Context, a Actor, id string) (view Mailbox, _ error) {
	m, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return Mailbox{}, err
	}
	return s.mailboxWithSharing(ctx, m, s.mailUsage(ctx))
}

// newStorageID is 128 random bits in hex.
func newStorageID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// checkLimits applies a change of limits to cur: anything within bounds
// (quota 0: no limit).
func checkLimits(a Actor, cur store.Mailbox, quota *int64, perHour, perDay *int) (store.Mailbox, error) {
	next := cur
	if quota != nil {
		q := *quota
		switch {
		case q == 0 && a.Admin:
		case q < minQuotaBytes || q > maxQuotaBytes:
			return cur, coded(Invalid, "quota_range", "the quota must be between 1 MiB and 1 TiB")
		case !a.Admin && (cur.QuotaBytes != 0 && q > cur.QuotaBytes):
			return cur, coded(Forbidden, "quota_raise", "only admins can raise the quota (now {bytes} bytes)", "bytes", strconv.FormatInt(cur.QuotaBytes, 10))
		}
		next.QuotaBytes = q
	}
	if perHour != nil {
		switch v := *perHour; {
		case v < 1 || v > maxSendPerHour:
			return cur, coded(Invalid, "send_per_hour_range", "the messages per hour must be between 1 and {max}", "max", strconv.Itoa(maxSendPerHour))
		case !a.Admin && v > cur.SendPerHour:
			return cur, coded(Forbidden, "send_per_hour_raise", "only admins can raise the messages per hour (now {count})", "count", strconv.Itoa(cur.SendPerHour))
		}
		next.SendPerHour = *perHour
	}
	if perDay != nil {
		switch v := *perDay; {
		case v < 1 || v > maxSendPerDay:
			return cur, coded(Invalid, "send_per_day_range", "the messages per day must be between 1 and {max}", "max", strconv.Itoa(maxSendPerDay))
		case !a.Admin && v > cur.SendPerDay:
			return cur, coded(Forbidden, "send_per_day_raise", "only admins can raise the messages per day (now {count})", "count", strconv.Itoa(cur.SendPerDay))
		}
		next.SendPerDay = *perDay
	}
	return next, nil
}

func limitsDetail(m store.Mailbox) string {
	q := "no quota"
	if m.QuotaBytes > 0 {
		q = fmt.Sprintf("quota %d MiB", m.QuotaBytes>>20)
	}
	return fmt.Sprintf("%s, %d messages per hour, %d per day", q, m.SendPerHour, m.SendPerDay)
}

// localPart normalizes the local part of a mailbox or (with catchAll) an
// alias.
func localPart(v string, catchAll bool) (string, error) {
	l := strings.ToLower(strings.TrimSpace(v))
	if l == "*" {
		if catchAll {
			return l, nil
		}
		return "", coded(Invalid, "catch_all_alias_only", "* stands for every address (the catch-all) and is only possible for an alias")
	}
	if !config.ValidLocalPart(l) {
		return "", coded(Invalid, "local_part_invalid", `"{name}" is not a valid name for an address: use letters, digits and . - _ + (no spaces, at most 64 characters)`, "name", strings.TrimSpace(v))
	}
	return l, nil
}

// CreateMailbox adds a mailbox to a mail domain the actor may change. A
// password for it (personal mailboxes) is only taken from a person signed
// in with a password, never from an access token.
func (s *Service) CreateMailbox(ctx context.Context, a Actor, domain string, in MailboxInput) (view Mailbox, _ error) {
	if _, err := s.visibleMailDomain(ctx, a, domain); err != nil {
		return Mailbox{}, err
	}
	if in.Password != "" {
		if err := needPerson(a, "giving a mailbox a password"); err != nil {
			return Mailbox{}, err
		}
	}
	return s.createMailbox(ctx, a, domain, in)
}

// CreateMailboxWithRandomPassword is CreateMailbox for callers that must
// not choose or see a password (AI programs with an access token): a
// personal mailbox gets a random password that is never shown, so nobody
// can sign in until an administrator sets one. in.Password must be empty.
func (s *Service) CreateMailboxWithRandomPassword(ctx context.Context, a Actor, domain string, in MailboxInput) (Mailbox, error) {
	if in.Password != "" {
		return Mailbox{}, coded(Invalid, "password_made_here", "the password is made here; leave it empty")
	}
	if k, err := mailboxKind(in.Kind); err == nil && !store.NoSignInKind(k) {
		in.Password = NewPassword()
	}
	return s.createMailbox(ctx, a, domain, in)
}

func (s *Service) createMailbox(ctx context.Context, a Actor, domain string, in MailboxInput) (view Mailbox, _ error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return Mailbox{}, err
	}
	if err := needMailWrite(a); err != nil {
		return Mailbox{}, err
	}
	l, err := localPart(in.LocalPart, false)
	if err != nil {
		return Mailbox{}, err
	}
	kind, err := mailboxKind(in.Kind)
	if err != nil {
		return Mailbox{}, err
	}
	shared := store.NoSignInKind(kind)
	switch {
	case shared && in.Password != "":
		return Mailbox{}, coded(Invalid, "shared_no_password", "a shared mailbox or a room or equipment has no password: people use it with their own mailbox")
	case kind != config.KindShared && in.KeepSentCopy:
		return Mailbox{}, coded(Invalid, "sent_copy_shared_only", "only shared mailboxes keep copies of the mail sent for them")
	case !shared:
		if err := validatePassword(in.Password); err != nil {
			return Mailbox{}, err
		}
	}
	dn, err := displayName(in.DisplayName)
	if err != nil {
		return Mailbox{}, err
	}
	m, err := checkLimits(a, store.Mailbox{
		QuotaBytes: DefaultQuotaBytes, SendPerHour: config.DefaultSendPerHour, SendPerDay: config.DefaultSendPerDay,
	}, in.QuotaBytes, in.SendPerHour, in.SendPerDay)
	if err != nil {
		return Mailbox{}, err
	}
	if !shared {
		if m.PasswordHash, err = hashPassword(in.Password); err != nil {
			return Mailbox{}, newError(Internal, err)
		}
	}
	m.StorageID, m.Domain, m.LocalPart, m.DisplayName = newStorageID(), md.Domain, l, dn
	m.Kind, m.KeepSentCopy = kind, in.KeepSentCopy
	if kind == config.KindResource {
		if err := s.needResourceKind(ctx); err != nil {
			return Mailbox{}, err
		}
		m.Booking = storedBooking{Type: config.ResourceRoom}.encode()
	}
	saved, err := s.store.CreateMailbox(ctx, m, 0)
	if err != nil {
		return Mailbox{}, storeError(err)
	}
	detail := limitsDetail(saved)
	switch kind {
	case config.KindShared:
		detail = "shared; " + detail
	case config.KindResource:
		detail = "a room or equipment; " + detail
	}
	s.record(ctx, a, "mail.mailbox.create", l+"@"+md.Domain, detail)
	views := []Mailbox{mailboxView(saved, nil)}
	s.offerMailboxExclusion(ctx, views)
	return views[0], s.mailChanged(ctx, md.Domain)
}

// SetMailboxPassword replaces a mailbox's password. Mail clients signed in
// with the old one have to sign in again.
func (s *Service) SetMailboxPassword(ctx context.Context, a Actor, id string, password string) error {
	m, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return err
	}
	if err := needMailWrite(a); err != nil {
		return err
	}
	if err := needPerson(a, "setting a mailbox's password"); err != nil {
		return err
	}
	if store.NoSignInKind(m.Kind) {
		return coded(Invalid, "shared_no_password_personal", "a shared mailbox or a room or equipment has no password; make it personal to give it one")
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return newError(Internal, err)
	}
	// What the mailbox changed itself is recorded first, so the push below
	// includes it and the reset takes effect at once (catchUpMailEvents).
	s.catchUpMailEvents(ctx)
	if err := s.store.SetMailboxPassword(ctx, m.ID, hash); err != nil {
		return storeError(err)
	}
	s.record(ctx, a, "mail.mailbox.password", m.LocalPart+"@"+m.Domain, "")
	return s.mailChanged(ctx, m.Domain)
}

// SetMailboxLimits changes a mailbox's quota and send limits.
func (s *Service) SetMailboxLimits(ctx context.Context, a Actor, id string, in MailboxLimits) (view Mailbox, _ error) {
	m, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return Mailbox{}, err
	}
	if err := needMailWrite(a); err != nil {
		return Mailbox{}, err
	}
	next, err := checkLimits(a, m, in.QuotaBytes, in.SendPerHour, in.SendPerDay)
	if err != nil {
		return Mailbox{}, err
	}
	if next == m {
		return mailboxView(m, nil), nil
	}
	if err := s.store.SetMailboxLimits(ctx, m.ID, next.QuotaBytes, next.SendPerHour, next.SendPerDay); err != nil {
		return Mailbox{}, storeError(err)
	}
	s.record(ctx, a, "mail.mailbox.limits", m.LocalPart+"@"+m.Domain, limitsDetail(next))
	return mailboxView(next, nil), s.mailChanged(ctx, m.Domain)
}

// DeleteMailbox removes a mailbox; the mail service deletes its stored
// mail (retried later if it cannot be reached now).
func (s *Service) DeleteMailbox(ctx context.Context, a Actor, id string) error {
	m, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return err
	}
	if err := needMailWrite(a); err != nil {
		return err
	}
	if _, err := s.store.DeleteMailbox(ctx, m.ID); err != nil {
		return storeError(err)
	}
	s.record(ctx, a, "mail.mailbox.delete", m.LocalPart+"@"+m.Domain, "")
	return s.mailSaved(ctx)
}

// UnblockMailbox lets a mailbox the mail service blocked send again.
func (s *Service) UnblockMailbox(ctx context.Context, a Actor, id string) error {
	m, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return err
	}
	if err := needAdmin(a); err != nil {
		return err
	}
	if s.mail == nil {
		return coded(Conflict, "mail_service_down", "the mail service is not running")
	}
	ctx2, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	if err := s.mail.Unblock(ctx2, m.StorageID); err != nil {
		return mailServiceError(err)
	}
	s.record(ctx, a, "mail.mailbox.unblock", m.LocalPart+"@"+m.Domain, "")
	return nil
}

// mailServiceError explains a failed request to the mail service.
func mailServiceError(err error) error {
	var e *config.Error
	if errors.As(err, &e) && e.Status == 404 {
		return coded(NotFound, "mailbox_not_synced", "the mail server does not know this mailbox yet").wrap(err)
	}
	return coded(Unavailable, "mail_service_problem", "the mail server could not be reached or reported a problem; try again later").wrap(err)
}

// ---- aliases ----

// visibleAlias returns an alias the actor may see.
func (s *Service) visibleAlias(ctx context.Context, a Actor, aliasID string) (store.MailAlias, error) {
	if err := needMailRead(a); err != nil {
		return store.MailAlias{}, err
	}
	id := aliasID
	al, err := s.store.MailAlias(ctx, id)
	if err != nil {
		return store.MailAlias{}, storeError(err)
	}
	if !a.seesDomain(al.Domain) {
		return store.MailAlias{}, coded(NotFound, "alias_not_found", "alias not found")
	}
	return al, nil
}

// aliasTargets normalizes the targets of an alias.
func aliasTargets(in []string) ([]string, error) {
	out := []string{}
	for _, t := range in {
		v := strings.ToLower(strings.TrimSpace(t))
		if v == "" {
			continue
		}
		if !config.ValidAddress(v) {
			return nil, coded(Invalid, "address_invalid", `"{address}" is not a valid e-mail address`, "address", strings.TrimSpace(t))
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, coded(Invalid, "alias_target_needed", "enter at least one address the alias delivers to")
	}
	if len(out) > config.MaxTargets {
		return nil, coded(Invalid, "alias_targets_max", "an alias can deliver to at most {max} addresses", "max", strconv.Itoa(config.MaxTargets))
	}
	return out, nil
}

// MailAliases lists the aliases of a mail domain ("" domain: of every
// domain the actor may see), sorted by domain and local part.
func (s *Service) MailAliases(ctx context.Context, a Actor, domain string) ([]MailAlias, error) {
	if err := needMailRead(a); err != nil {
		return nil, err
	}
	d := ""
	if strings.TrimSpace(domain) != "" {
		md, err := s.visibleMailDomain(ctx, a, domain)
		if err != nil {
			return nil, err
		}
		d = md.Domain
	}
	list, err := s.store.MailAliases(ctx, d)
	if err != nil {
		return nil, storeError(err)
	}
	out := []MailAlias{}
	for _, al := range list {
		if a.seesDomain(al.Domain) {
			out = append(out, aliasView(al))
		}
	}
	return out, nil
}

// MailAliasOf returns one alias.
func (s *Service) MailAliasOf(ctx context.Context, a Actor, id string) (MailAlias, error) {
	al, err := s.visibleAlias(ctx, a, id)
	if err != nil {
		return MailAlias{}, err
	}
	return aliasView(al), nil
}

// CreateMailAlias adds an alias ("*" local part: the catch-all) to a mail
// domain the actor may change.
//
// group sets who may write to it and whether it is in the address book
// (distribution groups); without it, anyone may.
func (s *Service) CreateMailAlias(ctx context.Context, a Actor, domain, local string, targets []string, group ...AliasGroup) (MailAlias, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return MailAlias{}, err
	}
	if err := needMailWrite(a); err != nil {
		return MailAlias{}, err
	}
	l, err := localPart(local, true)
	if err != nil {
		return MailAlias{}, err
	}
	t, err := aliasTargets(targets)
	if err != nil {
		return MailAlias{}, err
	}
	if err := s.needInside(ctx, a, t, nil); err != nil {
		return MailAlias{}, err
	}
	g := AliasGroup{}
	if len(group) > 0 {
		g = group[0]
	}
	if g, err = aliasGroupPolicy(l, g); err != nil {
		return MailAlias{}, err
	}
	if err := s.checkModerators(ctx, a, md.Domain, g.Moderators); err != nil {
		return MailAlias{}, err
	}
	saved, err := s.store.CreateMailAlias(ctx, store.MailAlias{Domain: md.Domain, LocalPart: l, Targets: t,
		SenderPolicy: g.SenderPolicy, HideFromDirectory: g.HideFromDirectory, Senders: g.Senders, Moderators: g.Moderators})
	if err != nil {
		return MailAlias{}, storeError(err)
	}
	detail := aliasDetail(t)
	if gd := groupDetail(g.SenderPolicy, g.Senders, g.HideFromDirectory, g.Moderators); gd != "" {
		detail += "; " + gd
	}
	s.record(ctx, a, "mail.alias.create", l+"@"+md.Domain, detail)
	return aliasView(saved), s.mailChanged(ctx, md.Domain)
}

// UpdateMailAlias replaces an alias's local part and targets, and with
// group its distribution group settings (without, they stay).
func (s *Service) UpdateMailAlias(ctx context.Context, a Actor, id string, local string, targets []string, group ...AliasGroup) (MailAlias, error) {
	cur, err := s.visibleAlias(ctx, a, id)
	if err != nil {
		return MailAlias{}, err
	}
	if err := needMailWrite(a); err != nil {
		return MailAlias{}, err
	}
	l, err := localPart(local, true)
	if err != nil {
		return MailAlias{}, err
	}
	t, err := aliasTargets(targets)
	if err != nil {
		return MailAlias{}, err
	}
	if err := s.needInside(ctx, a, t, cur.Targets); err != nil {
		return MailAlias{}, err
	}
	g := AliasGroup{SenderPolicy: cur.SenderPolicy, HideFromDirectory: cur.HideFromDirectory, Senders: cur.Senders, Moderators: cur.Moderators}
	if len(group) > 0 {
		g = group[0]
	}
	if g, err = aliasGroupPolicy(l, g); err != nil {
		return MailAlias{}, err
	}
	if !slices.Equal(g.Moderators, cur.Moderators) {
		if err := s.checkModerators(ctx, a, cur.Domain, g.Moderators); err != nil {
			return MailAlias{}, err
		}
	}
	saved, err := s.store.UpdateMailAlias(ctx, store.MailAlias{ID: cur.ID, LocalPart: l, Targets: t,
		SenderPolicy: g.SenderPolicy, HideFromDirectory: g.HideFromDirectory, Senders: g.Senders, Moderators: g.Moderators})
	if err != nil {
		return MailAlias{}, storeError(err)
	}
	detail := aliasDetail(t)
	if cur.LocalPart != l {
		detail = "was " + cur.LocalPart + "@" + cur.Domain + "; " + detail
	}
	if gd := groupDetail(g.SenderPolicy, g.Senders, g.HideFromDirectory, g.Moderators); gd != "" {
		detail += "; " + gd
	}
	s.record(ctx, a, "mail.alias.update", l+"@"+cur.Domain, detail)
	return aliasView(saved), s.mailChanged(ctx, cur.Domain)
}

// DeleteMailAlias removes an alias.
func (s *Service) DeleteMailAlias(ctx context.Context, a Actor, id string) error {
	cur, err := s.visibleAlias(ctx, a, id)
	if err != nil {
		return err
	}
	if err := needMailWrite(a); err != nil {
		return err
	}
	if err := s.store.DeleteMailAlias(ctx, cur.ID); err != nil {
		return storeError(err)
	}
	s.record(ctx, a, "mail.alias.delete", cur.LocalPart+"@"+cur.Domain, aliasDetail(cur.Targets))
	return s.mailChanged(ctx, cur.Domain)
}

// aliasGroupPolicy checks the sender policy of an alias with local part l:
// the catch-all takes everyone's mail.
func aliasGroupPolicy(l string, g AliasGroup) (AliasGroup, error) {
	p, err := senderPolicy(g.SenderPolicy)
	if err != nil {
		return g, err
	}
	if l == "*" && p != config.SenderAnyone {
		return g, coded(Invalid, "catch_all_anyone", "the catch-all takes mail from anyone; limit who may write to a named address instead")
	}
	g.SenderPolicy = p
	if p == config.SenderAnyone {
		g.Moderators = nil
	}
	if g.Moderators, err = moderators(g.Moderators); err != nil {
		return g, err
	}
	if p != config.SenderChosen {
		g.Senders = nil
		return g, nil
	}
	if g.Senders, err = chosenSenders(g.Senders); err != nil {
		return g, err
	}
	return g, nil
}

// moderators normalizes the moderators of a group: addresses, each once,
// at most config.MaxModerators.
func moderators(in []string) ([]string, error) {
	out := []string{}
	for _, m := range in {
		m = strings.ToLower(strings.TrimSpace(m))
		if m == "" || slices.Contains(out, m) {
			continue
		}
		if !config.ValidAddress(m) {
			return nil, coded(Invalid, "moderator_invalid", `"{address}" is not a valid e-mail address`, "address", m)
		}
		out = append(out, m)
	}
	if len(out) > config.MaxModerators {
		return nil, coded(Invalid, "moderators_max", "a group has at most {max} moderators", "max", strconv.Itoa(config.MaxModerators))
	}
	return out, nil
}

// checkModerators makes sure every moderator is a personal mailbox of the
// organisation of domain, in a domain the actor manages; anything else
// answers like an address nobody has.
func (s *Service) checkModerators(ctx context.Context, a Actor, domain string, mods []string) error {
	if len(mods) == 0 {
		return nil
	}
	orgs, err := s.organisations(ctx)
	if err != nil {
		return err
	}
	for _, addr := range mods {
		local, d, _ := config.SplitAddress(addr)
		notHere := coded(Invalid, "moderator_unknown", "there is no personal mailbox {address} in this organisation", "address", addr)
		if !a.seesDomain(d) || orgs[d] == "" || orgs[d] != orgs[domain] {
			return notHere
		}
		m, err := s.store.MailboxByAddress(ctx, d, local)
		if errors.Is(err, store.ErrNotFound) || err == nil && store.NoSignInKind(m.Kind) {
			return notHere
		}
		if err != nil {
			return storeError(err)
		}
	}
	return nil
}

// chosenSenders checks and normalizes the chosen senders of a group:
// addresses or domains, at least one, at most config.MaxSenders. A leading
// "@" ("@example.com") means the domain.
func chosenSenders(in []string) ([]string, error) {
	out := []string{}
	for _, s := range in {
		v := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "@")
		if v == "" {
			continue
		}
		if !config.ValidSender(v) {
			return nil, coded(Invalid, "sender_invalid", `"{sender}" is neither an e-mail address nor a domain`, "sender", strings.TrimSpace(s))
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		return nil, coded(Invalid, "senders_needed", "enter at least one address or domain that may write to the address")
	}
	if len(out) > config.MaxSenders {
		return nil, coded(Invalid, "senders_max", "at most {max} addresses and domains may be chosen", "max", strconv.Itoa(config.MaxSenders))
	}
	return out, nil
}

func aliasDetail(targets []string) string {
	d := "to " + strings.Join(targets, ", ")
	if len(d) > 500 {
		d = d[:497] + "…"
	}
	return d
}

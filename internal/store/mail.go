package store

import (
	"context"
	"errors"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// MailDomain is a domain with e-mail.
type MailDomain struct {
	Domain      string
	Active      bool
	ActivatedAt *time.Time
	CheckedAt   *time.Time
	CheckError  string
	CreatedAt   time.Time
	Mailboxes   int // filled by MailDomains and MailDomain
	Aliases     int
	// OrganisationID is "" when the domain is its own organisation.
	OrganisationID   string
	OrganisationName string
	// NoMCP: no mailbox of the domain may be used from AI programs.
	NoMCP bool
	// ClientHost is the domain's own name for mail programs ("" for
	// none); ClientHostRecord is ClientHostCNAME or ClientHostAddress.
	ClientHost       string
	ClientHostRecord string
	// MTASTSMode: see mailDomainRow.
	MTASTSMode string
	// ArchiveYears and ArchiveHold: see mailDomainRow.
	ArchiveYears int
	ArchiveHold  bool
	// AddSignature: see mailDomainRow.
	AddSignature bool
	// NoPlusAddressing: see mailDomainRow.
	NoPlusAddressing bool
	// Relay: see mailDomainRow. It holds a sealed password.
	Relay string
}

// MTA-STS modes of a domain ("" is MTASTSTesting).
const (
	MTASTSTesting = "testing"
	MTASTSEnforce = "enforce"
)

// How a domain's own name for mail programs points to the server.
const (
	ClientHostCNAME   = "cname"
	ClientHostAddress = "address"
)

// DKIMKey is one DKIM key of a mail domain. PrivateKey is sealed by the
// caller (with panzerschrank); the store never sees the plain key.
type DKIMKey struct {
	Domain     string
	Selector   string
	PrivateKey []byte
	PublicKey  string // base64 DER, for the DNS record
	State      string // DKIMActive, DKIMPending or DKIMRetired
	CreatedAt  time.Time
	// RetiredAt: see dkimKeyRow.
	RetiredAt *time.Time
}

// DKIM key states.
const (
	DKIMActive  = "active"
	DKIMPending = "pending"
	DKIMRetired = "retired"
)

// Mailbox is a mailbox of a mail domain.
type Mailbox struct {
	ID           string
	StorageID    string
	Domain       string
	LocalPart    string
	PasswordHash string
	QuotaBytes   int64
	SendPerHour  int
	SendPerDay   int
	CreatedAt    time.Time
	// DisplayName may be empty. AppPasswordsOnly: mail programs sign in
	// only with app passwords.
	DisplayName      string
	AppPasswordsOnly bool
	// Revision is the highest revision of the mailbox's own changes in the
	// mail service recorded here. Admin*At are when the panel last set the
	// password, the display name or AppPasswordsOnly itself (zero: never).
	Revision                int64
	AdminPasswordAt         time.Time
	AdminDisplayNameAt      time.Time
	AdminAppPasswordsOnlyAt time.Time
	// Kind is "personal", "shared" or "resource" (config.Kind*).
	// KeepSentCopy: shared mailboxes keep a copy of mail sent for them.
	// Booking is a resource's booking policy as JSON (the panel's form,
	// bookers by mailbox id); empty for other kinds.
	Kind         string
	KeepSentCopy bool
	Booking      string
	// AdminGrantsAt is when the panel last changed who has access to the
	// mailbox (zero: never).
	AdminGrantsAt time.Time
	// BackupExcluded: its mail, calendars and contacts are left out of
	// every backup.
	BackupExcluded bool
	// NoMCP: the mailbox may not be used from AI programs.
	NoMCP bool
	// AdminTwoFactorOffAt is when an admin last turned off the mailbox's
	// two-factor sign-in to the mailbox area (zero: never).
	AdminTwoFactorOffAt time.Time
}

// MailAlias delivers mail for LocalPart@Domain to Targets. LocalPart "*" is
// the catch-all.
type MailAlias struct {
	ID        string
	Domain    string
	LocalPart string
	Targets   []string
	CreatedAt time.Time
	// SenderPolicy is "anyone", "organisation", "members" or "chosen";
	// HideFromDirectory leaves it out of the address book. Senders are the
	// addresses and domains that may write to it under "chosen".
	SenderPolicy      string
	HideFromDirectory bool
	Senders           []string
	// Moderators are mailbox addresses that decide on mail the policy
	// refuses.
	Moderators []string
}

var (
	errMailDomainNotFound = notFoundf("mail domain not found")
	errMailboxNotFound    = notFoundf("mailbox not found")
	errAliasNotFound      = notFoundf("alias not found")
)

// byCreation is the order of rows "as they were created": by created_at,
// then by id within a second.
var byCreation = []ablage.Order{ablage.Asc("created_at"), ablage.Asc("id")}

// ---- domains ----

// countBy counts the rows of repo per value of field among values.
func countBy[T any](ctx context.Context, repo *ablage.Repository[T], field string, values []string) (map[string]int, error) {
	rows, err := repo.Aggregate(ctx, ablage.Aggregation{
		Where:   ablage.In(field, values...),
		GroupBy: []string{field},
		Values:  []ablage.Agg{ablage.CountAll("n")},
	})
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, r := range rows {
		k, _ := r[field].(string)
		n, _ := r["n"].(int64)
		out[k] = int(n)
	}
	return out, nil
}

// mailDomainsOf completes rows with counts and organisations, one query
// per relation.
func mailDomainsOf(ctx context.Context, r repos, rows []mailDomainRow) ([]MailDomain, error) {
	domains := make([]string, len(rows))
	var orgIDs []string
	for i, d := range rows {
		domains[i] = d.ID
		if d.OrganisationID != nil {
			orgIDs = append(orgIDs, *d.OrganisationID)
		}
	}
	orgs := map[string]organisationRow{}
	if len(orgIDs) > 0 {
		list, err := r.orgs.GetMany(ctx, unique(orgIDs)...)
		if err != nil {
			return nil, err
		}
		for _, o := range list {
			orgs[o.ID] = o
		}
	}
	mailboxes, err := countBy(ctx, r.mailboxes, "domain", domains)
	if err != nil {
		return nil, err
	}
	aliases, err := countBy(ctx, r.aliases, "domain", domains)
	if err != nil {
		return nil, err
	}
	out := make([]MailDomain, len(rows))
	for i, d := range rows {
		m := MailDomain{Domain: d.ID, Active: d.Active, ActivatedAt: d.ActivatedAt,
			CheckedAt: d.CheckedAt, CheckError: d.CheckError, CreatedAt: d.CreatedAt, Mailboxes: mailboxes[d.ID], Aliases: aliases[d.ID], NoMCP: d.NoMCP,
			ClientHost: d.ClientHost, ClientHostRecord: d.ClientHostRecord, MTASTSMode: d.MTASTSMode,
			ArchiveYears: d.ArchiveYears, ArchiveHold: d.ArchiveHold, AddSignature: d.AddSignature,
			NoPlusAddressing: d.NoPlusAddressing, Relay: d.Relay}
		if o, ok := orgs[deref(d.OrganisationID)]; ok {
			m.OrganisationID, m.OrganisationName = o.ID, o.Name
		}
		out[i] = m
	}
	return out, nil
}

func getMailDomain(ctx context.Context, r repos, domain string) (MailDomain, error) {
	row, err := r.mailDomains.Get(ctx, domain)
	if err != nil {
		return MailDomain{}, missing(err, errMailDomainNotFound)
	}
	list, err := mailDomainsOf(ctx, r, []mailDomainRow{row})
	if err != nil {
		return MailDomain{}, err
	}
	return list[0], nil
}

// MailDomains returns every mail domain, sorted by name.
func (s *Store) MailDomains(ctx context.Context) ([]MailDomain, error) {
	rows, err := s.r.mailDomains.Find(ctx, ablage.Query{})
	if err != nil {
		return nil, err
	}
	return mailDomainsOf(ctx, s.r, rows)
}

// MailDomain returns one mail domain.
func (s *Store) MailDomain(ctx context.Context, domain string) (MailDomain, error) {
	return getMailDomain(ctx, s.r, domain)
}

// dkimKeyRowOf is the row of a key; ActiveDomain is set while it is active.
func dkimKeyRowOf(k DKIMKey) (dkimKeyRow, error) {
	switch k.State {
	case DKIMActive, DKIMPending, DKIMRetired:
	default:
		return dkimKeyRow{}, invalidf("unknown DKIM key state %q", k.State)
	}
	row := dkimKeyRow{Domain: k.Domain, Selector: k.Selector, PrivateKey: k.PrivateKey, PublicKey: k.PublicKey, State: k.State}
	if row.PrivateKey == nil {
		row.PrivateKey = []byte{}
	}
	if k.State == DKIMActive {
		row.ActiveDomain = &row.Domain
	}
	return row, nil
}

// CreateMailDomain stores a new, inactive mail domain with its first DKIM
// key. It refuses a domain that has e-mail already, and more than limit
// mail domains (limit <= 0: no limit).
func (s *Store) CreateMailDomain(ctx context.Context, domain string, key DKIMKey, limit int) (MailDomain, error) {
	key.Domain = domain
	k, err := dkimKeyRowOf(key)
	if err != nil {
		return MailDomain{}, err
	}
	var out MailDomain
	err = s.tx(ctx, func(r repos) error {
		if limit > 0 {
			n, err := r.mailDomains.Count(ctx, ablage.All)
			if err != nil {
				return err
			}
			if n >= int64(limit) {
				return conflictf("at most %d mail domains are possible", limit)
			}
		}
		now := s.now()
		if err := r.mailDomains.Create(ctx, &mailDomainRow{ID: domain, CreatedAt: now}); err != nil {
			return dup(err, conflictf("e-mail is already enabled for %s", domain))
		}
		k.CreatedAt = now
		if err := r.dkimKeys.Create(ctx, &k); err != nil {
			return err
		}
		out, err = getMailDomain(ctx, r, domain)
		return err
	})
	return out, err
}

// RecordMailDomainCheck stores the outcome of looking at a domain's MX
// record. active true activates the domain (for good); false leaves an
// active domain active.
func (s *Store) RecordMailDomainCheck(ctx context.Context, domain string, at time.Time, active bool, problem string) error {
	at = seconds(at)
	if !active {
		return missing(s.r.mailDomains.Patch(ctx, domain, ablage.Row{"checked_at": at, "check_error": problem}), errMailDomainNotFound)
	}
	return s.tx(ctx, func(r repos) error {
		d, err := r.mailDomains.Get(ctx, domain)
		if err != nil {
			return missing(err, errMailDomainNotFound)
		}
		activated := d.ActivatedAt
		if activated == nil {
			activated = &at
		}
		return r.mailDomains.Patch(ctx, domain, ablage.Row{"checked_at": at, "check_error": "", "active": true, "activated_at": activated})
	})
}

// DeleteMailDomain removes a mail domain with its keys, mailboxes and
// aliases. The storage ids of its mailboxes are kept as pending deletes and
// returned.
func (s *Store) DeleteMailDomain(ctx context.Context, domain string) ([]string, error) {
	var ids []string
	err := s.tx(ctx, func(r repos) error {
		list, err := r.mailboxes.Find(ctx, ablage.Query{Where: ablage.Eq("domain", domain), OrderBy: byCreation})
		if err != nil {
			return err
		}
		for _, m := range list {
			ids = append(ids, m.StorageID)
			if err := addPendingDelete(ctx, r, m.StorageID, s.now()); err != nil {
				return err
			}
		}
		return missing(r.mailDomains.Delete(ctx, domain), errMailDomainNotFound)
	})
	return ids, err
}

// DKIMKeys returns the keys of a domain, oldest first.
func (s *Store) DKIMKeys(ctx context.Context, domain string) ([]DKIMKey, error) {
	rows, err := s.r.dkimKeys.Find(ctx, ablage.Query{Where: ablage.Eq("domain", domain), OrderBy: byCreation})
	if err != nil {
		return nil, err
	}
	out := make([]DKIMKey, len(rows))
	for i, k := range rows {
		out[i] = DKIMKey{Domain: k.Domain, Selector: k.Selector, PrivateKey: k.PrivateKey, PublicKey: k.PublicKey, State: k.State,
			CreatedAt: seconds(k.CreatedAt), RetiredAt: secondsPtr(k.RetiredAt)}
	}
	return out, nil
}

// AddPendingDKIMKey stores a new key of a domain that waits for its DNS
// record (DKIMPending). There is at most one such key per domain.
func (s *Store) AddPendingDKIMKey(ctx context.Context, domain string, key DKIMKey) (DKIMKey, error) {
	key.Domain, key.State = domain, DKIMPending
	row, err := dkimKeyRowOf(key)
	if err != nil {
		return DKIMKey{}, err
	}
	err = s.tx(ctx, func(r repos) error {
		if _, err := r.mailDomains.Get(ctx, domain); err != nil {
			return missing(err, notFoundf("e-mail is not enabled for %q", domain))
		}
		n, err := r.dkimKeys.Count(ctx, ablage.And(ablage.Eq("domain", domain), ablage.Eq("state", DKIMPending)))
		if err != nil {
			return err
		}
		if n > 0 {
			return conflictf("a new key of %s waits for its DNS record already", domain)
		}
		row.CreatedAt = s.now()
		return dup(r.dkimKeys.Create(ctx, &row), conflictf("the selector %s of %s is taken", key.Selector, domain))
	})
	if err != nil {
		return DKIMKey{}, err
	}
	key.CreatedAt = row.CreatedAt
	return key, nil
}

// ActivateDKIMKey makes the domain's pending key the one that signs, and
// retires the key that signed so far (at), in one transaction.
func (s *Store) ActivateDKIMKey(ctx context.Context, domain, selector string, at time.Time) error {
	return s.tx(ctx, func(r repos) error {
		rows, err := r.dkimKeys.Find(ctx, ablage.Query{Where: ablage.Eq("domain", domain)})
		if err != nil {
			return err
		}
		var next *dkimKeyRow
		for i := range rows {
			if rows[i].Selector == selector && rows[i].State == DKIMPending {
				next = &rows[i]
			}
		}
		if next == nil {
			return notFoundf("no new key %s of %s waits", selector, domain)
		}
		retired := seconds(at)
		for _, k := range rows {
			if k.State != DKIMActive {
				continue
			}
			if _, err := r.dkimKeys.Update(ctx, k.ID, func(row *dkimKeyRow) error {
				row.State, row.ActiveDomain, row.RetiredAt = DKIMRetired, nil, &retired
				return nil
			}); err != nil {
				return err
			}
		}
		_, err = r.dkimKeys.Update(ctx, next.ID, func(row *dkimKeyRow) error {
			d := row.Domain
			row.State, row.ActiveDomain = DKIMActive, &d
			return nil
		})
		return err
	})
}

// DeletePendingDKIMKey removes the domain's key that waits for its DNS
// record; it reports whether there was one.
func (s *Store) DeletePendingDKIMKey(ctx context.Context, domain string) (bool, error) {
	n, err := s.r.dkimKeys.DeleteWhere(ctx, ablage.And(ablage.Eq("domain", domain), ablage.Eq("state", DKIMPending)))
	return n > 0, err
}

// ---- mailboxes ----

func mailboxesOf(_ context.Context, _ repos, rows []mailboxRow) ([]Mailbox, error) {
	out := make([]Mailbox, len(rows))
	for i, m := range rows {
		out[i] = mailboxOf(m)
	}
	return out, nil
}

func mailboxOf(m mailboxRow) Mailbox {
	return Mailbox{ID: m.ID, StorageID: m.StorageID, Domain: m.Domain, LocalPart: m.LocalPart, PasswordHash: m.PasswordHash,
		QuotaBytes: m.QuotaBytes, SendPerHour: m.SendPerHour, SendPerDay: m.SendPerDay, CreatedAt: seconds(m.CreatedAt),
		DisplayName: m.DisplayName, AppPasswordsOnly: m.AppPasswordsOnly, Revision: m.Revision,
		AdminPasswordAt: m.AdminPasswordAt, AdminDisplayNameAt: m.AdminDisplayNameAt,
		AdminAppPasswordsOnlyAt: m.AdminAppPasswordsOnlyAt, Kind: m.Kind, KeepSentCopy: m.KeepSentCopy,
		AdminGrantsAt: m.AdminGrantsAt, BackupExcluded: m.BackupExcluded, NoMCP: m.NoMCP, Booking: m.Booking,
		AdminTwoFactorOffAt: m.AdminTwoFactorOffAt}
}

func findMailbox(ctx context.Context, r repos, where ablage.Cond) (Mailbox, error) {
	row, err := r.mailboxes.First(ctx, ablage.Query{Where: where})
	if err != nil {
		return Mailbox{}, missing(err, errMailboxNotFound)
	}
	list, err := mailboxesOf(ctx, r, []mailboxRow{row})
	if err != nil {
		return Mailbox{}, err
	}
	return list[0], nil
}

// Mailboxes returns the mailboxes of domain ("": of all domains) in the
// order they were created.
func (s *Store) Mailboxes(ctx context.Context, domain string) ([]Mailbox, error) {
	where := ablage.All
	if domain != "" {
		where = ablage.Eq("domain", domain)
	}
	rows, err := s.r.mailboxes.Find(ctx, ablage.Query{Where: where, OrderBy: byCreation})
	if err != nil {
		return nil, err
	}
	return mailboxesOf(ctx, s.r, rows)
}

// MailboxesByID returns the mailboxes with the given ids that exist, in
// the order they were created.
func (s *Store) MailboxesByID(ctx context.Context, ids ...string) ([]Mailbox, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.r.mailboxes.Find(ctx, ablage.Query{Where: ablage.In("id", unique(ids)...), OrderBy: byCreation})
	if err != nil {
		return nil, err
	}
	return mailboxesOf(ctx, s.r, rows)
}

// Mailbox returns one mailbox.
func (s *Store) Mailbox(ctx context.Context, id string) (Mailbox, error) {
	if id == "" {
		return Mailbox{}, errMailboxNotFound
	}
	return findMailbox(ctx, s.r, ablage.Eq("id", id))
}

// validMailbox checks what the table checked before ablage.
func validMailbox(quota int64, perHour, perDay int) error {
	if quota < 0 || perHour < 0 || perDay < 0 {
		return invalidf("the quota and the send limits cannot be negative")
	}
	return nil
}

// CreateMailbox stores a new mailbox. It refuses a local part that is
// taken by a mailbox or an alias of the domain, and more than limit
// mailboxes (limit <= 0: no limit).
func (s *Store) CreateMailbox(ctx context.Context, m Mailbox, limit int) (Mailbox, error) {
	if err := validMailbox(m.QuotaBytes, m.SendPerHour, m.SendPerDay); err != nil {
		return Mailbox{}, err
	}
	var out Mailbox
	err := s.tx(ctx, func(r repos) error {
		if _, err := r.mailDomains.Get(ctx, m.Domain); err != nil {
			return missing(err, errMailDomainNotFound)
		}
		if err := aliasFree(ctx, r, m.Domain, m.LocalPart, ""); err != nil {
			return err
		}
		if limit > 0 {
			n, err := r.mailboxes.Count(ctx, ablage.All)
			if err != nil {
				return err
			}
			if n >= int64(limit) {
				return conflictf("at most %d mailboxes are possible", limit)
			}
		}
		kind := m.Kind
		if kind == "" {
			kind = "personal"
		}
		row := mailboxRow{StorageID: m.StorageID, Domain: m.Domain, LocalPart: m.LocalPart, PasswordHash: m.PasswordHash,
			QuotaBytes: m.QuotaBytes, SendPerHour: m.SendPerHour, SendPerDay: m.SendPerDay, CreatedAt: s.now(),
			DisplayName: m.DisplayName, Kind: kind, KeepSentCopy: m.KeepSentCopy, Booking: m.Booking}
		if err := r.mailboxes.Create(ctx, &row); err != nil {
			if !errors.Is(err, ablage.ErrDuplicate) {
				return err
			}
			if n, e := r.mailboxes.Count(ctx, ablage.And(ablage.Eq("domain", m.Domain), ablage.Eq("local_part", m.LocalPart))); e == nil && n > 0 {
				return conflictf("the mailbox %s@%s already exists", m.LocalPart, m.Domain)
			}
			return conflictf("the storage id is already used; try again")
		}
		var err error
		out, err = findMailbox(ctx, r, ablage.Eq("id", row.ID))
		return err
	})
	return out, err
}

// SetMailboxPassword replaces a mailbox's password hash (a change by an
// admin: it records AdminPasswordAt).
func (s *Store) SetMailboxPassword(ctx context.Context, id, hash string) error {
	return s.updateMailbox(ctx, id, ablage.Row{"password_hash": hash, "admin_password_at": s.now()})
}

// SetMailboxAccount replaces a mailbox's display name and AppPasswordsOnly;
// nil fields stay as they are. A change by the panel: it records the
// admin time of each field it writes, and only of those.
func (s *Store) SetMailboxAccount(ctx context.Context, id string, displayName *string, appPasswordsOnly *bool) error {
	now := s.now()
	set := ablage.Row{}
	if displayName != nil {
		set["display_name"], set["admin_display_name_at"] = *displayName, now
	}
	if appPasswordsOnly != nil {
		set["app_passwords_only"], set["admin_app_passwords_only_at"] = *appPasswordsOnly, now
	}
	if len(set) == 0 {
		// Nothing to change; the mailbox must exist all the same.
		ok, err := s.r.mailboxes.Exists(ctx, id)
		if err == nil && !ok {
			err = errMailboxNotFound
		}
		return err
	}
	return s.updateMailbox(ctx, id, set)
}

// SetMailboxLimits replaces a mailbox's quota and send limits.
func (s *Store) SetMailboxLimits(ctx context.Context, id string, quota int64, perHour, perDay int) error {
	if err := validMailbox(quota, perHour, perDay); err != nil {
		return err
	}
	return s.updateMailbox(ctx, id, ablage.Row{"quota_bytes": quota, "send_per_hour": perHour, "send_per_day": perDay})
}

// SetMailboxBackupExcluded sets whether a mailbox's mail, calendars and
// contacts are left out of every backup.
func (s *Store) SetMailboxBackupExcluded(ctx context.Context, id string, excluded bool) error {
	return s.updateMailbox(ctx, id, ablage.Row{"backup_excluded": excluded})
}

// SetMailboxNoMCP sets whether a mailbox may not be used from AI programs.
func (s *Store) SetMailboxNoMCP(ctx context.Context, id string, off bool) error {
	return s.updateMailbox(ctx, id, ablage.Row{"no_mcp": off})
}

// SetMailboxTwoFactorOff records that an admin turned off the mailbox's
// two-factor sign-in at at.
func (s *Store) SetMailboxTwoFactorOff(ctx context.Context, id string, at time.Time) error {
	return s.updateMailbox(ctx, id, ablage.Row{"admin_two_factor_off_at": at})
}

// SetMailDomainNoMCP sets whether no mailbox of a domain may be used from
// AI programs.
func (s *Store) SetMailDomainNoMCP(ctx context.Context, domain string, off bool) error {
	if domain == "" {
		return errMailDomainNotFound
	}
	return missing(s.r.mailDomains.Patch(ctx, domain, ablage.Row{"no_mcp": off}), errMailDomainNotFound)
}

// SetMailDomainAddSignature sets whether the mail service adds the
// mailbox's signature to mail sent from the domain to outside addresses.
func (s *Store) SetMailDomainAddSignature(ctx context.Context, domain string, on bool) error {
	if domain == "" {
		return errMailDomainNotFound
	}
	return missing(s.r.mailDomains.Patch(ctx, domain, ablage.Row{"add_signature": on}), errMailDomainNotFound)
}

// SetMailDomainNoPlusAddressing sets whether mail to "name+tag@" of the
// domain is refused instead of taken for "name@".
func (s *Store) SetMailDomainNoPlusAddressing(ctx context.Context, domain string, off bool) error {
	if domain == "" {
		return errMailDomainNotFound
	}
	return missing(s.r.mailDomains.Patch(ctx, domain, ablage.Row{"no_plus_addressing": off}), errMailDomainNotFound)
}

// SetMailDomainRelay sets the domain's own relay ("" for none; see
// mailDomainRow).
func (s *Store) SetMailDomainRelay(ctx context.Context, domain, relay string) error {
	if domain == "" {
		return errMailDomainNotFound
	}
	return missing(s.r.mailDomains.Patch(ctx, domain, ablage.Row{"relay": relay}), errMailDomainNotFound)
}

// SetMailDomainArchive sets how long the domain keeps its archive (0:
// none) and whether it is on hold.
func (s *Store) SetMailDomainArchive(ctx context.Context, domain string, years int, hold bool) error {
	if domain == "" {
		return errMailDomainNotFound
	}
	return missing(s.r.mailDomains.Patch(ctx, domain, ablage.Row{"archive_years": years, "archive_hold": hold}), errMailDomainNotFound)
}

// SetMailDomainMTASTSMode sets the mode of the domain's MTA-STS policy.
func (s *Store) SetMailDomainMTASTSMode(ctx context.Context, domain, mode string) error {
	if domain == "" {
		return errMailDomainNotFound
	}
	if mode == MTASTSTesting {
		mode = ""
	}
	if mode != "" && mode != MTASTSEnforce {
		return invalidf("unknown MTA-STS mode %q", mode)
	}
	return missing(s.r.mailDomains.Patch(ctx, domain, ablage.Row{"mta_sts_mode": mode}), errMailDomainNotFound)
}

// SetMailDomainClientHost sets the domain's own name for mail programs
// and how it points here; host "" removes it.
func (s *Store) SetMailDomainClientHost(ctx context.Context, domain, host, record string) error {
	if domain == "" {
		return errMailDomainNotFound
	}
	if host == "" {
		record = ""
	} else if record != ClientHostCNAME && record != ClientHostAddress {
		return invalidf("unknown kind of record %q", record)
	}
	return missing(s.r.mailDomains.Patch(ctx, domain, ablage.Row{"client_host": host, "client_host_record": record}), errMailDomainNotFound)
}

func (s *Store) updateMailbox(ctx context.Context, id string, set ablage.Row) error {
	return patchMailbox(ctx, s.r, id, set)
}

func patchMailbox(ctx context.Context, r repos, id string, set ablage.Row) error {
	if id == "" {
		return errMailboxNotFound
	}
	return missing(r.mailboxes.Patch(ctx, id, set), errMailboxNotFound)
}

// DeleteMailbox removes a mailbox and keeps its storage id as a pending
// delete, which it returns.
func (s *Store) DeleteMailbox(ctx context.Context, id string) (string, error) {
	var storageID string
	err := s.tx(ctx, func(r repos) error {
		if id == "" {
			return errMailboxNotFound
		}
		m, err := r.mailboxes.Get(ctx, id)
		if err != nil {
			return missing(err, errMailboxNotFound)
		}
		storageID = m.StorageID
		if err := addPendingDelete(ctx, r, storageID, s.now()); err != nil {
			return err
		}
		return r.mailboxes.Delete(ctx, id)
	})
	return storageID, err
}

func addPendingDelete(ctx context.Context, r repos, storageID string, now time.Time) error {
	return ignoreDup(r.pending.Create(ctx, &pendingDeleteRow{ID: storageID, CreatedAt: now}))
}

// PendingMailDeletes returns the storage ids whose data still has to be
// deleted in the mail service, oldest first.
func (s *Store) PendingMailDeletes(ctx context.Context) ([]string, error) {
	rows, err := s.r.pending.Find(ctx, ablage.Query{OrderBy: byCreation})
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rows))
	for i, p := range rows {
		out[i] = p.ID
	}
	return out, nil
}

// DonePendingMailDelete forgets a pending delete the service confirmed.
func (s *Store) DonePendingMailDelete(ctx context.Context, storageID string) error {
	_, err := s.r.pending.DeleteWhere(ctx, ablage.Eq("id", storageID))
	return err
}

// ---- aliases ----

func aliasesOf(_ context.Context, _ repos, rows []mailAliasRow) ([]MailAlias, error) {
	out := make([]MailAlias, len(rows))
	for i, a := range rows {
		out[i] = MailAlias{ID: a.ID, Domain: a.Domain, LocalPart: a.LocalPart, Targets: a.Targets, CreatedAt: a.CreatedAt,
			SenderPolicy: a.SenderPolicy, HideFromDirectory: a.HideFromDirectory, Senders: a.Senders, Moderators: a.Moderators}
		if out[i].Targets == nil {
			out[i].Targets = []string{}
		}
	}
	return out, nil
}

func getAlias(ctx context.Context, r repos, id string) (MailAlias, error) {
	if id == "" {
		return MailAlias{}, errAliasNotFound
	}
	row, err := r.aliases.Get(ctx, id)
	if err != nil {
		return MailAlias{}, missing(err, errAliasNotFound)
	}
	list, err := aliasesOf(ctx, r, []mailAliasRow{row})
	if err != nil {
		return MailAlias{}, err
	}
	return list[0], nil
}

// MailAliases returns the aliases of domain ("": of all domains), sorted by
// domain and local part.
func (s *Store) MailAliases(ctx context.Context, domain string) ([]MailAlias, error) {
	where := ablage.All
	if domain != "" {
		where = ablage.Eq("domain", domain)
	}
	rows, err := s.r.aliases.Find(ctx, ablage.Query{Where: where, OrderBy: []ablage.Order{ablage.Asc("domain"), ablage.Asc("local_part")}})
	if err != nil {
		return nil, err
	}
	return aliasesOf(ctx, s.r, rows)
}

// MailAlias returns one alias.
func (s *Store) MailAlias(ctx context.Context, id string) (MailAlias, error) {
	return getAlias(ctx, s.r, id)
}

// aliasFree refuses a local part that is a mailbox of the domain, or an
// alias other than except.
func aliasFree(ctx context.Context, r repos, domain, local, except string) error {
	n, err := r.aliases.Count(ctx, ablage.And(ablage.Eq("domain", domain), ablage.Eq("local_part", local), ablage.Ne("id", except)))
	if err != nil {
		return err
	}
	if n > 0 {
		return conflictf("%s@%s is already an alias", local, domain)
	}
	return nil
}

func mailboxFree(ctx context.Context, r repos, domain, local string) error {
	n, err := r.mailboxes.Count(ctx, ablage.And(ablage.Eq("domain", domain), ablage.Eq("local_part", local)))
	if err != nil {
		return err
	}
	if n > 0 {
		return conflictf("%s@%s is a mailbox; an address is either a mailbox or an alias", local, domain)
	}
	return nil
}

// senderPolicy checks what the table checked before ablage; "" is "anyone".
func senderPolicy(p string) (string, error) {
	switch p {
	case "":
		return "anyone", nil
	case "anyone", "organisation", "members", "chosen":
		return p, nil
	}
	return "", invalidf("unknown sender policy %q", p)
}

// CreateMailAlias stores a new alias. The local part must be neither a
// mailbox nor an alias of the domain yet.
func (s *Store) CreateMailAlias(ctx context.Context, a MailAlias) (MailAlias, error) {
	policy, err := senderPolicy(a.SenderPolicy)
	if err != nil {
		return MailAlias{}, err
	}
	var out MailAlias
	err = s.tx(ctx, func(r repos) error {
		ok, err := r.mailDomains.Exists(ctx, a.Domain)
		if err != nil {
			return err
		}
		if !ok {
			return errMailDomainNotFound
		}
		if err := mailboxFree(ctx, r, a.Domain, a.LocalPart); err != nil {
			return err
		}
		if err := aliasFree(ctx, r, a.Domain, a.LocalPart, ""); err != nil {
			return err
		}
		row := mailAliasRow{Domain: a.Domain, LocalPart: a.LocalPart, Targets: targetsOf(a.Targets), CreatedAt: s.now(),
			SenderPolicy: policy, HideFromDirectory: a.HideFromDirectory, Senders: targetsOf(a.Senders), Moderators: targetsOf(a.Moderators)}
		if err := r.aliases.Create(ctx, &row); err != nil {
			return err
		}
		out, err = getAlias(ctx, r, row.ID)
		return err
	})
	return out, err
}

// targetsOf keeps nil targets as an empty list, as before ablage (JSON
// "null" was never written).
func targetsOf(t []string) []string {
	if t == nil {
		return []string{}
	}
	return t
}

// UpdateMailAlias replaces the local part, targets, sender policy, chosen
// senders and directory switch of an alias (its domain stays), with the checks of
// CreateMailAlias.
func (s *Store) UpdateMailAlias(ctx context.Context, a MailAlias) (MailAlias, error) {
	policy, err := senderPolicy(a.SenderPolicy)
	if err != nil {
		return MailAlias{}, err
	}
	var out MailAlias
	err = s.tx(ctx, func(r repos) error {
		cur, err := getAlias(ctx, r, a.ID)
		if err != nil {
			return err
		}
		if err := mailboxFree(ctx, r, cur.Domain, a.LocalPart); err != nil {
			return err
		}
		if err := aliasFree(ctx, r, cur.Domain, a.LocalPart, a.ID); err != nil {
			return err
		}
		if err := r.aliases.Patch(ctx, a.ID, ablage.Row{"local_part": a.LocalPart, "targets": targetsOf(a.Targets),
			"sender_policy": policy, "hide_from_directory": a.HideFromDirectory, "senders": targetsOf(a.Senders),
			"moderators": targetsOf(a.Moderators)}); err != nil {
			return err
		}
		out, err = getAlias(ctx, r, a.ID)
		return err
	})
	return out, err
}

// DeleteMailAlias removes an alias.
func (s *Store) DeleteMailAlias(ctx context.Context, id string) error {
	if id == "" {
		return errAliasNotFound
	}
	return missing(s.r.aliases.Delete(ctx, id), errAliasNotFound)
}

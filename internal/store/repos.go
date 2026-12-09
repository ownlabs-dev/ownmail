package store

import (
	"errors"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// The rows as stored. The mail tables keep the field (column) names of
// an earlier version, so an existing installation of it can be imported
// row by row later. Times are whole seconds (see Store.now); a time.Time
// that is not a pointer and is zero means "never".

// adminRow is a person who manages the server. Email is unique, compared
// after lowercasing (the store keeps it lowercased). How the admin signs in
// (password hash, sessions, attempt counters) lives in sesam's auth_* tables
// in the same database; AuthUserID points at the admin's sesam user.
type adminRow struct {
	ID    string
	Email string `db:",unique"`
	// PasswordHash is only kept for admins from before sign-in moved to
	// sesam, until they are moved at the next start (internal/control,
	// moveAdminsToAuth); "" afterwards.
	PasswordHash string
	CreatedAt    time.Time
	// PasswordAt is when the password was last set.
	PasswordAt time.Time
	// AuthUserID is the admin's sesam user (auth_users.id); nil until the
	// admin was moved. While an admin points at it, the sesam user cannot
	// be deleted (restrict): the admin goes first.
	AuthUserID *string `db:",ref=auth_users,unique"`
	// DomainsOnly: the admin manages only the domains in admin_domains;
	// false, the default and what every admin from before had, manages
	// everything.
	DomainsOnly bool
	// NoNotices: the admin turned off the mails about problems
	// (control, notify.go); false, the default, gets them.
	NoNotices bool
	// Language is the language the admin chose in the web interface ("en",
	// "de"), for the mails OwnMail writes to them; "" before they chose
	// one, read as English (internal/lang).
	Language string
}

// adminDomainRow is a domain an admin with DomainsOnly manages. It goes
// with the admin and with the domain.
type adminDomainRow struct {
	ID      string
	AdminID string `db:",ref=admins,cascade"`
	Domain  string `db:",ref=mail_domains,cascade,index"`
}

// sessionRow is a session from before sign-in moved to sesam; only read to
// move them over (signin.go). The id is the hex SHA-256 of the cookie
// value, as in sesam's auth_sessions.
type sessionRow struct {
	ID        string
	AdminID   string `db:",ref=admins,cascade,index"`
	CreatedAt time.Time
	// LastSeenAt is the last request (updated at most once a minute);
	// sessions idle for too long end.
	LastSeenAt time.Time
	ExpiresAt  time.Time
}

// adminTokenRow is an access token of an admin for AI programs and
// scripts (the administration API and its MCP endpoint). Hash is the hex
// SHA-256 of the token, so the database never holds a usable one. Access
// is "read" or "write"; ExpiresAt nil means it never expires.
type adminTokenRow struct {
	ID         string
	AdminID    string `db:",ref=admins,cascade,index"`
	Name       string
	Hash       string `db:",unique"`
	Access     string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	ExpiresAt  *time.Time
	// NoOutsideForwarding: the token may not point forwarding or aliases
	// at addresses outside this server's domains. False, what every token
	// from before has, allows it.
	NoOutsideForwarding bool
}

// activityRow: Seq numbers the entries in the order they were written.
type activityRow struct {
	ID     string
	Seq    int64 `db:",unique"`
	At     time.Time
	Actor  string
	Action string
	Target string
	Detail string
}

// settingRow: the id is the key.
type settingRow struct {
	ID    string
	Value string
}

type organisationRow struct {
	ID        string
	Name      string
	CreatedAt time.Time
	// CreatedBy is the admin who made it; an admin who manages only some
	// domains sees an organisation without domains only when they made it.
	CreatedBy *string `db:",ref=admins,setnull,index"`
}

// mailDomainRow: the id is the domain.
type mailDomainRow struct {
	ID             string
	Active         bool
	ActivatedAt    *time.Time
	CheckedAt      *time.Time
	CheckError     string
	CreatedAt      time.Time
	OrganisationID *string `db:",ref=organisations,setnull,index"`
	// NoMCP: no mailbox of the domain may be used from AI programs;
	// false, the default, allows it.
	NoMCP bool `db:"no_mcp"`
	// ClientHost is the domain's own name for mail programs ("" when it
	// uses the mail host); ClientHostRecord how it points here: "cname"
	// (to the mail host) or "address" (A/AAAA with the server's addresses).
	ClientHost       string `db:"client_host"`
	ClientHostRecord string `db:"client_host_record"`
	// MTASTSMode is the mode of the domain's MTA-STS policy: "" is
	// "testing" (the default), MTASTSEnforce asks senders to refuse
	// delivery without a valid encrypted connection.
	MTASTSMode string `db:"mta_sts_mode"`
	// ArchiveYears: a copy of every message that reaches or leaves a
	// mailbox of the domain is kept this many years (0: no archive);
	// ArchiveHold: nothing is removed from the archive.
	ArchiveYears int  `db:"archive_years"`
	ArchiveHold  bool `db:"archive_hold"`
	// AddSignature: the mail service adds the mailbox's signature to mail
	// sent from the domain to outside addresses.
	AddSignature bool `db:"add_signature"`
	// NoPlusAddressing: mail to "name+tag@" is not taken for "name@";
	// false, the default, takes it.
	NoPlusAddressing bool `db:"no_plus_addressing"`
	// Relay is the domain's own relay for outgoing mail (#179), JSON in the
	// shape of the server-wide one (internal/control relaySettings, with
	// the password sealed); "" sends the domain's mail like any other.
	Relay string `db:"relay"`
}

// dkimKeyRow: ActiveDomain holds the domain while the key is active and is
// nil otherwise; its unique index allows one active key per domain.
type dkimKeyRow struct {
	ID           string
	Domain       string `db:",ref=mail_domains,cascade"`
	Selector     string
	PrivateKey   []byte // sealed by internal/control
	PublicKey    string
	State        string
	CreatedAt    time.Time
	ActiveDomain *string `db:",unique"`
	// RetiredAt is when a key stopped signing because a newer one took
	// over (nil: still in use, or retired before this was recorded).
	RetiredAt *time.Time
}

type mailboxRow struct {
	ID                      string
	StorageID               string `db:",unique"`
	Domain                  string `db:",ref=mail_domains,cascade"`
	LocalPart               string
	PasswordHash            string
	QuotaBytes              int64
	SendPerHour             int
	SendPerDay              int
	CreatedAt               time.Time
	DisplayName             string
	AppPasswordsOnly        bool
	Revision                int64
	AdminPasswordAt         time.Time
	AdminDisplayNameAt      time.Time
	AdminAppPasswordsOnlyAt time.Time
	Kind                    string
	KeepSentCopy            bool
	AdminGrantsAt           time.Time
	// BackupExcluded: the mailbox's mail, calendars and contacts are left
	// out of every backup (kept for backups later).
	BackupExcluded bool
	// NoMCP: the mailbox may not be used from AI programs; false, the
	// default, allows it.
	NoMCP bool `db:"no_mcp"`
	// Booking is the booking policy of a room or equipment as JSON; empty
	// for other kinds.
	Booking string
	// AdminTwoFactorOffAt is when an admin last turned off the mailbox's
	// two-factor sign-in to the mailbox area (zero: never).
	AdminTwoFactorOffAt time.Time
}

type mailAliasRow struct {
	ID                string
	Domain            string `db:",ref=mail_domains,cascade"`
	LocalPart         string
	Targets           []string
	CreatedAt         time.Time
	SenderPolicy      string
	HideFromDirectory bool
	// Senders: who may write under the policy "chosen" (addresses, domains).
	Senders []string
	// Moderators: mailbox addresses that let through what the policy
	// refuses (#154); none: refused.
	Moderators []string
}

// pendingDeleteRow: the id is the storage id.
type pendingDeleteRow struct {
	ID        string
	CreatedAt time.Time
}

type appPasswordRow struct {
	ID          string
	MailboxID   string `db:",ref=mailboxes,cascade,index"`
	Name        string
	MAC         string `db:"mac"`
	CreatedAt   time.Time
	LastUsedAt  *time.Time
	LastUsedNet string
	// SendOnly: a sending key (config.AppPassword.SendOnly).
	SendOnly bool
}

// grantRow: MailboxID != GranteeID, checked in Go.
type grantRow struct {
	ID        string
	MailboxID string `db:",ref=mailboxes,cascade"`
	GranteeID string `db:",ref=mailboxes,cascade,index"`
	Rights    string // names separated by spaces
	CreatedAt time.Time
}

// groupGrantRow gives the members of a distribution group (an alias)
// rights on a shared mailbox or resource (#155); the mail service works
// out the members.
type groupGrantRow struct {
	ID        string
	MailboxID string `db:",ref=mailboxes,cascade"`
	AliasID   string `db:",ref=mail_aliases,cascade,index"`
	Rights    string // names separated by spaces
	CreatedAt time.Time
}

type noForwardingRow struct {
	ID        string
	MailboxID string `db:",unique,ref=mailboxes,cascade"`
}

// backupTargetRow is a place backups go to (or, RestoreOnly, a place
// with backups of another server that are only read). Settings are the
// target's settings without secrets (JSON of target.Config); Credentials
// the secret ones, sealed by internal/control. RepositoryID is the id of
// the backups there when the target was set up. Schedule holds the daily
// times separated by spaces; DueFrom is the scheduler's bookkeeping: times
// at or before it are done (or were before the target existed). Parts are
// what is backed up (nil: everything). RecoveryKey is set only for a
// RestoreOnly target: its own recovery key, sealed.
type backupTargetRow struct {
	ID           string
	Name         string `db:",unique"`
	Kind         string
	Settings     string
	Credentials  []byte
	RepositoryID string
	RestoreOnly  bool
	RecoveryKey  []byte
	Schedule     string
	KeepLast     int
	KeepDaily    int
	KeepWeekly   int
	KeepMonthly  int
	AlertDays    int
	DueFrom      *time.Time
	CheckedAt    *time.Time
	CheckError   string
	CreatedBy    *string `db:",ref=admins,setnull,index"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Parts        *[]string
}

// backupRunRow is one backup run to a target. Trigger is schedule or
// manual, Status succeeded or failed. Error is what people are told about
// a problem, in plain words (the technical text only goes to the server
// log). Skipped counts the files left out, SkippedPaths and SkippedReasons
// name the first few. Parts are the sizes of the parts backed up;
// ExcludedMailboxes how many mailboxes were left out. Removed with its
// target; the newest runs of each target are kept.
type backupRunRow struct {
	ID                string
	TargetID          string `db:",ref=backup_targets,cascade"`
	Trigger           string
	Status            string
	StartedAt         time.Time
	FinishedAt        time.Time
	SnapshotID        string
	Files             int64
	Bytes             int64
	NewBytes          int64
	Uploaded          int64
	Pruned            int
	Error             string
	Skipped           int64
	SkippedPaths      []string
	SkippedReasons    []string
	Parts             []BackupRunPart
	ExcludedMailboxes int
}

// backupKeyRow is the recovery key of this server's backup targets (one
// row, id backupKeyID), sealed by internal/control. Shown is set once an
// admin confirmed that the key is kept safe; until then it is handed out.
type backupKeyRow struct {
	ID        string
	Sealed    []byte
	Shown     bool
	CreatedAt time.Time
}

// noticeRow is a problem the admins were told about by mail (control,
// notify.go). The id names the problem ("certificate", "disk",
// "backup-failed:<target id>", ...); while it lasts the row stays, so the
// next mail is a reminder after a while, and it is deleted once the
// problem is gone. SentAt is when the last mail about it went out.
type noticeRow struct {
	ID     string
	Since  time.Time
	SentAt time.Time
}

// oauthGrantRow is what an admin allowed a program connected with OAuth
// (sign-in at /api/mcp, internal/control/oauth.go): the access chosen on
// the consent page. sesam's oauthserver plugin keeps the program, the
// consent and the tokens (auth_oauth_*); ClientID is its client id (an
// address for programs with a metadata document). Access is "read" or
// "write", like an access token's.
type oauthGrantRow struct {
	ID       string
	AdminID  string `db:",ref=admins,cascade,index"`
	ClientID string
	Access   string
	// MayForwardOutside: the program may point forwarding and aliases at
	// addresses outside this server's domains (off unless ticked).
	MayForwardOutside bool
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type repos struct {
	admins       *ablage.Repository[adminRow]
	adminDomains *ablage.Repository[adminDomainRow]
	sessions     *ablage.Repository[sessionRow]
	adminTokens  *ablage.Repository[adminTokenRow]
	activity     *ablage.Repository[activityRow]
	settings     *ablage.Repository[settingRow]
	orgs         *ablage.Repository[organisationRow]
	mailDomains  *ablage.Repository[mailDomainRow]
	dkimKeys     *ablage.Repository[dkimKeyRow]
	mailboxes    *ablage.Repository[mailboxRow]
	aliases      *ablage.Repository[mailAliasRow]
	pending      *ablage.Repository[pendingDeleteRow]
	appPasswords *ablage.Repository[appPasswordRow]
	grants       *ablage.Repository[grantRow]
	groupGrants  *ablage.Repository[groupGrantRow]
	noForwarding *ablage.Repository[noForwardingRow]
	backupTgts   *ablage.Repository[backupTargetRow]
	backupRuns   *ablage.Repository[backupRunRow]
	backupKeys   *ablage.Repository[backupKeyRow]
	notices      *ablage.Repository[noticeRow]
	oauthGrants  *ablage.Repository[oauthGrantRow]
}

func newRepos(st ablage.Store) (repos, error) {
	var r repos
	var errs []error
	add := func(err error) { errs = append(errs, err) }
	var err error
	// sesam's tables (auth_*) live in the same store: admins reference
	// auth_users, and one Migrate covers both.
	add(declareSignIn(st))
	r.admins, err = ablage.NewRepository[adminRow](st, "admins")
	add(err)
	r.sessions, err = ablage.NewRepository[sessionRow](st, "sessions")
	add(err)
	r.adminTokens, err = ablage.NewRepository[adminTokenRow](st, "admin_tokens")
	add(err)
	r.activity, err = ablage.NewRepository[activityRow](st, "activity")
	add(err)
	r.settings, err = ablage.NewRepository[settingRow](st, "settings")
	add(err)
	r.orgs, err = ablage.NewRepository[organisationRow](st, "organisations")
	add(err)
	r.mailDomains, err = ablage.NewRepository[mailDomainRow](st, "mail_domains")
	add(err)
	r.adminDomains, err = ablage.NewRepository[adminDomainRow](st, "admin_domains", ablage.WithUniqueIndex("admin_id", "domain"))
	add(err)
	r.dkimKeys, err = ablage.NewRepository[dkimKeyRow](st, "mail_dkim_keys", ablage.WithUniqueIndex("domain", "selector"))
	add(err)
	r.mailboxes, err = ablage.NewRepository[mailboxRow](st, "mailboxes", ablage.WithUniqueIndex("domain", "local_part"))
	add(err)
	r.aliases, err = ablage.NewRepository[mailAliasRow](st, "mail_aliases", ablage.WithUniqueIndex("domain", "local_part"))
	add(err)
	r.pending, err = ablage.NewRepository[pendingDeleteRow](st, "mail_pending_deletes")
	add(err)
	r.appPasswords, err = ablage.NewRepository[appPasswordRow](st, "mailbox_app_passwords")
	add(err)
	r.grants, err = ablage.NewRepository[grantRow](st, "mailbox_grants", ablage.WithUniqueIndex("mailbox_id", "grantee_id"))
	add(err)
	r.groupGrants, err = ablage.NewRepository[groupGrantRow](st, "mailbox_group_grants", ablage.WithUniqueIndex("mailbox_id", "alias_id"))
	add(err)
	r.noForwarding, err = ablage.NewRepository[noForwardingRow](st, "mailbox_no_forwarding")
	add(err)
	r.backupTgts, err = ablage.NewRepository[backupTargetRow](st, "backup_targets")
	add(err)
	r.backupRuns, err = ablage.NewRepository[backupRunRow](st, "backup_runs", ablage.WithIndex("target_id", "finished_at"))
	add(err)
	r.backupKeys, err = ablage.NewRepository[backupKeyRow](st, "backup_keys")
	add(err)
	r.notices, err = ablage.NewRepository[noticeRow](st, "notices")
	add(err)
	r.oauthGrants, err = ablage.NewRepository[oauthGrantRow](st, "admin_oauth_grants", ablage.WithUniqueIndex("admin_id", "client_id"))
	add(err)
	return r, errors.Join(errs...)
}

// with binds every repository to the transaction tx.
func (r repos) with(tx ablage.Store) repos {
	return repos{
		admins:       r.admins.With(tx),
		adminDomains: r.adminDomains.With(tx),
		sessions:     r.sessions.With(tx),
		adminTokens:  r.adminTokens.With(tx),
		activity:     r.activity.With(tx),
		settings:     r.settings.With(tx),
		orgs:         r.orgs.With(tx),
		mailDomains:  r.mailDomains.With(tx),
		dkimKeys:     r.dkimKeys.With(tx),
		mailboxes:    r.mailboxes.With(tx),
		aliases:      r.aliases.With(tx),
		pending:      r.pending.With(tx),
		appPasswords: r.appPasswords.With(tx),
		grants:       r.grants.With(tx),
		groupGrants:  r.groupGrants.With(tx),
		noForwarding: r.noForwarding.With(tx),
		backupTgts:   r.backupTgts.With(tx),
		backupRuns:   r.backupRuns.With(tx),
		backupKeys:   r.backupKeys.With(tx),
		notices:      r.notices.With(tx),
		oauthGrants:  r.oauthGrants.With(tx),
	}
}

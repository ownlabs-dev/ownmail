package control

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// Admins who manage only some domains (#15). The rules, all checked here:
//   - their domains with mailboxes, aliases, records and AI access: as an
//     admin of the whole server, except adding and deleting domains,
//     turning on receiving before the MX record points here, raising
//     limits, unblocking and restoring from backups;
//   - other domains and everything in them answer "not found", exactly as
//     if they did not exist;
//   - admins, settings, backups, updates, health checks and the activity
//     log: Forbidden;
//   - organisations: those with one of their domains (or one without
//     domains they made), showing only their domains; changed, or joined,
//     only when every domain in them is theirs;
//   - their access tokens reach the same and no more.

// Results an operation may have besides a Kind.
const (
	// allowed: the permission checks let it through; it may still fail
	// for another reason (bad input, no mail service), but not with
	// Forbidden, NotFound or Unauthenticated.
	allowed Kind = -2
	// notForbidden: anything but Forbidden or Unauthenticated (an admin of
	// the whole server asking for something that is missing).
	notForbidden Kind = -3
	// anyResult: not checked.
	anyResult Kind = -4
)

func expectKind(t *testing.T, err error, want Kind) {
	t.Helper()
	k := KindOf(err)
	switch want {
	case ok:
		if err != nil {
			t.Fatalf("want success, got %v: %v", k, err)
		}
	case allowed:
		if err != nil && (k == Forbidden || k == NotFound || k == Unauthenticated) {
			t.Fatalf("want it allowed, got %v: %v", k, err)
		}
	case notForbidden:
		if err != nil && (k == Forbidden || k == Unauthenticated) {
			t.Fatalf("want it not forbidden, got %v: %v", k, err)
		}
	case anyResult:
	default:
		wantKind(t, err, want)
	}
}

const (
	domOne   = "bobsite.example.com" // the domain admin's
	domTwo   = "domtwo.example.com"  // the domain admin's
	domOther = "rootsite.example.com"
)

// domWorld is the mail world with an admin, dom, who manages bobsite and
// domtwo (not rootsite). Organisations: ownOrg holds domtwo, mixedOrg
// bobsite and rootsite, emptyOrg nothing (made by an admin of everything).
type domWorld struct {
	*mailWorld
	domID      string
	dom        Actor // signed in with a password
	domToken   Actor // their access token with access "write"
	domReader  Actor // their access token with access "read"
	tokenWrite string
	rootAlias  string // team@rootsite
	bobShared  string // team@bobsite, a shared mailbox
	domTwoBox  string // two@domtwo
	ownOrg     string
	mixedOrg   string
	emptyOrg   string
}

func newDomWorld(t *testing.T) *domWorld {
	t.Helper()
	ctx := context.Background()
	w := &domWorld{mailWorld: newMailWorld(t)}
	svc := w.svc
	w.mx.point(domTwo, testMailHost)
	if _, err := svc.EnableMailDomain(ctx, admin, domTwo); err != nil {
		t.Fatal(err)
	}
	v, err := svc.CreateAdmin(ctx, admin, "dom@example.org", newPassword(), AdminAccess{Domains: []string{domTwo, " BobSite.Example.com. "}})
	if err != nil || v.AllDomains || strings.Join(v.Domains, ",") != domOne+","+domTwo {
		t.Fatalf("create domain admin: %+v %v", v, err)
	}
	w.domID = v.ID
	ad, err := svc.store.Admin(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if w.dom, err = svc.adminActor(ctx, ad, ViaSession); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		access string
		into   *Actor
	}{{"write", &w.domToken}, {"read", &w.domReader}} {
		tok, err := svc.CreateToken(ctx, w.dom, "t-"+c.access, c.access, 0)
		if err != nil {
			t.Fatal(err)
		}
		if *c.into, err = svc.TokenActor(ctx, tok.Secret); err != nil {
			t.Fatal(err)
		}
		if c.access == "write" {
			w.tokenWrite = tok.Secret
		}
	}
	al, err := svc.CreateMailAlias(ctx, admin, domOther, "team", []string{"root@rootsite.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	w.rootAlias = al.ID
	shared, err := svc.CreateMailbox(ctx, admin, domOne, MailboxInput{LocalPart: "team", Kind: config.KindShared})
	if err != nil {
		t.Fatal(err)
	}
	w.bobShared = shared.ID
	two, err := svc.CreateMailbox(ctx, admin, domTwo, MailboxInput{LocalPart: "two", Password: newPassword()})
	if err != nil {
		t.Fatal(err)
	}
	w.domTwoBox = two.ID
	org := func(name string, domains ...string) string {
		o, err := svc.CreateOrganisation(ctx, admin, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range domains {
			if _, err := svc.SetMailDomainOrganisation(ctx, admin, d, o.ID); err != nil {
				t.Fatal(err)
			}
		}
		return o.ID
	}
	w.ownOrg, w.mixedOrg, w.emptyOrg = org("Own", domTwo), org("Mixed", domOne, domOther), org("Empty")
	return w
}

// domainAdmin makes an admin of the domains and returns their actor,
// signed in with a password.
func domainAdmin(t *testing.T, s *Service, email string, domains ...string) Actor {
	t.Helper()
	ctx := context.Background()
	v, err := s.CreateAdmin(ctx, admin, email, newPassword(), AdminAccess{Domains: domains})
	if err != nil {
		t.Fatal(err)
	}
	ad, err := s.store.Admin(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.adminActor(ctx, ad, ViaSession)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestDomainAdminPermissionMatrix(t *testing.T) {
	ctx := context.Background()
	F, NF := Forbidden, NotFound
	n := func(i int) *int { return &i }
	type op struct {
		name  string
		run   func(w *domWorld, a Actor) error
		dom   Kind // for the domain admin, signed in
		admin Kind // for an admin of the whole server
	}
	var ops []op
	// pair runs an operation on something of the domain admin's (own) and
	// on the same of another domain: that one does not exist for them.
	pair := func(name string, own Kind, run func(w *domWorld, a Actor, mine bool) error) {
		full := allowed
		if own == anyResult { // the thing asked about is missing
			full = notForbidden
		}
		ops = append(ops,
			op{name + "/own", func(w *domWorld, a Actor) error { return run(w, a, true) }, own, full},
			op{name + "/other", func(w *domWorld, a Actor) error { return run(w, a, false) }, NF, full})
	}
	server := func(name string, run func(w *domWorld, a Actor) error) {
		ops = append(ops, op{name, run, F, notForbidden})
	}
	box := func(w *domWorld, mine bool) string {
		if mine {
			return w.bobBox
		}
		return w.rootBox
	}
	alias := func(w *domWorld, mine bool) string {
		if mine {
			return w.bobAlias
		}
		return w.rootAlias
	}
	domain := func(mine bool) string {
		if mine {
			return domOne
		}
		return domOther
	}

	// ---- the server itself ----
	server("list admins", func(w *domWorld, a Actor) error { _, err := w.svc.Admins(ctx, a); return err })
	server("add admin", func(w *domWorld, a Actor) error {
		_, err := w.svc.CreateAdmin(ctx, a, "new@example.org", newPassword(), AdminAccess{Domains: []string{domOne}})
		return err
	})
	server("add admin of everything", func(w *domWorld, a Actor) error {
		_, err := w.svc.CreateAdmin(ctx, a, "new@example.org", newPassword(), all)
		return err
	})
	server("change an admin's domains", func(w *domWorld, a Actor) error {
		_, err := w.svc.SetAdminAccess(ctx, a, w.domID, AdminAccess{Domains: []string{domOne}})
		return err
	})
	server("remove admin", func(w *domWorld, a Actor) error { return w.svc.DeleteAdmin(ctx, a, w.domID) })
	server("activity", func(w *domWorld, a Actor) error { _, err := w.svc.Activities(ctx, a, 10); return err })
	server("settings", func(w *domWorld, a Actor) error { _, err := w.svc.Settings(ctx, a); return err })
	server("change settings", func(w *domWorld, a Actor) error {
		_, err := w.svc.UpdateSettings(ctx, a, SettingsUpdate{PostmasterAddress: strp("pm@example.org")})
		return err
	})
	server("status", func(w *domWorld, a Actor) error { _, err := w.svc.Status(ctx, a); return err })
	server("health", func(w *domWorld, a Actor) error { _, err := w.svc.MailHealth(ctx, a); return err })
	server("readiness", func(w *domWorld, a Actor) error {
		_, err := w.svc.MailReadiness(ctx, a, testMailHost)
		return err
	})
	server("traffic", func(w *domWorld, a Actor) error { _, err := w.svc.MailTraffic(ctx, a, ""); return err })
	server("outbound check", func(w *domWorld, a Actor) error { _, err := w.svc.CheckMailOutbound(ctx, a); return err })
	server("sync mail", func(w *domWorld, a Actor) error { return w.svc.SyncMail(ctx, a) })
	server("updates", func(w *domWorld, a Actor) error { _, err := w.svc.Updates(ctx, a); return err })
	server("check for updates", func(w *domWorld, a Actor) error { _, err := w.svc.CheckForUpdates(ctx, a); return err })
	server("update settings", func(w *domWorld, a Actor) error {
		_, err := w.svc.UpdateUpdateSettings(ctx, a, UpdateSettingsUpdate{Check: new(bool)})
		return err
	})
	server("update now", func(w *domWorld, a Actor) error { _, err := w.svc.UpdateNow(ctx, a, "v9.9.9"); return err })
	server("backup status", func(w *domWorld, a Actor) error { _, err := w.svc.BackupStatus(ctx, a); return err })
	server("backup target", func(w *domWorld, a Actor) error { _, err := w.svc.BackupTarget(ctx, a, "x"); return err })
	server("test backup settings", func(w *domWorld, a Actor) error {
		_, err := w.svc.TestBackupSettings(ctx, a, BackupTargetSettings{})
		return err
	})
	server("test backup target", func(w *domWorld, a Actor) error { _, err := w.svc.TestBackupTarget(ctx, a, "x"); return err })
	server("add backup target", func(w *domWorld, a Actor) error {
		_, err := w.svc.AddBackupTarget(ctx, a, BackupTargetInput{})
		return err
	})
	server("change backup target", func(w *domWorld, a Actor) error {
		_, err := w.svc.UpdateBackupTarget(ctx, a, "x", BackupTargetChange{})
		return err
	})
	server("backup schedule", func(w *domWorld, a Actor) error {
		_, err := w.svc.SetBackupSchedule(ctx, a, "x", BackupSchedule{})
		return err
	})
	server("backup retention", func(w *domWorld, a Actor) error {
		_, err := w.svc.SetBackupRetention(ctx, a, "x", BackupRetention{})
		return err
	})
	server("remove backup target", func(w *domWorld, a Actor) error { return w.svc.RemoveBackupTarget(ctx, a, "x") })
	server("backup snapshots", func(w *domWorld, a Actor) error { _, err := w.svc.BackupSnapshots(ctx, a, "x"); return err })
	server("backup runs", func(w *domWorld, a Actor) error { _, err := w.svc.BackupRuns(ctx, a, "x", 5); return err })
	server("run backup", func(w *domWorld, a Actor) error { _, err := w.svc.RunBackupNow(ctx, a, "x"); return err })
	// The recovery key does not exist for them, as for a read-only token.
	ops = append(ops,
		op{"recovery key", func(w *domWorld, a Actor) error { _, err := w.svc.RecoveryKey(ctx, a); return err }, NF, anyResult},
		op{"confirm recovery key", func(w *domWorld, a Actor) error { return w.svc.ConfirmRecoveryKey(ctx, a) }, NF, anyResult},
	)

	// ---- their own account and what every admin reads ----
	ops = append(ops,
		op{"me", func(w *domWorld, a Actor) error { _, err := w.svc.Me(ctx, a); return err }, ok, anyResult},
		op{"tokens", func(w *domWorld, a Actor) error { _, err := w.svc.Tokens(ctx, a); return err }, ok, ok},
		op{"make token", func(w *domWorld, a Actor) error {
			_, err := w.svc.CreateToken(ctx, a, "more", "read", 0)
			return err
		}, ok, anyResult},
		op{"kinds", func(w *domWorld, a Actor) error { _, err := w.svc.MailboxKinds(ctx, a); return err }, ok, ok},
		op{"mail status", func(w *domWorld, a Actor) error { _, err := w.svc.MailStatus(ctx, a); return err }, ok, ok},
	)

	// ---- domains ----
	ops = append(ops,
		op{"list domains", func(w *domWorld, a Actor) error { _, err := w.svc.MailDomains(ctx, a); return err }, ok, ok},
		op{"enable a new domain", func(w *domWorld, a Actor) error {
			_, err := w.svc.EnableMailDomain(ctx, a, "new.example.com")
			return err
		}, F, ok},
		op{"enable another's domain again", func(w *domWorld, a Actor) error {
			_, err := w.svc.EnableMailDomain(ctx, a, domOther)
			return err
		}, F, notForbidden},
		op{"delete own domain", func(w *domWorld, a Actor) error { return w.svc.DeleteMailDomain(ctx, a, domOne, domOne) }, F, ok},
		op{"delete other domain", func(w *domWorld, a Actor) error {
			return w.svc.DeleteMailDomain(ctx, a, domOther, domOther)
		}, NF, ok},
		op{"get missing domain", func(w *domWorld, a Actor) error {
			_, err := w.svc.MailDomainOf(ctx, a, "missing.example.com")
			return err
		}, NF, NF},
	)
	pair("get domain", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailDomainOf(ctx, a, domain(mine))
		return err
	})
	pair("check domain", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.CheckMailDomain(ctx, a, domain(mine))
		return err
	})
	// Receiving before the MX record points here is the whole server's.
	pair("activate domain", F, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.ActivateMailDomain(ctx, a, domain(mine))
		return err
	})
	pair("records", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailRecords(ctx, a, domain(mine))
		return err
	})
	pair("domain AI access", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailDomainMayUseAI(ctx, a, domain(mine), false)
		return err
	})
	pair("domain stands alone", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailDomainOrganisation(ctx, a, domain(mine), "")
		return err
	})
	pair("mailboxes of a domain", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.Mailboxes(ctx, a, domain(mine))
		return err
	})
	pair("aliases of a domain", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailAliases(ctx, a, domain(mine))
		return err
	})
	pair("mailbox by address", ok, func(w *domWorld, a Actor, mine bool) error {
		local := "root"
		if mine {
			local = "info"
		}
		_, err := w.svc.MailboxByAddress(ctx, a, domain(mine), local)
		return err
	})

	// ---- organisations ----
	ops = append(ops,
		op{"list organisations", func(w *domWorld, a Actor) error { _, err := w.svc.Organisations(ctx, a); return err }, ok, ok},
		op{"create organisation", func(w *domWorld, a Actor) error {
			_, err := w.svc.CreateOrganisation(ctx, a, "New")
			return err
		}, ok, ok},
		op{"rename own organisation", func(w *domWorld, a Actor) error {
			_, err := w.svc.RenameOrganisation(ctx, a, w.ownOrg, "Renamed")
			return err
		}, ok, ok},
		op{"rename mixed organisation", func(w *domWorld, a Actor) error {
			_, err := w.svc.RenameOrganisation(ctx, a, w.mixedOrg, "Renamed")
			return err
		}, F, ok},
		op{"rename another's organisation", func(w *domWorld, a Actor) error {
			_, err := w.svc.RenameOrganisation(ctx, a, w.emptyOrg, "Renamed")
			return err
		}, NF, ok},
		op{"delete own organisation", func(w *domWorld, a Actor) error { return w.svc.DeleteOrganisation(ctx, a, w.ownOrg) }, ok, ok},
		op{"delete mixed organisation", func(w *domWorld, a Actor) error { return w.svc.DeleteOrganisation(ctx, a, w.mixedOrg) }, F, ok},
		op{"delete another's organisation", func(w *domWorld, a Actor) error {
			return w.svc.DeleteOrganisation(ctx, a, w.emptyOrg)
		}, NF, ok},
		op{"move own domain into own organisation", func(w *domWorld, a Actor) error {
			_, err := w.svc.SetMailDomainOrganisation(ctx, a, domOne, w.ownOrg)
			return err
		}, ok, ok},
		op{"move own domain into mixed organisation", func(w *domWorld, a Actor) error {
			_, err := w.svc.SetMailDomainOrganisation(ctx, a, domTwo, w.mixedOrg)
			return err
		}, F, ok},
		op{"move own domain into another's organisation", func(w *domWorld, a Actor) error {
			_, err := w.svc.SetMailDomainOrganisation(ctx, a, domTwo, w.emptyOrg)
			return err
		}, NF, ok},
		op{"move other domain into own organisation", func(w *domWorld, a Actor) error {
			_, err := w.svc.SetMailDomainOrganisation(ctx, a, domOther, w.ownOrg)
			return err
		}, NF, ok},
	)

	// ---- mailboxes ----
	ops = append(ops,
		op{"list all mailboxes", func(w *domWorld, a Actor) error { _, err := w.svc.Mailboxes(ctx, a, ""); return err }, ok, ok},
		op{"get missing mailbox", func(w *domWorld, a Actor) error { _, err := w.svc.MailboxOf(ctx, a, "missing"); return err }, NF, NF},
	)
	pair("get mailbox", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailboxOf(ctx, a, box(w, mine))
		return err
	})
	pair("create mailbox", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.CreateMailbox(ctx, a, domain(mine), MailboxInput{LocalPart: "new", Password: newPassword()})
		return err
	})
	pair("create mailbox with a random password", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.CreateMailboxWithRandomPassword(ctx, a, domain(mine), MailboxInput{LocalPart: "new"})
		return err
	})
	// Without a quota is the whole server's decision, as is raising limits.
	pair("create mailbox without quota", Invalid, func(w *domWorld, a Actor, mine bool) error {
		zero := int64(0)
		_, err := w.svc.CreateMailbox(ctx, a, domain(mine), MailboxInput{LocalPart: "new", Password: newPassword(), QuotaBytes: &zero})
		return err
	})
	pair("set password", ok, func(w *domWorld, a Actor, mine bool) error {
		return w.svc.SetMailboxPassword(ctx, a, box(w, mine), newPassword())
	})
	pair("lower limits", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailboxLimits(ctx, a, box(w, mine), MailboxLimits{SendPerHour: n(10)})
		return err
	})
	pair("raise limits", F, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailboxLimits(ctx, a, box(w, mine), MailboxLimits{SendPerHour: n(1000)})
		return err
	})
	pair("unblock", F, func(w *domWorld, a Actor, mine bool) error { return w.svc.UnblockMailbox(ctx, a, box(w, mine)) })
	pair("delete mailbox", ok, func(w *domWorld, a Actor, mine bool) error { return w.svc.DeleteMailbox(ctx, a, box(w, mine)) })
	pair("display name", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailboxAccount(ctx, a, box(w, mine), MailboxAccount{DisplayName: strp("Name")})
		return err
	})
	pair("app passwords", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.AppPasswords(ctx, a, box(w, mine))
		return err
	})
	pair("make app password", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.CreateAppPassword(ctx, a, box(w, mine), "Phone", false)
		return err
	})
	pair("revoke app password", anyResult, func(w *domWorld, a Actor, mine bool) error {
		return w.svc.RevokeAppPassword(ctx, a, box(w, mine), "missing")
	})
	pair("mailbox AI access", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailboxMayUseAI(ctx, a, box(w, mine), false)
		return err
	})
	pair("leave out of backups", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailboxBackupExcluded(ctx, a, box(w, mine), true)
		return err
	})
	pair("rules", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailboxRulesOf(ctx, a, box(w, mine))
		return err
	})
	pair("out of office", allowed, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailboxOutOfOffice(ctx, a, box(w, mine), OutOfOfficeInput{})
		return err
	})
	pair("forwarding", allowed, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailboxForwarding(ctx, a, box(w, mine), ForwardingInput{})
		return err
	})
	pair("may forward", ok, func(w *domWorld, a Actor, mine bool) error {
		return w.svc.SetMailboxMayForward(ctx, a, box(w, mine), false)
	})
	pair("setup", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailboxSetupOf(ctx, a, box(w, mine))
		return err
	})
	pair("kind", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailboxKind(ctx, a, box(w, mine), config.KindShared, "")
		return err
	})
	pair("keep sent copy", allowed, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailboxKeepSentCopy(ctx, a, box(w, mine), true)
		return err
	})
	pair("grant", allowed, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetMailboxGrant(ctx, a, box(w, mine), "x@example.org", []string{"read"})
		return err
	})
	pair("remove grant", anyResult, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.RemoveMailboxGrant(ctx, a, box(w, mine), "missing")
		return err
	})
	pair("booking", allowed, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.SetResourceBooking(ctx, a, box(w, mine), BookingInput{Type: config.ResourceRoom})
		return err
	})
	// Backups are the whole server's.
	pair("backups of a mailbox", F, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailboxBackupList(ctx, a, box(w, mine))
		return err
	})
	pair("restore mailbox", F, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.RestoreMailbox(ctx, a, box(w, mine), MailRestoreInput{Target: "x", Snapshot: "x"})
		return err
	})
	pair("restore state", anyResult, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailRestoreOf(ctx, a, box(w, mine))
		return err
	})
	pair("cancel restore", anyResult, func(w *domWorld, a Actor, mine bool) error {
		return w.svc.CancelMailRestore(ctx, a, box(w, mine))
	})
	// Moving mail in and out (the fake mail service cannot: Conflict).
	pair("check import", allowed, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.CheckMailImport(ctx, a, box(w, mine), config.ImportSource{})
		return err
	})
	pair("start import", allowed, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.StartMailImport(ctx, a, box(w, mine), config.ImportStart{})
		return err
	})
	pair("upload", allowed, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.CreateMailUpload(ctx, a, box(w, mine), config.UploadRequest{Name: "mail.mbox", Size: 1})
		return err
	})
	pair("upload part", anyResult, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.UploadMailPart(ctx, a, box(w, mine), "job", 0, strings.NewReader("x"), 1)
		return err
	})
	pair("resume import", anyResult, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.ResumeMailImport(ctx, a, box(w, mine), "job", config.ImportResume{})
		return err
	})
	pair("imports", allowed, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailImports(ctx, a, box(w, mine))
		return err
	})
	pair("import", anyResult, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailImportOf(ctx, a, box(w, mine), "job")
		return err
	})
	pair("cancel import", anyResult, func(w *domWorld, a Actor, mine bool) error {
		return w.svc.CancelMailImport(ctx, a, box(w, mine), "job")
	})
	pair("export", allowed, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.ExportMailbox(ctx, a, box(w, mine))
		return err
	})

	// ---- aliases ----
	ops = append(ops,
		op{"list all aliases", func(w *domWorld, a Actor) error { _, err := w.svc.MailAliases(ctx, a, ""); return err }, ok, ok},
		op{"get missing alias", func(w *domWorld, a Actor) error { _, err := w.svc.MailAliasOf(ctx, a, "missing"); return err }, NF, NF},
	)
	pair("get alias", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.MailAliasOf(ctx, a, alias(w, mine))
		return err
	})
	pair("create alias", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.CreateMailAlias(ctx, a, domain(mine), "new", []string{"a@example.org"})
		return err
	})
	pair("update alias", ok, func(w *domWorld, a Actor, mine bool) error {
		_, err := w.svc.UpdateMailAlias(ctx, a, alias(w, mine), "renamed", []string{"b@example.org"})
		return err
	})
	pair("delete alias", ok, func(w *domWorld, a Actor, mine bool) error { return w.svc.DeleteMailAlias(ctx, a, alias(w, mine)) })

	for _, o := range ops {
		for _, c := range []struct {
			name string
			who  func(w *domWorld) Actor
			want Kind
		}{
			{"domain admin", func(w *domWorld) Actor { return w.dom }, o.dom},
			{"admin", func(*domWorld) Actor { return admin }, o.admin},
		} {
			t.Run(o.name+"/"+c.name, func(t *testing.T) {
				t.Parallel() // every case has its own world
				w := newDomWorld(t)
				expectKind(t, o.run(w, c.who(w)), c.want)
			})
		}
		// With their access token, anything of another domain is just as
		// missing.
		if o.dom == NF {
			t.Run(o.name+"/domain admin's token", func(t *testing.T) {
				t.Parallel()
				w := newDomWorld(t)
				expectKind(t, o.run(w, w.domToken), NF)
			})
		}
	}
}

// What another domain holds is "not found" with the very words of
// something that does not exist, so nothing tells it is there.
func TestDomainAdminNotFoundLooksLikeMissing(t *testing.T) {
	ctx := context.Background()
	w := newDomWorld(t)
	same := func(name string, other, missing error) {
		t.Helper()
		wantKind(t, other, NotFound)
		wantKind(t, missing, NotFound)
		if strings.ReplaceAll(other.Error(), domOther, "X") != strings.ReplaceAll(missing.Error(), "missing.example.com", "X") {
			t.Errorf("%s: %q differs from %q", name, other, missing)
		}
	}
	_, e1 := w.svc.MailDomainOf(ctx, w.dom, domOther)
	_, e2 := w.svc.MailDomainOf(ctx, w.dom, "missing.example.com")
	same("domain", e1, e2)
	_, e1 = w.svc.Mailboxes(ctx, w.dom, domOther)
	_, e2 = w.svc.Mailboxes(ctx, w.dom, "missing.example.com")
	same("mailboxes of a domain", e1, e2)
	_, e1 = w.svc.MailboxOf(ctx, w.dom, w.rootBox)
	_, e2 = w.svc.MailboxOf(ctx, w.dom, "missing")
	same("mailbox", e1, e2)
	_, e1 = w.svc.MailAliasOf(ctx, w.dom, w.rootAlias)
	_, e2 = w.svc.MailAliasOf(ctx, w.dom, "missing")
	same("alias", e1, e2)
	_, e1 = w.svc.RenameOrganisation(ctx, w.dom, w.emptyOrg, "x")
	_, e2 = w.svc.RenameOrganisation(ctx, w.dom, "missing", "x")
	same("organisation", e1, e2)
	_, e1 = w.svc.MailboxByAddress(ctx, w.dom, domOther, "root")
	_, e2 = w.svc.MailboxByAddress(ctx, w.dom, "missing.example.com", "root")
	same("mailbox by address", e1, e2)

	// A grantee or booker in another domain of the same organisation
	// answers like an address nobody has.
	_, e1 = w.svc.SetMailboxGrant(ctx, w.dom, w.bobShared, "root@"+domOther, []string{"read"})
	_, e2 = w.svc.SetMailboxGrant(ctx, w.dom, w.bobShared, "nobody@"+domOther, []string{"read"})
	wantKind(t, e1, Invalid)
	if strings.Replace(e1.Error(), "root@", "nobody@", 1) != e2.Error() {
		t.Errorf("grantee: %q differs from %q", e1, e2)
	}
	if _, err := w.svc.SetMailboxGrant(ctx, w.dom, w.bobShared, "info@"+domOne, []string{"read"}); err != nil {
		t.Fatalf("grant within the own domain: %v", err)
	}
	if _, err := w.svc.SetMailboxGrant(ctx, admin, w.bobShared, "root@"+domOther, []string{"read"}); err != nil {
		t.Fatalf("an admin of everything grants across the organisation: %v", err)
	}
	res, err := w.svc.store.Mailbox(ctx, w.bobShared)
	if err != nil {
		t.Fatal(err)
	}
	orgs, err := w.svc.organisations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, e1 = w.svc.bookerFor(ctx, w.dom, res, "root@"+domOther, orgs)
	_, e2 = w.svc.bookerFor(ctx, w.dom, res, "nobody@"+domOther, orgs)
	wantKind(t, e1, Invalid)
	if strings.Replace(e1.Error(), "root@", "nobody@", 1) != e2.Error() {
		t.Errorf("booker: %q differs from %q", e1, e2)
	}
	if _, err := w.svc.bookerFor(ctx, admin, res, "root@"+domOther, orgs); err != nil {
		t.Fatalf("an admin of everything: %v", err)
	}
}

func TestDomainAdminLists(t *testing.T) {
	ctx := context.Background()
	w := newDomWorld(t)
	domains, err := w.svc.MailDomains(ctx, w.dom)
	if err != nil || len(domains) != 2 || domains[0].Domain != domOne || domains[1].Domain != domTwo {
		t.Fatalf("domains %+v %v", domains, err)
	}
	// bobsite shares the mixed organisation with rootsite: its name
	// shows, the other domain does not, and it is not theirs to change.
	if o := domains[0].Organisation; o == nil || o.Name != "Mixed" || o.Own || len(o.Domains) != 0 {
		t.Fatalf("mixed organisation %+v", o)
	}
	if o := domains[1].Organisation; o == nil || o.Name != "Own" || !o.Own {
		t.Fatalf("own organisation %+v", o)
	}
	full, err := w.svc.MailDomainOf(ctx, admin, domOne)
	if err != nil || !full.Organisation.Own || !slices.Equal(full.Organisation.Domains, []string{domOther}) {
		t.Fatalf("an admin of everything sees all: %+v %v", full.Organisation, err)
	}
	boxes, err := w.svc.Mailboxes(ctx, w.dom, "")
	if err != nil {
		t.Fatal(err)
	}
	var addrs []string
	for _, m := range boxes {
		addrs = append(addrs, m.Address)
	}
	slices.Sort(addrs)
	if strings.Join(addrs, ",") != "info@bobsite.example.com,team@bobsite.example.com,two@domtwo.example.com" {
		t.Fatalf("mailboxes %v", addrs)
	}
	aliases, err := w.svc.MailAliases(ctx, w.dom, "")
	if err != nil || len(aliases) != 1 || aliases[0].ID != w.bobAlias {
		t.Fatalf("aliases %+v %v", aliases, err)
	}
	orgs, err := w.svc.Organisations(ctx, w.dom)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, o := range orgs {
		got[o.Name] = o.Domains
		if o.Own != (o.Name == "Own") {
			t.Fatalf("own: %+v", o)
		}
	}
	if len(got) != 2 || !slices.Equal(got["Mixed"], []string{domOne}) || !slices.Equal(got["Own"], []string{domTwo}) {
		t.Fatalf("organisations %+v", orgs)
	}
	// One they make themselves is theirs while it has no domains, and can
	// take their domains; nobody else limited to domains sees it.
	o, err := w.svc.CreateOrganisation(ctx, w.dom, "Mine")
	if err != nil {
		t.Fatal(err)
	}
	if list, _ := w.svc.Organisations(ctx, w.dom); len(list) != 3 {
		t.Fatalf("their new organisation is listed: %+v", list)
	}
	other := domainAdmin(t, w.svc, "other@example.org", domTwo)
	if _, err := w.svc.RenameOrganisation(ctx, other, o.ID, "x"); KindOf(err) != NotFound {
		t.Fatalf("another domain admin's empty organisation: %v", err)
	}
	if _, err := w.svc.SetMailDomainOrganisation(ctx, w.dom, domOne, o.ID); err != nil {
		t.Fatalf("into an organisation they made: %v", err)
	}
	if all, _ := w.svc.Organisations(ctx, admin); len(all) != 4 {
		t.Fatalf("an admin of everything sees every organisation: %+v", all)
	}
}

// An alias or forwarding may deliver to an address in another domain, as
// to any address outside: it gives no access to that domain.
func TestDomainAdminDeliversElsewhere(t *testing.T) {
	ctx := context.Background()
	w := newDomWorld(t)
	al, err := w.svc.CreateMailAlias(ctx, w.dom, domOne, "boss", []string{"root@" + domOther, "x@outside.example"})
	if err != nil || len(al.Targets) != 2 {
		t.Fatalf("alias to another domain: %+v %v", al, err)
	}
	if _, err := w.svc.SetMailboxForwarding(ctx, w.dom, w.bobBox, ForwardingInput{Enabled: true, To: "root@" + domOther}); err != nil {
		t.Fatalf("forwarding to another domain: %v", err)
	}
	if _, err := w.svc.MailboxOf(ctx, w.dom, w.rootBox); KindOf(err) != NotFound {
		t.Fatalf("the target stays hidden: %v", err)
	}
}

func TestDomainAdminTokens(t *testing.T) {
	ctx := context.Background()
	w := newDomWorld(t)
	if w.domToken.Admin || w.domReader.Admin {
		t.Fatalf("a token acts as its admin: %+v %+v", w.domToken, w.domReader)
	}
	if _, err := w.svc.CreateMailAlias(ctx, w.domToken, domOne, "bytoken", []string{"a@" + domOne}); err != nil {
		t.Fatalf("own domain with a token: %v", err)
	}
	_, err := w.svc.Settings(ctx, w.domToken)
	wantKind(t, err, Forbidden)
	list, err := w.svc.MailDomains(ctx, w.domReader)
	if err != nil || len(list) != 2 {
		t.Fatalf("reader lists: %+v %v", list, err)
	}
	// The read token only reads, and another domain stays not found.
	_, err = w.svc.CreateMailAlias(ctx, w.domReader, domOne, "x", []string{"a@example.org"})
	wantKind(t, err, Forbidden)
	_, err = w.svc.CreateMailAlias(ctx, w.domReader, domOther, "x", []string{"a@example.org"})
	wantKind(t, err, NotFound)
	_, err = w.svc.MailboxOf(ctx, w.domReader, w.rootBox)
	wantKind(t, err, NotFound)

	// A change of their domains applies at once, also to the token.
	if _, err := w.svc.SetAdminAccess(ctx, admin, w.domID, AdminAccess{Domains: []string{domTwo}}); err != nil {
		t.Fatal(err)
	}
	tok, err := w.svc.TokenActor(ctx, w.tokenWrite)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.svc.MailboxOf(ctx, tok, w.bobBox)
	wantKind(t, err, NotFound)
	if _, err := w.svc.MailboxOf(ctx, tok, w.domTwoBox); err != nil {
		t.Fatalf("still their domain: %v", err)
	}
	// Made an admin of everything, the token reaches everything.
	if _, err := w.svc.SetAdminAccess(ctx, admin, w.domID, all); err != nil {
		t.Fatal(err)
	}
	if tok, err = w.svc.TokenActor(ctx, w.tokenWrite); err != nil || !tok.Admin {
		t.Fatalf("%+v %v", tok, err)
	}
	if _, err := w.svc.MailboxOf(ctx, tok, w.rootBox); err != nil {
		t.Fatalf("everything now: %v", err)
	}
}

func TestAdminAccess(t *testing.T) {
	ctx := context.Background()
	svc, _ := authService(t)
	first, _, secret := setUp(t, svc)
	if !first.AllDomains || len(first.Domains) != 0 {
		t.Fatalf("the first admin manages everything: %+v", first)
	}
	root, err := svc.SessionActor(ctx, secret)
	if err != nil || !root.Admin {
		t.Fatalf("%+v %v", root, err)
	}
	if _, err := svc.store.CreateMailDomain(ctx, "a.example", store.DKIMKey{Selector: "s", PublicKey: "p", State: store.DKIMActive}, 0); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		access AdminAccess
	}{
		{"no domains", AdminAccess{}},
		{"only blanks", AdminAccess{Domains: []string{" "}}},
		{"unknown domain", AdminAccess{Domains: []string{"a.example", "nope.example"}}},
	} {
		_, err := svc.CreateAdmin(ctx, root, "x@example.org", newPassword(), c.access)
		if KindOf(err) != Invalid {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
	if _, err := svc.store.AdminByEmail(ctx, "x@example.org"); KindOf(storeError(err)) != NotFound {
		t.Fatalf("a refused admin is not kept: %v", err)
	}
	pw := newPassword()
	dom, err := svc.CreateAdmin(ctx, root, "dom@example.org", pw, AdminAccess{Domains: []string{"a.example", "A.Example"}})
	if err != nil || dom.AllDomains || !slices.Equal(dom.Domains, []string{"a.example"}) {
		t.Fatalf("%+v %v", dom, err)
	}
	// They sign in and see what they manage.
	signedIn, domSecret, err := svc.SignIn(ctx, Credentials{Email: "dom@example.org", Password: pw, ClientIP: "192.0.2.9"})
	if err != nil || signedIn.AllDomains || !slices.Equal(signedIn.Domains, []string{"a.example"}) {
		t.Fatalf("sign in: %+v %v", signedIn, err)
	}
	da, err := svc.SessionActor(ctx, domSecret)
	if err != nil || da.Admin || !slices.Equal(da.domains, []string{"a.example"}) {
		t.Fatalf("%+v %v", da, err)
	}
	if me, err := svc.Me(ctx, da); err != nil || me.AllDomains || !slices.Equal(me.Domains, []string{"a.example"}) {
		t.Fatalf("me: %+v %v", me, err)
	}
	list, err := svc.Admins(ctx, root)
	if err != nil || len(list) != 2 || !list[0].AllDomains || list[1].AllDomains || !slices.Equal(list[1].Domains, []string{"a.example"}) {
		t.Fatalf("admins %+v %v", list, err)
	}
	// They manage nobody, and cannot widen their own access.
	_, err = svc.SetAdminAccess(ctx, da, da.UserID, all)
	wantKind(t, err, Forbidden)
	wantKind(t, svc.DeleteAdmin(ctx, da, first.ID), Forbidden)
	_, err = svc.CreateAdmin(ctx, da, "y@example.org", newPassword(), AdminAccess{Domains: []string{"a.example"}})
	wantKind(t, err, Forbidden)
	// Nobody changes their own access; the last admin of everything stays
	// one.
	_, err = svc.SetAdminAccess(ctx, root, root.UserID, AdminAccess{Domains: []string{"a.example"}})
	wantKind(t, err, Conflict)
	_, err = svc.SetAdminAccess(ctx, root, "missing", all)
	wantKind(t, err, NotFound)
	_, err = svc.SetAdminAccess(ctx, root, dom.ID, AdminAccess{Domains: []string{"nope.example"}})
	wantKind(t, err, Invalid)
	if v, err := svc.SetAdminAccess(ctx, root, dom.ID, all); err != nil || !v.AllDomains || len(v.Domains) != 0 {
		t.Fatalf("make them an admin of everything: %+v %v", v, err)
	}
	domAll, err := svc.SessionActor(ctx, domSecret)
	if err != nil || !domAll.Admin {
		t.Fatalf("their session follows at once: %+v %v", domAll, err)
	}
	if _, err := svc.SetAdminAccess(ctx, domAll, root.UserID, AdminAccess{Domains: []string{"a.example"}}); err != nil {
		t.Fatalf("limit root: %v", err)
	}
	limitedRoot, _ := svc.SessionActor(ctx, secret)
	_, err = svc.SetAdminAccess(ctx, limitedRoot, dom.ID, AdminAccess{Domains: []string{"a.example"}})
	wantKind(t, err, Forbidden)
	wantKind(t, svc.DeleteAdmin(ctx, domAll, dom.ID), Conflict)
	acts, err := svc.Activities(ctx, domAll, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range acts {
		if a.Action == "admin.access" && a.Target == "root@example.org" && a.Detail == "manages a.example" {
			found = true
		}
	}
	if !found {
		t.Fatalf("activity %+v", acts)
	}
	// A domain that goes leaves their list.
	if _, err := svc.store.DeleteMailDomain(ctx, "a.example"); err != nil {
		t.Fatal(err)
	}
	if me, _ := svc.Me(ctx, limitedRoot); me.AllDomains || len(me.Domains) != 0 {
		t.Fatalf("deleted domain kept: %+v", me)
	}
}

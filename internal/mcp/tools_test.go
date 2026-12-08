package mcp

import (
	"context"
	"strings"
	"testing"
)

// TestMailTools: domains, records, mailboxes and aliases.
func TestMailTools(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.write)

	d := run[mailDomainOutput](t, cs, "enable_mail_domain", map[string]any{"domain": "Example.com"}).MailDomain
	if d.Domain != "example.com" || d.DKIMSelector == "" || !d.MayUseAI {
		t.Fatalf("domain: %+v", d)
	}
	run[mailDomainOutput](t, cs, "check_mail_domain", map[string]any{"domain": "example.com"})
	if out := run[mailDomainsOutput](t, cs, "list_mail_domains", nil); len(out.MailDomains) != 1 {
		t.Fatalf("domains: %+v", out)
	}

	recs := run[mailRecordsOutput](t, cs, "get_mail_records", map[string]any{"domain": "example.com"})
	kinds := map[string]mailRecordInfo{}
	for _, r := range recs.Records {
		kinds[r.Kind] = r
	}
	if recs.MailHost != "mail.example.net" || kinds["mx"].Want == "" || kinds["dkim"].Status != "missing" || recs.Note == "" ||
		!strings.Contains(recs.ZoneFile, "_domainkey") || !strings.Contains(recs.AgentInstructions, "example.com") {
		t.Fatalf("records: %+v", recs)
	}
	run[mailStatusOutput](t, cs, "get_mail_status", nil)
	if tr := run[mailTrafficOutput](t, cs, "get_mail_traffic", map[string]any{"range": "7d"}); tr.Range != "7d" || len(tr.Series) != 168 ||
		tr.Totals.Received != 5 || tr.Series[167].Received != 5 || tr.Series[167].At == "" {
		t.Fatalf("traffic: %+v", tr.Totals)
	}
	if h := run[mailHealthOutput](t, cs, "get_mail_health", nil); len(h.Checks) == 0 {
		t.Fatalf("health: %+v", h)
	}

	// A personal mailbox gets a password nobody knows; a shared one none.
	m := run[createdMailboxOutput](t, cs, "create_mailbox", map[string]any{"domain": "example.com", "local_part": "Anna", "display_name": "Anna"})
	if m.Mailbox.Address != "anna@example.com" || m.Mailbox.Kind != "personal" || !m.NeedsPassword {
		t.Fatalf("mailbox: %+v", m)
	}
	shared := run[createdMailboxOutput](t, cs, "create_mailbox", map[string]any{"domain": "example.com", "local_part": "info", "kind": "shared"})
	if shared.Mailbox.Kind != "shared" || shared.NeedsPassword {
		t.Fatalf("shared: %+v", shared)
	}
	if out := run[mailboxesOutput](t, cs, "list_mailboxes", map[string]any{"domain": "example.com"}); len(out.Mailboxes) != 2 {
		t.Fatalf("mailboxes: %+v", out)
	}
	q := int64(1 << 30)
	if got := run[mailboxOutput](t, cs, "set_mailbox_limits", map[string]any{"id": m.Mailbox.ID, "quota_bytes": q}); got.Mailbox.QuotaBytes != q {
		t.Fatalf("limits: %+v", got)
	}
	run[mailboxOutput](t, cs, "get_mailbox", map[string]any{"id": m.Mailbox.ID})
	if s := run[mailboxSetupOutput](t, cs, "get_mailbox_setup", map[string]any{"id": m.Mailbox.ID}); s.Server != "mail.example.net" || s.IMAPPort == 0 {
		t.Fatalf("setup: %+v", s)
	}

	a := run[aliasOutput](t, cs, "set_mail_alias", map[string]any{"domain": "example.com", "local_part": "sales", "targets": []string{"anna@example.com"},
		"sender_policy": "organisation"})
	if a.Alias.Address != "sales@example.com" || a.Alias.SenderPolicy != "organisation" {
		t.Fatalf("alias: %+v", a)
	}
	a = run[aliasOutput](t, cs, "set_mail_alias", map[string]any{"id": a.Alias.ID, "local_part": "sales", "targets": []string{"anna@example.com", "info@example.com"}})
	if len(a.Alias.Targets) != 2 || a.Alias.SenderPolicy != "organisation" {
		t.Fatalf("alias changed: %+v", a)
	}
	// Chosen senders: addresses and domains, normalized; another policy drops them.
	a = run[aliasOutput](t, cs, "set_mail_alias", map[string]any{"id": a.Alias.ID, "local_part": "sales", "targets": []string{"anna@example.com"},
		"sender_policy": "chosen", "senders": []string{" CEO@Partner.test ", "@supplier.test", "supplier.test"}})
	if a.Alias.SenderPolicy != "chosen" || strings.Join(a.Alias.Senders, ",") != "ceo@partner.test,supplier.test" {
		t.Fatalf("chosen: %+v", a.Alias)
	}
	if msg := failing(t, cs, "set_mail_alias", map[string]any{"id": a.Alias.ID, "local_part": "sales", "targets": []string{"anna@example.com"},
		"sender_policy": "chosen", "senders": []string{"not an address"}}); !strings.Contains(msg, "neither an e-mail address nor a domain") {
		t.Fatalf("bad sender: %s", msg)
	}
	if msg := failing(t, cs, "set_mail_alias", map[string]any{"id": a.Alias.ID, "local_part": "sales", "targets": []string{"anna@example.com"},
		"sender_policy": "chosen", "senders": []string{}}); !strings.Contains(msg, "at least one address or domain") {
		t.Fatalf("no senders: %s", msg)
	}
	a = run[aliasOutput](t, cs, "set_mail_alias", map[string]any{"id": a.Alias.ID, "local_part": "sales", "targets": []string{"anna@example.com", "info@example.com"},
		"sender_policy": "organisation"})
	if a.Alias.SenderPolicy != "organisation" || len(a.Alias.Senders) != 0 {
		t.Fatalf("back to the organisation: %+v", a.Alias)
	}
	if out := run[aliasesOutput](t, cs, "list_mail_aliases", nil); len(out.Aliases) != 1 {
		t.Fatalf("aliases: %+v", out)
	}

	// Deleting needs the name repeated.
	if msg := failing(t, cs, "delete_mail_alias", map[string]any{"id": a.Alias.ID, "confirm_address": "other@example.com"}); !strings.Contains(msg, "Not deleted") {
		t.Fatalf("alias without confirm: %s", msg)
	}
	run[deletedOutput](t, cs, "delete_mail_alias", map[string]any{"id": a.Alias.ID, "confirm_address": "sales@example.com"})
	failing(t, cs, "delete_mailbox", map[string]any{"id": shared.Mailbox.ID, "confirm_address": "anna@example.com"})
	run[deletedOutput](t, cs, "delete_mailbox", map[string]any{"id": shared.Mailbox.ID, "confirm_address": "info@example.com"})
	failing(t, cs, "delete_mail_domain", map[string]any{"domain": "example.com", "confirm_domain": "example.org"})
	if out := run[deletedOutput](t, cs, "delete_mail_domain", map[string]any{"domain": "example.com", "confirm_domain": "example.com"}); out.Deleted != "example.com" {
		t.Fatalf("deleted: %+v", out)
	}

	// The activity log names the token.
	acts := run[activityOutput](t, cs, "list_activity", map[string]any{"limit": 50})
	found := false
	for _, a := range acts.Entries {
		if a.Action == "mail.mailbox.create" && strings.Contains(a.Actor, "via token write token") {
			found = true
		}
	}
	if !found {
		t.Fatalf("activity: %+v", acts)
	}
}

// TestAccountTools: organisations, display names, app passwords, AI access
// and sharing.
func TestAccountTools(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.write)
	run[mailDomainOutput](t, cs, "enable_mail_domain", map[string]any{"domain": "example.com"})
	anna := run[createdMailboxOutput](t, cs, "create_mailbox", map[string]any{"domain": "example.com", "local_part": "anna"}).Mailbox
	team := run[createdMailboxOutput](t, cs, "create_mailbox", map[string]any{"domain": "example.com", "local_part": "team", "kind": "shared"}).Mailbox

	o := run[organisationOutput](t, cs, "set_mail_organisation", map[string]any{"name": "Example"}).Organisation
	o = run[organisationOutput](t, cs, "set_mail_organisation", map[string]any{"id": o.ID, "name": "Example Ltd"}).Organisation
	if o.Name != "Example Ltd" {
		t.Fatalf("org: %+v", o)
	}
	if d := run[mailDomainOutput](t, cs, "set_mail_domain_organisation", map[string]any{"domain": "example.com", "organisation": o.ID}); d.MailDomain.OrganisationID != o.ID {
		t.Fatalf("domain org: %+v", d)
	}
	if out := run[organisationsOutput](t, cs, "list_mail_organisations", nil); len(out.Organisations) != 1 || len(out.Organisations[0].Domains) != 1 {
		t.Fatalf("orgs: %+v", out)
	}

	if m := run[mailboxOutput](t, cs, "set_mailbox_display_name", map[string]any{"id": anna.ID, "display_name": "Anna Example"}); m.Mailbox.DisplayName != "Anna Example" {
		t.Fatalf("display name: %+v", m)
	}

	// Sharing.
	m := run[mailboxOutput](t, cs, "set_mailbox_access", map[string]any{"id": team.ID, "address": "anna@example.com", "rights": []string{"read", "send-as"}})
	if len(m.Mailbox.SharedWith) != 1 || m.Mailbox.SharedWith[0].Address != "anna@example.com" {
		t.Fatalf("access: %+v", m)
	}
	m = run[mailboxOutput](t, cs, "remove_mailbox_access", map[string]any{"id": team.ID, "grantee_id": anna.ID})
	if len(m.Mailbox.SharedWith) != 0 {
		t.Fatalf("access removed: %+v", m)
	}
	if m := run[mailboxOutput](t, cs, "set_mailbox_kind", map[string]any{"id": team.ID, "keep_sent_copy": true}); !m.Mailbox.KeepSentCopy {
		t.Fatalf("keep sent: %+v", m)
	}
	if msg := failing(t, cs, "set_mailbox_kind", map[string]any{"id": team.ID, "kind": "personal"}); !strings.Contains(msg, "web interface") {
		t.Fatalf("personal: %s", msg)
	}

	// Own name for mail programs.
	if d := run[mailDomainOutput](t, cs, "set_mail_domain_client_host", map[string]any{"domain": "example.com", "name": "mail.example.com", "record": "cname"}); d.MailDomain.ClientHost != "mail.example.com" || d.MailDomain.ClientHostRecord != "cname" {
		t.Fatalf("client host: %+v", d)
	}
	if d := run[mailDomainOutput](t, cs, "set_mail_domain_client_host", map[string]any{"domain": "example.com", "name": ""}); d.MailDomain.ClientHost != "" {
		t.Fatalf("client host removed: %+v", d)
	}

	// AI access.
	if d := run[mailDomainOutput](t, cs, "set_mail_domain_ai_access", map[string]any{"domain": "example.com", "allowed": false}); d.MailDomain.MayUseAI {
		t.Fatalf("domain ai: %+v", d)
	}
	if m := run[mailboxOutput](t, cs, "set_mailbox_ai_access", map[string]any{"id": anna.ID, "allowed": false}); m.Mailbox.MayUseAI {
		t.Fatalf("mailbox ai: %+v", m)
	}

	// App passwords: made in the web interface, listed and revoked here.
	ap, err := e.svc.CreateAppPassword(context.Background(), e.admin, anna.ID, "phone", false)
	if err != nil {
		t.Fatal(err)
	}
	list := run[appPasswordsOutput](t, cs, "list_mailbox_app_passwords", map[string]any{"id": anna.ID})
	if len(list.AppPasswords) != 1 || list.AppPasswords[0].Name != "phone" {
		t.Fatalf("app passwords: %+v", list)
	}
	if out := run[revokedOutput](t, cs, "revoke_mailbox_app_password", map[string]any{"id": anna.ID, "app_password_id": ap.ID}); out.Revoked != "phone" {
		t.Fatalf("revoke: %+v", out)
	}
	if list := run[appPasswordsOutput](t, cs, "list_mailbox_app_passwords", map[string]any{"id": anna.ID}); len(list.AppPasswords) != 0 {
		t.Fatalf("after revoke: %+v", list)
	}

	failing(t, cs, "delete_mail_organisation", map[string]any{"id": o.ID, "confirm_name": "Example"})
	run[deletedOutput](t, cs, "delete_mail_organisation", map[string]any{"id": o.ID, "confirm_name": "Example Ltd"})
}

// TestRulesTools: out-of-office and forwarding set by an administrator.
func TestRulesTools(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.write)
	run[mailDomainOutput](t, cs, "enable_mail_domain", map[string]any{"domain": "example.com"})
	anna := run[createdMailboxOutput](t, cs, "create_mailbox", map[string]any{"domain": "example.com", "local_part": "anna"}).Mailbox

	r := run[mailboxRulesOutput](t, cs, "set_mailbox_out_of_office", map[string]any{"id": anna.ID, "text": "Away until Monday.", "end": "2099-01-01"})
	if !r.OutOfOffice.Enabled || r.OutOfOffice.Text != "Away until Monday." || r.OutOfOffice.SetBy == "" || strings.Contains(r.OutOfOffice.SetBy, "@") {
		t.Fatalf("out of office: %+v", r)
	}
	if r := run[mailboxRulesOutput](t, cs, "get_mailbox_rules", map[string]any{"id": anna.ID}); !r.OutOfOffice.On {
		t.Fatalf("rules: %+v", r)
	}
	if r := run[mailboxRulesOutput](t, cs, "clear_mailbox_out_of_office", map[string]any{"id": anna.ID}); r.OutOfOffice.Enabled {
		t.Fatalf("cleared: %+v", r)
	}

	r = run[mailboxRulesOutput](t, cs, "set_mailbox_forwarding", map[string]any{"id": anna.ID, "to": "anna@example.org", "keep_copy": true})
	if !r.Forwarding.Enabled || r.Forwarding.To != "anna@example.org" || !r.Forwarding.KeepCopy {
		t.Fatalf("forwarding: %+v", r)
	}
	run[mailboxRulesOutput](t, cs, "clear_mailbox_forwarding", map[string]any{"id": anna.ID})
	if r := run[mailboxRulesOutput](t, cs, "set_mailbox_may_forward", map[string]any{"id": anna.ID, "allowed": false}); r.MayForward {
		t.Fatalf("may forward: %+v", r)
	}
	failing(t, cs, "set_mailbox_forwarding", map[string]any{"id": anna.ID, "to": "anna@example.org"})
}

// TestServerTools: settings and the activity log.
func TestServerTools(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.write)
	s := run[settingsOutput](t, cs, "get_settings", nil)
	if s.MailHost != "mail.example.net" {
		t.Fatalf("settings: %+v", s)
	}
	// The version, also with a token that can only read.
	if u := run[updateStatusOutput](t, e.connect(t, e.read), "get_update_status", nil); u.Version != "dev" || !u.Development || u.Available || u.Method != "manual" {
		t.Fatalf("update status: %+v", u)
	}
	s = run[settingsOutput](t, cs, "update_settings", map[string]any{"postmaster_address": "Hostmaster@Example.org", "mail_greylisting": true})
	if s.PostmasterAddress != "hostmaster@example.org" || !s.MailGreylisting || s.MailHost != "mail.example.net" {
		t.Fatalf("updated: %+v", s)
	}
	if msg := failing(t, cs, "update_settings", map[string]any{"postmaster_address": "not an address"}); !strings.Contains(msg, "not a valid") {
		t.Fatalf("invalid: %s", msg)
	}
	acts := run[activityOutput](t, cs, "list_activity", map[string]any{"limit": 5})
	if len(acts.Entries) == 0 || acts.Entries[0].Action != "settings.update" {
		t.Fatalf("activity: %+v", acts)
	}
}

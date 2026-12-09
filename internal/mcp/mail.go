package mcp

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ownlabs-dev/ownmail/internal/control"
	mailconfig "github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// Mail domains, mailboxes, aliases, the records to enter and imports.
// There is deliberately no tool that takes or returns a mailbox password:
// a personal mailbox made here gets a random password nobody knows, and
// its password is set in the web interface. For the same reason importing
// mail (it takes another account's password) and exporting a mailbox (it
// reads all its mail) are not offered; programs may list and cancel
// imports. Nothing here writes DNS records: OwnMail never changes DNS.

type mailDomainInfo struct {
	Domain           string `json:"domain" jsonschema:"the mail domain"`
	Active           bool   `json:"active" jsonschema:"whether mail is received for the domain; it becomes active once its MX record points to the mail server"`
	Problem          string `json:"problem" jsonschema:"why the domain is not active yet; empty when active"`
	CheckedAt        string `json:"checked_at" jsonschema:"when the MX record was last looked at, RFC 3339 (UTC); empty if never"`
	Mailboxes        int    `json:"mailboxes" jsonschema:"number of mailboxes"`
	Aliases          int    `json:"aliases" jsonschema:"number of aliases"`
	DKIMSelector     string `json:"dkim_selector" jsonschema:"DKIM selector; the DKIM record is entered as TXT at <selector>._domainkey.<domain> (get_mail_records lists it)"`
	DKIMRecord       string `json:"dkim_record" jsonschema:"value of the DKIM TXT record"`
	CreatedAt        string `json:"created_at" jsonschema:"when e-mail was enabled, RFC 3339 (UTC)"`
	Organisation     string `json:"organisation,omitempty" jsonschema:"name of the organisation the domain belongs to; empty when it stands alone"`
	OrganisationID   string `json:"organisation_id,omitempty" jsonschema:"id of that organisation"`
	MayUseAI         bool   `json:"may_use_ai" jsonschema:"whether the domain's mailboxes may be used from AI programs (set_mail_domain_ai_access); when false no mailbox of the domain may, whatever its own may_use_ai says"`
	ClientHost       string `json:"client_host,omitempty" jsonschema:"the domain's own name for mail programs (set_mail_domain_client_host); empty when they use the mail server's name"`
	ClientHostRecord string `json:"client_host_record,omitempty" jsonschema:"how that name points to the server: cname (to the mail server's name) or address (A/AAAA with the server's addresses)"`
	ClientHostInUse  bool   `json:"client_host_in_use,omitempty" jsonschema:"true once the name has a valid certificate and mail programs are told to use it; until then they get the mail server's name"`
	AddSignature     bool   `json:"add_signature" jsonschema:"whether each mailbox's signature is added to mail sent from the domain to outside addresses, also from mail programs (set_mail_domain_signature)"`
	PlusAddressing   bool   `json:"plus_addressing" jsonschema:"whether mail to name+anything@ of the domain reaches name@ when that whole address is not set up itself (set_mail_domain_plus_addressing); true by default"`
	Relay            string `json:"relay,omitempty" jsonschema:"host:port of the server the domain's mail to other servers goes through instead of the server's own setting; empty when the domain has none. Set in the web interface only, by a person signed in with a password"`
}

func mailDomainInfoOf(d control.MailDomain) mailDomainInfo {
	v := mailDomainInfo{
		Domain: d.Domain, Active: d.Active, Problem: d.Problem, CheckedAt: rfc3339(d.CheckedAt),
		Mailboxes: d.Mailboxes, Aliases: d.Aliases, DKIMSelector: d.DKIMSelector, DKIMRecord: d.DKIMRecord,
		CreatedAt: stamp(d.CreatedAt), MayUseAI: d.MayUseAI, AddSignature: d.AddSignature,
		PlusAddressing: d.PlusAddressing,
	}
	if o := d.Organisation; o != nil {
		v.Organisation, v.OrganisationID = o.Name, o.ID
	}
	if h := d.ClientHost; h != nil {
		v.ClientHost, v.ClientHostRecord, v.ClientHostInUse = h.Name, h.Record, h.InUse
	}
	if r := d.Relay; r != nil {
		v.Relay = net.JoinHostPort(r.Host, strconv.Itoa(r.Port))
	}
	return v
}

type mailboxInfo struct {
	ID               string              `json:"id" jsonschema:"mailbox id; the other mailbox tools take it"`
	Address          string              `json:"address" jsonschema:"the mailbox's e-mail address, also its user name in mail programs"`
	DisplayName      string              `json:"display_name" jsonschema:"name shown as sender and in address books; may be empty"`
	AppPasswordsOnly bool                `json:"app_passwords_only" jsonschema:"whether mail programs can sign in only with app passwords (set in the web interface)"`
	QuotaBytes       int64               `json:"quota_bytes" jsonschema:"most mail the mailbox may store, in bytes; 0 means no limit"`
	SendPerHour      int                 `json:"send_per_hour" jsonschema:"most messages it may send per hour"`
	SendPerDay       int                 `json:"send_per_day" jsonschema:"most messages it may send per day"`
	UsedBytes        *int64              `json:"used_bytes,omitempty" jsonschema:"mail stored now, in bytes; missing if the mail server could not be asked"`
	Messages         *int                `json:"messages,omitempty" jsonschema:"number of stored messages; missing if the mail server could not be asked"`
	Blocked          bool                `json:"blocked" jsonschema:"whether the mail server stopped the mailbox from sending (unblock_mailbox lifts it)"`
	BlockReason      string              `json:"block_reason,omitempty" jsonschema:"why it was blocked"`
	OutOfOffice      bool                `json:"out_of_office" jsonschema:"whether an out-of-office reply is being sent now"`
	NearlyFull       bool                `json:"nearly_full" jsonschema:"whether the mailbox uses at least 90 % of its quota (never without a quota); it gets one mail telling it so"`
	CreatedAt        string              `json:"created_at" jsonschema:"when the mailbox was created, RFC 3339 (UTC)"`
	Kind             string              `json:"kind" jsonschema:"personal (a person signs in to it), shared (nobody signs in; people with access use it with their own mailbox) or resource (a room or equipment whose calendar answers invitations by itself)"`
	Booking          *bookingInfo        `json:"booking,omitempty" jsonschema:"resources only: who may book it and how its calendar answers (set_resource_booking)"`
	KeepSentCopy     bool                `json:"keep_sent_copy" jsonschema:"shared mailboxes: whether mail sent for it is also kept in its Sent folder"`
	SharedWith       []mailboxAccessInfo `json:"shared_with" jsonschema:"mailboxes that have access to this one and what they may do"`
	AccessTo         []mailboxAccessInfo `json:"access_to" jsonschema:"mailboxes this one has access to and what it may do there"`
	SharedWithGroups []groupAccessInfo   `json:"shared_with_groups" jsonschema:"distribution groups whose members have access to this one, also through groups inside them, and what they may do"`
	MayUseAI         bool                `json:"may_use_ai" jsonschema:"whether the mailbox may be used from AI programs (set_mailbox_ai_access); it also needs may_use_ai of its mail domain"`
}

type mailboxAccessInfo struct {
	MailboxID string   `json:"mailbox_id" jsonschema:"id of the other mailbox"`
	Address   string   `json:"address" jsonschema:"address of the other mailbox"`
	Rights    []string `json:"rights" jsonschema:"read, write, manage, send-as, send-on-behalf"`
	Active    bool     `json:"active" jsonschema:"false when the access does not count because the two mailboxes are no longer in the same organisation"`
}

type groupAccessInfo struct {
	GroupID string   `json:"group_id" jsonschema:"id of the group (an alias)"`
	Address string   `json:"address" jsonschema:"address of the group"`
	Rights  []string `json:"rights" jsonschema:"read, write, manage, send-as, send-on-behalf"`
	Active  bool     `json:"active" jsonschema:"false when the access does not count because the group is no longer in the mailbox's organisation"`
}

func mailboxInfoOf(m control.Mailbox) mailboxInfo {
	v := mailboxInfo{
		ID: m.ID, Address: m.Address, DisplayName: m.DisplayName, AppPasswordsOnly: m.AppPasswordsOnly, QuotaBytes: m.QuotaBytes,
		SendPerHour: m.SendPerHour, SendPerDay: m.SendPerDay, CreatedAt: stamp(m.CreatedAt),
		Kind: m.Kind, KeepSentCopy: m.KeepSentCopy, SharedWith: []mailboxAccessInfo{}, AccessTo: []mailboxAccessInfo{}, SharedWithGroups: []groupAccessInfo{},
		MayUseAI: m.MayUseAI,
	}
	for _, g := range m.SharedWith {
		v.SharedWith = append(v.SharedWith, mailboxAccessInfo{MailboxID: g.MailboxID, Address: g.Address, Rights: g.Rights, Active: g.Active})
	}
	for _, g := range m.SharedWithGroups {
		v.SharedWithGroups = append(v.SharedWithGroups, groupAccessInfo{GroupID: g.GroupID, Address: g.Address, Rights: g.Rights, Active: g.Active})
	}
	for _, g := range m.AccessTo {
		v.AccessTo = append(v.AccessTo, mailboxAccessInfo{MailboxID: g.MailboxID, Address: g.Address, Rights: g.Rights, Active: g.Active})
	}
	if b := m.Booking; b != nil {
		bi := &bookingInfo{Type: b.Type, Auto: b.Auto, Bookers: []string{}, WindowDays: b.WindowDays, MaxMinutes: b.MaxMinutes,
			MaxBookedMinutes: b.MaxBookedMinutes, Capacity: b.Capacity}
		for _, x := range b.Bookers {
			bi.Bookers = append(bi.Bookers, x.Address)
		}
		v.Booking = bi
	}
	if u := m.Usage; u != nil {
		used, n := u.UsedBytes, u.Messages
		v.UsedBytes, v.Messages, v.Blocked, v.BlockReason, v.OutOfOffice, v.NearlyFull = &used, &n, u.Blocked, u.BlockedReason, u.OutOfOffice, u.NearlyFull
	}
	return v
}

type mailAliasInfo struct {
	ID                string   `json:"id" jsonschema:"alias id; pass it to set_mail_alias to change the alias or to delete_mail_alias"`
	Address           string   `json:"address" jsonschema:"the alias address; *@domain is the catch-all for every address of the domain without a mailbox or alias"`
	CatchAll          bool     `json:"catch_all" jsonschema:"whether this is the domain's catch-all"`
	Targets           []string `json:"targets" jsonschema:"addresses mail is delivered to"`
	CreatedAt         string   `json:"created_at" jsonschema:"when the alias was created, RFC 3339 (UTC)"`
	SenderPolicy      string   `json:"sender_policy" jsonschema:"who may write to the address: anyone, organisation (addresses of the domain's organisation), members (the addresses it delivers to) or chosen (the addresses and domains in senders)"`
	Senders           []string `json:"senders" jsonschema:"under the policy chosen: the addresses and domains that may write to the address"`
	HideFromDirectory bool     `json:"hide_from_directory" jsonschema:"whether it is left out of the organisation's address book"`
	Moderators        []string `json:"moderators" jsonschema:"mailboxes that decide on mail the sender policy refuses: it waits for them instead of being refused"`
}

func mailAliasInfoOf(a control.MailAlias) mailAliasInfo {
	return mailAliasInfo{ID: a.ID, Address: a.Address, CatchAll: a.CatchAll, Targets: a.Targets,
		CreatedAt: stamp(a.CreatedAt), SenderPolicy: a.SenderPolicy, Senders: a.Senders, HideFromDirectory: a.HideFromDirectory,
		Moderators: a.Moderators}
}

type mailDomainInput struct {
	Domain string `json:"domain" jsonschema:"the mail domain, e.g. example.com"`
}

type mailDomainOutput struct {
	MailDomain mailDomainInfo `json:"mail_domain"`
}

type mailDomainsOutput struct {
	MailDomains []mailDomainInfo `json:"mail_domains"`
}

type deleteMailDomainInput struct {
	Domain        string `json:"domain" jsonschema:"the mail domain to delete"`
	ConfirmDomain string `json:"confirm_domain" jsonschema:"must repeat domain exactly; confirms that every mailbox of the domain and all its stored mail is deleted"`
}

type listByDomainInput struct {
	Domain string `json:"domain,omitempty" jsonschema:"only this mail domain; leave empty for all"`
}

type mailboxesOutput struct {
	Mailboxes []mailboxInfo `json:"mailboxes"`
}

type mailboxOutput struct {
	Mailbox mailboxInfo `json:"mailbox"`
}

type createMailboxInput struct {
	Domain       string `json:"domain" jsonschema:"the mail domain, e.g. example.com"`
	LocalPart    string `json:"local_part" jsonschema:"the part before the @, e.g. anna; letters, digits and . - _ +"`
	Kind         string `json:"kind,omitempty" jsonschema:"personal (default: a person signs in to it), shared (for example info@ that several people use with their own mailbox; give access with set_mailbox_access) or resource (a room or equipment, when the mail server offers it)"`
	DisplayName  string `json:"display_name,omitempty" jsonschema:"name shown as sender and in address books, at most 64 characters"`
	KeepSentCopy bool   `json:"keep_sent_copy,omitempty" jsonschema:"shared mailboxes only: keep a copy of the mail sent for it in its Sent folder"`
	QuotaBytes   *int64 `json:"quota_bytes,omitempty" jsonschema:"most mail it may store in bytes (at least 1 MiB, 0 for no limit); leave out for the default"`
	SendPerHour  *int   `json:"send_per_hour,omitempty" jsonschema:"most messages per hour; leave out for the default"`
	SendPerDay   *int   `json:"send_per_day,omitempty" jsonschema:"most messages per day; leave out for the default"`
}

type createdMailboxOutput struct {
	Mailbox mailboxInfo `json:"mailbox"`
	// NeedsPassword: personal mailboxes are made with a random password
	// nobody knows.
	NeedsPassword bool `json:"needs_password" jsonschema:"true for a personal mailbox: it has a random password nobody knows; the person can sign in once an administrator sets a password for it in the web interface (passwords never pass through these tools)"`
}

type mailboxLimitsInput struct {
	ID          string `json:"id" jsonschema:"mailbox id from list_mailboxes"`
	QuotaBytes  *int64 `json:"quota_bytes,omitempty" jsonschema:"new quota in bytes (at least 1 MiB, 0 for no limit); leave out to keep it"`
	SendPerHour *int   `json:"send_per_hour,omitempty" jsonschema:"new messages per hour (at least 1); leave out to keep it"`
	SendPerDay  *int   `json:"send_per_day,omitempty" jsonschema:"new messages per day (at least 1); leave out to keep it"`
}

type mailboxIDInput struct {
	ID string `json:"id" jsonschema:"mailbox id from list_mailboxes"`
}

type deleteMailboxInput struct {
	ID             string `json:"id" jsonschema:"mailbox id from list_mailboxes"`
	ConfirmAddress string `json:"confirm_address" jsonschema:"the mailbox's address exactly as shown by list_mailboxes; confirms that the mailbox and all its stored mail is deleted"`
}

type aliasesOutput struct {
	Aliases []mailAliasInfo `json:"aliases"`
}

type aliasOutput struct {
	Alias mailAliasInfo `json:"alias"`
}

type setAliasInput struct {
	ID                string    `json:"id,omitempty" jsonschema:"id of an existing alias to replace; leave empty to create a new alias"`
	Domain            string    `json:"domain,omitempty" jsonschema:"mail domain of a new alias; ignored when id is given (an alias stays in its domain)"`
	LocalPart         string    `json:"local_part" jsonschema:"the part before the @, e.g. sales; * makes the catch-all for every address of the domain without a mailbox or alias"`
	Targets           []string  `json:"targets" jsonschema:"addresses to deliver to: mailboxes here or outside addresses, at most 50"`
	SenderPolicy      *string   `json:"sender_policy,omitempty" jsonschema:"who may write to the address (a distribution group): anyone, organisation, members or chosen (with senders); leave out to keep it (anyone for a new alias). Not for the catch-all"`
	Senders           *[]string `json:"senders,omitempty" jsonschema:"with sender_policy chosen: the addresses (bob@example.org) and domains (example.org, every address of it) that may write to the address, also outside ones, at most 100; leave out to keep them"`
	HideFromDirectory *bool     `json:"hide_from_directory,omitempty" jsonschema:"true leaves the address out of the organisation's address book; leave out to keep it"`
	Moderators        *[]string `json:"moderators,omitempty" jsonschema:"with a sender_policy other than anyone: personal mailboxes of the organisation (addresses, at most 20) that let through or discard mail the policy refuses, which then waits for them (up to 7 days) instead of being refused; the sender is not told. Empty list: refused again. Leave out to keep them"`
}

type deleteAliasInput struct {
	ID             string `json:"id" jsonschema:"alias id from list_mail_aliases"`
	ConfirmAddress string `json:"confirm_address" jsonschema:"the alias's address exactly as shown by list_mail_aliases"`
}

type mailRecordInfo struct {
	Kind     string   `json:"kind" jsonschema:"which record: mx, spf, dkim, dmarc, srv-submissions, srv-imaps, autoconfig, autodiscover, srv-caldav, txt-caldav, srv-carddav or txt-carddav"`
	Type     string   `json:"type" jsonschema:"DNS record type (MX, TXT, SRV, CNAME)"`
	Name     string   `json:"name" jsonschema:"record name relative to the mail domain; @ is the domain itself"`
	FQDN     string   `json:"fqdn" jsonschema:"full record name"`
	Want     string   `json:"want" jsonschema:"the value to enter (for SPF: the existing record with mx added)"`
	TTL      int      `json:"ttl" jsonschema:"suggested time in seconds the record may be kept by others"`
	Found    []string `json:"found" jsonschema:"values the domain's nameservers answer now"`
	Status   string   `json:"status" jsonschema:"ok, missing, different or unknown (the lookup failed)"`
	Note     string   `json:"note" jsonschema:"why the record is not ok, in plain words"`
	Optional bool     `json:"optional" jsonschema:"recommended only: mail works without it (the names mail programs look up to set themselves up)"`
}

type mailRecordsOutput struct {
	Domain   string           `json:"domain" jsonschema:"the mail domain"`
	MailHost string           `json:"mail_host" jsonschema:"the mail server's name"`
	Records  []mailRecordInfo `json:"records" jsonschema:"the records to enter at the domain's DNS provider, checked now"`
	PTR      healthCheckInfo  `json:"ptr" jsonschema:"whether each server address has the mail server's name as reverse name (only the hosting provider can set it)"`
	Note     string           `json:"note" jsonschema:"what to do with the records"`
	ZoneFile string           `json:"zone_file" jsonschema:"the records that are missing or different as a zone file (RFC 1035 master file) for DNS providers that import one; empty when nothing needs to be entered. Some providers replace the whole zone on import"`
	// AgentInstructions is the same text the web interface copies.
	AgentInstructions string `json:"agent_instructions" jsonschema:"step-by-step instructions to enter the records that are missing or different (never deleting other records, changing an existing SPF record instead of adding one, splitting long TXT values, checking with dig); empty when nothing needs to be entered"`
}

type mailStatusOutput struct {
	MailHost           string   `json:"mail_host" jsonschema:"the mail server's name: MX target and the server to enter in mail programs"`
	ServiceSetUp       bool     `json:"service_set_up" jsonschema:"whether the mail service runs; without it domains and mailboxes are only stored"`
	Reachable          bool     `json:"reachable" jsonschema:"whether the mail service answered"`
	InSync             bool     `json:"in_sync" jsonschema:"whether the mail service runs the current settings"`
	Problem            string   `json:"problem" jsonschema:"what is wrong, if anything"`
	Listening          []string `json:"listening" jsonschema:"ports the mail service listens on"`
	NotListening       []string `json:"not_listening" jsonschema:"ports that should listen but do not, with the reason"`
	CertificateExpires string   `json:"certificate_expires" jsonschema:"when the mail server's certificate expires, RFC 3339 (UTC); empty if unknown"`
	QueueLength        int      `json:"queue_length" jsonschema:"messages waiting to be delivered to other servers"`
	IMAPPort           int      `json:"imap_port" jsonschema:"IMAP port for mail programs (TLS)"`
	SMTPPort           int      `json:"smtp_port" jsonschema:"SMTP port for sending from mail programs (TLS)"`
	SMTPStartTLS       int      `json:"smtp_starttls_port" jsonschema:"alternative SMTP port with STARTTLS"`
	DAVURL             string   `json:"dav_url,omitempty" jsonschema:"address for calendar and contacts programs"`
}

type healthCheckInfo struct {
	ID       string   `json:"id" jsonschema:"what was checked, e.g. service, mail_host_dns, mail_host_spf, ptr, outbound_port, certificate, listeners, postmaster, blocklists or self_service"`
	State    string   `json:"state" jsonschema:"ok, warning, error or unknown"`
	Found    []string `json:"found" jsonschema:"what was found"`
	Expected []string `json:"expected" jsonschema:"what was expected"`
	Detail   string   `json:"detail" jsonschema:"explanation and what to do"`
}

func healthCheckOf(c control.MailHealthCheck) healthCheckInfo {
	return healthCheckInfo{ID: c.ID, State: c.State, Found: nonNil(c.Found), Expected: nonNil(c.Expected), Detail: c.Detail}
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

type mailHealthOutput struct {
	MailHost string            `json:"mail_host" jsonschema:"the mail server's name"`
	Checks   []healthCheckInfo `json:"checks"`
}

// addMailTools registers the tools for domains, mailboxes and aliases.
func addMailTools(s *sdk.Server, svc *control.Service) {
	add(s, &sdk.Tool{
		Name:  "get_mail_status",
		Title: "Show the mail server's state",
		Description: "Show whether the mail service runs and is up to date, its ports, the certificate, the queue, the mail " +
			"server's name and the settings for mail programs (server name, ports; the user name is the full e-mail address).",
		Annotations: annotations("Show the mail server's state", true, false, true),
	}, func(ctx context.Context, c call, _ noInput) (mailStatusOutput, error) {
		st, err := svc.MailStatus(ctx, c.actor)
		if err != nil {
			return mailStatusOutput{}, err
		}
		out := mailStatusOutput{
			MailHost: st.MailHost, ServiceSetUp: st.ServiceSetUp, Reachable: st.Reachable, InSync: st.InSync, Problem: st.Problem,
			Listening: []string{}, NotListening: []string{}, CertificateExpires: rfc3339(st.CertificateExpires), QueueLength: st.QueueLength,
			IMAPPort: st.Client.IMAPPort, SMTPPort: st.Client.SMTPPort, SMTPStartTLS: st.Client.SMTPStartTLS, DAVURL: st.Client.DAVURL,
		}
		for _, l := range st.Listeners {
			if l.Listening {
				out.Listening = append(out.Listening, l.Name+" "+l.Address)
			} else {
				out.NotListening = append(out.NotListening, strings.TrimSpace(l.Name+" "+l.Address+": "+l.Error))
			}
		}
		return out, nil
	})

	add(s, &sdk.Tool{
		Name:  "get_mail_health",
		Title: "Check the mail server's health",
		Description: "Check what decides whether mail from this server is accepted elsewhere: the mail service runs, the mail " +
			"server's name points here and has an SPF record, each server address has it as reverse name (PTR), outgoing " +
			"port 25 works, the certificate is valid, every port listens, postmaster mail has somewhere to go and no blocklist " +
			"refused this server's queries recently. Each check says what to do; DNS records are entered by the user at their " +
			"DNS provider.",
		Annotations: annotations("Check the mail server's health", true, false, true),
	}, func(ctx context.Context, c call, _ noInput) (mailHealthOutput, error) {
		h, err := svc.MailHealth(ctx, c.actor)
		if err != nil {
			return mailHealthOutput{}, err
		}
		out := mailHealthOutput{MailHost: h.MailHost, Checks: []healthCheckInfo{}}
		for _, x := range h.Checks {
			out.Checks = append(out.Checks, healthCheckOf(x))
		}
		return out, nil
	})

	add(s, &sdk.Tool{
		Name:  "get_mail_records",
		Title: "Show the DNS records of a mail domain",
		Description: "List the DNS records a mail domain needs (MX, SPF, DKIM, DMARC, the mail server's addresses and SPF), plus the " +
			"optional ones that let mail, calendar and contacts programs set themselves up (SRV records, autoconfig, " +
			"autodiscover), and check each live against what the domain's " +
			"nameservers answer now. OwnMail never changes DNS: tell the user exactly what to enter at their DNS provider " +
			"(type, name, value), then call it again to check. zone_file and agent_instructions hold only the records that " +
			"need a change, ready to import or to follow.",
		Annotations: annotations("Show the DNS records of a mail domain", true, false, true),
	}, func(ctx context.Context, c call, in mailDomainInput) (mailRecordsOutput, error) {
		r, err := svc.MailRecords(ctx, c.actor, in.Domain)
		if err != nil {
			return mailRecordsOutput{}, err
		}
		out := mailRecordsOutput{Domain: r.Domain, MailHost: r.MailHost, Records: []mailRecordInfo{}, PTR: healthCheckOf(r.PTR), Note: r.ApplyNote,
			ZoneFile: r.ZoneFile, AgentInstructions: r.AgentInstructions}
		for _, x := range r.Records {
			out.Records = append(out.Records, mailRecordInfo{Kind: x.Kind, Type: x.Type, Name: x.Name, FQDN: x.FQDN, Want: x.Want, TTL: x.TTL,
				Found: nonNil(x.Found), Status: x.Status, Note: x.Note, Optional: x.Optional})
		}
		return out, nil
	})

	add(s, &sdk.Tool{
		Name:        "list_mail_domains",
		Title:       "List mail domains",
		Description: "List the domains with e-mail, with whether each is active (receives mail) and why not.",
		Annotations: annotations("List mail domains", true, false, true),
	}, func(ctx context.Context, c call, _ noInput) (mailDomainsOutput, error) {
		list, err := svc.MailDomains(ctx, c.actor)
		if err != nil {
			return mailDomainsOutput{}, err
		}
		out := mailDomainsOutput{MailDomains: []mailDomainInfo{}}
		for _, d := range list {
			out.MailDomains = append(out.MailDomains, mailDomainInfoOf(d))
		}
		return out, nil
	})

	add(s, &sdk.Tool{
		Name:  "enable_mail_domain",
		Title: "Add a mail domain",
		Description: "Enable e-mail for a domain. It receives mail only once its MX record points to the mail server; until " +
			"then it is listed as not active with the reason. Afterwards show the user the records from get_mail_records.",
		Annotations: annotations("Add a mail domain", false, false, false),
	}, func(ctx context.Context, c call, in mailDomainInput) (mailDomainOutput, error) {
		d, err := svc.EnableMailDomain(ctx, c.actor, in.Domain)
		return mailDomainOutput{mailDomainInfoOf(d)}, err
	})

	add(s, &sdk.Tool{
		Name:  "check_mail_domain",
		Title: "Check a mail domain",
		Description: "Look at a mail domain's MX record now and activate the domain if it points to the mail server. Use it " +
			"after the user changed the MX record. Returns the domain with its state.",
		Annotations: annotations("Check a mail domain", false, false, true),
	}, func(ctx context.Context, c call, in mailDomainInput) (mailDomainOutput, error) {
		d, err := svc.CheckMailDomain(ctx, c.actor, in.Domain)
		return mailDomainOutput{mailDomainInfoOf(d)}, err
	})

	add(s, &sdk.Tool{
		Name:  "activate_mail_domain",
		Title: "Receive mail for a domain now",
		Description: "Make a domain receive mail without waiting for its MX record to point here: only for setups the check " +
			"cannot see (a gateway in front of the server, split DNS). Only call it when the user asked for it.",
		Annotations: annotations("Receive mail for a domain now", false, false, true),
	}, func(ctx context.Context, c call, in mailDomainInput) (mailDomainOutput, error) {
		d, err := svc.ActivateMailDomain(ctx, c.actor, in.Domain)
		return mailDomainOutput{mailDomainInfoOf(d)}, err
	})

	add(s, &sdk.Tool{
		Name:  "delete_mail_domain",
		Title: "Delete a mail domain",
		Description: "Turn off e-mail for a domain: every mailbox and alias of it and all stored mail are deleted. This cannot " +
			"be undone. Only call it when the user clearly asked for it, and repeat the domain in confirm_domain.",
		Annotations: annotations("Delete a mail domain", false, true, false),
	}, func(ctx context.Context, c call, in deleteMailDomainInput) (deletedOutput, error) {
		if err := svc.DeleteMailDomain(ctx, c.actor, in.Domain, in.ConfirmDomain); err != nil {
			return deletedOutput{}, err
		}
		return deletedOutput{Deleted: strings.ToLower(strings.TrimSpace(in.Domain))}, nil
	})

	add(s, &sdk.Tool{
		Name:        "list_mailboxes",
		Title:       "List mailboxes",
		Description: "List the mailboxes (of one mail domain, or all), with kind, quota, send limits, usage, whether sending is blocked and who has access to what.",
		Annotations: annotations("List mailboxes", true, false, true),
	}, func(ctx context.Context, c call, in listByDomainInput) (mailboxesOutput, error) {
		list, err := svc.Mailboxes(ctx, c.actor, in.Domain)
		if err != nil {
			return mailboxesOutput{}, err
		}
		out := mailboxesOutput{Mailboxes: []mailboxInfo{}}
		for _, m := range list {
			out.Mailboxes = append(out.Mailboxes, mailboxInfoOf(m))
		}
		return out, nil
	})

	add(s, &sdk.Tool{
		Name:  "create_mailbox",
		Title: "Create a mailbox",
		Description: "Create a mailbox in a mail domain: personal (a person signs in), shared (several people use it with their " +
			"own mailbox) or a room or equipment. A personal mailbox gets a random password nobody knows: tell the user to set " +
			"its password in the web interface before the person can sign in. Returns the mailbox.",
		Annotations: annotations("Create a mailbox", false, false, false),
	}, func(ctx context.Context, c call, in createMailboxInput) (createdMailboxOutput, error) {
		kind := strings.ToLower(strings.TrimSpace(in.Kind))
		mi := control.MailboxInput{LocalPart: in.LocalPart, Kind: kind, KeepSentCopy: in.KeepSentCopy, DisplayName: in.DisplayName,
			QuotaBytes: in.QuotaBytes, SendPerHour: in.SendPerHour, SendPerDay: in.SendPerDay}
		personal := kind == "" || kind == mailconfig.KindPersonal
		// A personal mailbox gets a random password that is never shown;
		// a person sets the real one in the web interface.
		m, err := svc.CreateMailboxWithRandomPassword(ctx, c.actor, in.Domain, mi)
		return createdMailboxOutput{Mailbox: mailboxInfoOf(m), NeedsPassword: personal}, err
	})

	add(s, &sdk.Tool{
		Name:        "get_mailbox",
		Title:       "Show a mailbox",
		Description: "Show one mailbox with its usage, limits, kind and who has access to it.",
		Annotations: annotations("Show a mailbox", true, false, true),
	}, func(ctx context.Context, c call, in mailboxIDInput) (mailboxOutput, error) {
		m, err := svc.MailboxOf(ctx, c.actor, in.ID)
		return mailboxOutput{mailboxInfoOf(m)}, err
	})

	add(s, &sdk.Tool{
		Name:        "set_mailbox_limits",
		Title:       "Change a mailbox's limits",
		Description: "Change the quota and send limits of a mailbox. Returns the mailbox.",
		Annotations: annotations("Change a mailbox's limits", false, false, true),
	}, func(ctx context.Context, c call, in mailboxLimitsInput) (mailboxOutput, error) {
		m, err := svc.SetMailboxLimits(ctx, c.actor, in.ID, control.MailboxLimits{QuotaBytes: in.QuotaBytes, SendPerHour: in.SendPerHour, SendPerDay: in.SendPerDay})
		return mailboxOutput{mailboxInfoOf(m)}, err
	})

	add(s, &sdk.Tool{
		Name:        "unblock_mailbox",
		Title:       "Let a blocked mailbox send again",
		Description: "Lift the sending block the mail server put on a mailbox (it sent too much or was reported). Check why it was blocked first.",
		Annotations: annotations("Let a blocked mailbox send again", false, false, true),
	}, func(ctx context.Context, c call, in mailboxIDInput) (mailboxOutput, error) {
		if err := svc.UnblockMailbox(ctx, c.actor, in.ID); err != nil {
			return mailboxOutput{}, err
		}
		m, err := svc.MailboxOf(ctx, c.actor, in.ID)
		return mailboxOutput{mailboxInfoOf(m)}, err
	})

	add(s, &sdk.Tool{
		Name:  "delete_mailbox",
		Title: "Delete a mailbox",
		Description: "Delete a mailbox and all mail, calendars and contacts stored in it. This cannot be undone. Only call it " +
			"when the user clearly asked for it, and repeat the mailbox's address in confirm_address.",
		Annotations: annotations("Delete a mailbox", false, true, false),
	}, func(ctx context.Context, c call, in deleteMailboxInput) (deletedOutput, error) {
		m, err := svc.MailboxOf(ctx, c.actor, in.ID)
		if err != nil {
			return deletedOutput{}, err
		}
		if !sameName(in.ConfirmAddress, m.Address) {
			return deletedOutput{}, plainError(fmt.Sprintf("not deleted: confirm_address %q does not match the mailbox's address %q; repeat it exactly to delete the mailbox", in.ConfirmAddress, m.Address))
		}
		if err := svc.DeleteMailbox(ctx, c.actor, in.ID); err != nil {
			return deletedOutput{}, err
		}
		return deletedOutput{Deleted: m.Address}, nil
	})

	add(s, &sdk.Tool{
		Name:        "list_mail_aliases",
		Title:       "List mail aliases",
		Description: "List the aliases (of one mail domain, or all): addresses that deliver to other addresses, including distribution groups and catch-alls.",
		Annotations: annotations("List mail aliases", true, false, true),
	}, func(ctx context.Context, c call, in listByDomainInput) (aliasesOutput, error) {
		list, err := svc.MailAliases(ctx, c.actor, in.Domain)
		if err != nil {
			return aliasesOutput{}, err
		}
		out := aliasesOutput{Aliases: []mailAliasInfo{}}
		for _, a := range list {
			out.Aliases = append(out.Aliases, mailAliasInfoOf(a))
		}
		return out, nil
	})

	add(s, &sdk.Tool{
		Name:  "set_mail_alias",
		Title: "Create or change a mail alias",
		Description: "Create an alias that delivers mail for an address of a mail domain to other addresses (mailboxes here " +
			"or outside), or replace an existing one when id is given. An address is either a mailbox or an alias. " +
			"Local part * makes the domain's catch-all. Returns the saved alias.",
		Annotations: annotations("Create or change a mail alias", false, true, false),
	}, func(ctx context.Context, c call, in setAliasInput) (aliasOutput, error) {
		var a control.MailAlias
		var err error
		g := control.AliasGroup{}
		if in.ID != "" {
			cur, err := svc.MailAliasOf(ctx, c.actor, in.ID)
			if err != nil {
				return aliasOutput{}, err
			}
			g = control.AliasGroup{SenderPolicy: cur.SenderPolicy, HideFromDirectory: cur.HideFromDirectory, Senders: cur.Senders,
				Moderators: cur.Moderators}
		}
		if in.Moderators != nil {
			g.Moderators = *in.Moderators
		}
		if in.SenderPolicy != nil {
			g.SenderPolicy = *in.SenderPolicy
		}
		if in.Senders != nil {
			g.Senders = *in.Senders
		}
		if in.HideFromDirectory != nil {
			g.HideFromDirectory = *in.HideFromDirectory
		}
		if in.ID != "" {
			a, err = svc.UpdateMailAlias(ctx, c.actor, in.ID, in.LocalPart, in.Targets, g)
		} else {
			a, err = svc.CreateMailAlias(ctx, c.actor, in.Domain, in.LocalPart, in.Targets, g)
		}
		return aliasOutput{mailAliasInfoOf(a)}, err
	})

	add(s, &sdk.Tool{
		Name:  "delete_mail_alias",
		Title: "Delete a mail alias",
		Description: "Delete an alias; mail to its address is then refused (or goes to the catch-all). Only call it when the " +
			"user asked for it, and repeat the alias's address in confirm_address.",
		Annotations: annotations("Delete a mail alias", false, true, false),
	}, func(ctx context.Context, c call, in deleteAliasInput) (deletedOutput, error) {
		a, err := svc.MailAliasOf(ctx, c.actor, in.ID)
		if err != nil {
			return deletedOutput{}, err
		}
		if !sameName(in.ConfirmAddress, a.Address) {
			return deletedOutput{}, plainError(fmt.Sprintf("not deleted: confirm_address %q does not match the alias's address %q; repeat it exactly to delete the alias", in.ConfirmAddress, a.Address))
		}
		if err := svc.DeleteMailAlias(ctx, c.actor, in.ID); err != nil {
			return deletedOutput{}, err
		}
		return deletedOutput{Deleted: a.Address}, nil
	})

	add(s, &sdk.Tool{
		Name:  "list_mail_imports",
		Title: "List a mailbox's imports",
		Description: "List the imports of mail into a mailbox, newest first: where from (another mail account or an uploaded " +
			"file), state and how many messages were copied, skipped as already there or failed. Imports are started in the " +
			"web interface.",
		Annotations: annotations("List a mailbox's imports", true, false, true),
	}, func(ctx context.Context, c call, in mailboxIDInput) (mailImportsOutput, error) {
		js, err := svc.MailImports(ctx, c.actor, in.ID)
		if err != nil {
			return mailImportsOutput{}, err
		}
		out := mailImportsOutput{Imports: []mailImportInfo{}}
		for _, j := range js {
			out.Imports = append(out.Imports, mailImportInfoOf(j))
		}
		return out, nil
	})

	add(s, &sdk.Tool{
		Name:  "cancel_mail_import",
		Title: "Cancel a mail import",
		Description: "Stop an import that has not finished (mail copied so far stays in the mailbox), or remove a finished " +
			"import from the list. Only call it when the user asked for it.",
		Annotations: annotations("Cancel a mail import", false, true, false),
	}, func(ctx context.Context, c call, in mailImportIDInput) (cancelledOutput, error) {
		if err := svc.CancelMailImport(ctx, c.actor, in.ID, in.ImportID); err != nil {
			return cancelledOutput{}, err
		}
		return cancelledOutput{Cancelled: in.ImportID}, nil
	})
}

type mailImportInfo struct {
	ID       string `json:"id" jsonschema:"import id; pass it to cancel_mail_import as import_id"`
	Address  string `json:"address" jsonschema:"the mailbox mail is imported into"`
	Source   string `json:"source" jsonschema:"where the mail comes from: user and server of another account, or the file name"`
	State    string `json:"state" jsonschema:"uploading, checking, ready (waits to be started), waiting, running, paused (continue in the web interface), interrupted (continue in the web interface), done, failed or cancelled"`
	Error    string `json:"error,omitempty" jsonschema:"why it failed or paused"`
	Messages int    `json:"messages" jsonschema:"messages it looks at, once known"`
	Copied   int    `json:"copied" jsonschema:"messages copied"`
	Skipped  int    `json:"skipped" jsonschema:"messages skipped because they were there already"`
	Failed   int    `json:"failed" jsonschema:"messages that could not be copied"`
	Bytes    int64  `json:"bytes" jsonschema:"bytes copied"`
	Created  string `json:"created" jsonschema:"when the import was created, RFC 3339 (UTC)"`
	Finished string `json:"finished,omitempty" jsonschema:"when it ended, RFC 3339 (UTC)"`
}

func mailImportInfoOf(j control.MailImport) mailImportInfo {
	src := j.FileName
	if j.Kind == mailconfig.ImportIMAP {
		src = j.Username + " at " + j.Host
	}
	return mailImportInfo{
		ID: j.ID, Address: j.Address, Source: src, State: j.State, Error: j.Error, Messages: j.Messages,
		Copied: j.Copied, Skipped: j.Skipped, Failed: j.Failed, Bytes: j.Bytes, Created: stamp(j.Created), Finished: stamp(j.Finished),
	}
}

type mailImportsOutput struct {
	Imports []mailImportInfo `json:"imports"`
}

type mailImportIDInput struct {
	ID       string `json:"id" jsonschema:"mailbox id from list_mailboxes"`
	ImportID string `json:"import_id" jsonschema:"import id from list_mail_imports"`
}

type cancelledOutput struct {
	Cancelled string `json:"cancelled" jsonschema:"the import that was cancelled or removed"`
}

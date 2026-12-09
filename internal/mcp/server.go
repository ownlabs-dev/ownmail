package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

// The server's settings, the activity log and how mail programs connect.
// Administrators, access tokens and the password are managed only in the
// web interface (signed in with a password), never through these tools.

type detectedIPInfo struct {
	IP     string `json:"ip" jsonschema:"an address of this machine"`
	Public bool   `json:"public" jsonschema:"whether it is reachable from the internet"`
}

type settingsOutput struct {
	MailHost               string           `json:"mail_host" jsonschema:"the mail server's name (MX target, server name in mail programs)"`
	MailHostLocked         bool             `json:"mail_host_locked" jsonschema:"set when OwnMail was started and cannot be changed here"`
	PostmasterAddress      string           `json:"postmaster_address" jsonschema:"where mail to postmaster@ and abuse@ of every domain goes"`
	ServerIPs              []string         `json:"server_ips" jsonschema:"the public addresses the mail server's name should point to"`
	ServerIPsLocked        bool             `json:"server_ips_locked" jsonschema:"set when OwnMail was started and cannot be changed here"`
	DetectedIPs            []detectedIPInfo `json:"detected_ips" jsonschema:"addresses of this machine, as suggestions"`
	ACMEEmail              string           `json:"acme_email" jsonschema:"address that gets notices about the certificate"`
	ACMEEmailLocked        bool             `json:"acme_email_locked" jsonschema:"set when OwnMail was started and cannot be changed here"`
	TLSMode                string           `json:"tls_mode" jsonschema:"where the certificate comes from: acme (a public certificate authority), internal (self-made) or files"`
	MailBlocklists         []string         `json:"mail_blocklists" jsonschema:"blocklists incoming mail is checked against (access keys hidden); empty means off"`
	MailBlocklistsDefault  bool             `json:"mail_blocklists_default" jsonschema:"whether the default list is used"`
	MailJunkScore          float64          `json:"mail_junk_score" jsonschema:"score from which incoming mail goes to the Junk folder"`
	MailGreylisting        bool             `json:"mail_greylisting" jsonschema:"whether unknown senders are asked to try again later"`
	MailCheckService       string           `json:"mail_check_service" jsonschema:"the checking service that answers test messages of the deliverability check"`
	MailMalwareLists       []string         `json:"mail_malware_lists" jsonschema:"lists of known malware the checksums of attachments are looked up in, of incoming and sent mail: cymru (Team Cymru, free for non-commercial use), spamhaus (needs a paid Spamhaus subscription); empty means none"`
	MailMalwareSpamhausKey bool             `json:"mail_malware_spamhaus_key" jsonschema:"whether the blocklists hold the Spamhaus access key the spamhaus list needs"`
	MailIncomingRelays     []incomingRelay  `json:"mail_incoming_relays" jsonschema:"servers trusted to hand on mail they received for the domains (where incoming port 25 is blocked, or a backup MX); only an admin signed in with a password can change them"`
}

type incomingRelay struct {
	Name     string   `json:"name" jsonschema:"what the relay is called"`
	Networks []string `json:"networks" jsonschema:"addresses or networks it connects from"`
	MXHosts  []string `json:"mx_hosts" jsonschema:"the names the domains' MX records point to for it"`
	Backup   bool     `json:"backup" jsonschema:"whether it is only a backup MX after this server"`
}

func settingsOf(v control.Settings) settingsOutput {
	out := settingsOutput{MailHost: v.MailHost, MailHostLocked: v.MailHostLocked, PostmasterAddress: v.PostmasterAddress,
		ServerIPs: nonNil(v.ServerIPs), ServerIPsLocked: v.ServerIPsLocked, DetectedIPs: []detectedIPInfo{}, ACMEEmail: v.ACMEEmail,
		ACMEEmailLocked: v.ACMEEmailLocked, TLSMode: v.TLSMode, MailBlocklists: nonNil(v.MailBlocklists),
		MailBlocklistsDefault: v.MailBlocklistsDefault, MailJunkScore: v.MailJunkScore, MailGreylisting: v.MailGreylisting,
		MailCheckService: v.MailCheckService, MailMalwareLists: nonNil(v.MailMalwareLists), MailMalwareSpamhausKey: v.MailMalwareSpamhausKey}
	for _, d := range v.DetectedIPs {
		out.DetectedIPs = append(out.DetectedIPs, detectedIPInfo{IP: d.IP, Public: d.Public})
	}
	out.MailIncomingRelays = []incomingRelay{}
	for _, r := range v.MailIncomingRelays {
		out.MailIncomingRelays = append(out.MailIncomingRelays, incomingRelay{Name: r.Name, Networks: nonNil(r.Networks), MXHosts: nonNil(r.MXHosts), Backup: r.Backup})
	}
	return out
}

type updateSettingsInput struct {
	MailHost              *string   `json:"mail_host,omitempty" jsonschema:"new name of the mail server, e.g. mail.example.com; it needs address records pointing here. Leave out to keep it"`
	PostmasterAddress     *string   `json:"postmaster_address,omitempty" jsonschema:"where mail to postmaster@ and abuse@ goes; empty removes it. Leave out to keep it"`
	ServerIPs             *[]string `json:"server_ips,omitempty" jsonschema:"the public addresses of this server; leave out to keep them"`
	ACMEEmail             *string   `json:"acme_email,omitempty" jsonschema:"address for notices about the certificate; empty removes it. Leave out to keep it"`
	MailBlocklistsDefault *bool     `json:"mail_blocklists_default,omitempty" jsonschema:"true returns to the default blocklists"`
	MailBlocklists        *[]string `json:"mail_blocklists,omitempty" jsonschema:"an own list of blocklists; an empty list turns blocklists off"`
	MailJunkScore         *float64  `json:"mail_junk_score,omitempty" jsonschema:"score from which incoming mail goes to the Junk folder"`
	MailGreylisting       *bool     `json:"mail_greylisting,omitempty" jsonschema:"true asks unknown senders to try again later"`
	MailCheckService      *string   `json:"mail_check_service,omitempty" jsonschema:"address of a checking service that answers test messages automatically; empty returns to the default"`
	MailMalwareLists      *[]string `json:"mail_malware_lists,omitempty" jsonschema:"lists of known malware to look attachments up in: cymru (free for non-commercial use only), spamhaus (needs a paid Spamhaus subscription and its access key in the blocklists); an empty list turns them off. Only choose a list the user asked for: their terms apply"`
}

type activityInput struct {
	Limit int `json:"limit,omitempty" jsonschema:"how many entries, newest first, 1 to 500; default 100"`
}

type activityInfo struct {
	At     string `json:"at" jsonschema:"when, RFC 3339 (UTC)"`
	Actor  string `json:"actor" jsonschema:"who: an administrator, an administrator via an access token, or the server itself"`
	Action string `json:"action" jsonschema:"what was done, e.g. mail.mailbox.create"`
	Target string `json:"target" jsonschema:"what it was done to"`
	Detail string `json:"detail" jsonschema:"more about it"`
}

type activityOutput struct {
	Entries []activityInfo `json:"entries"`
}

type mailboxSetupOutput struct {
	Address         string `json:"address" jsonschema:"the mailbox's address"`
	Server          string `json:"server" jsonschema:"server name to enter in mail programs, for receiving and sending"`
	IMAPPort        int    `json:"imap_port" jsonschema:"port for receiving (IMAP, TLS)"`
	SMTPPort        int    `json:"smtp_port" jsonschema:"port for sending (TLS)"`
	SMTPStartTLS    int    `json:"smtp_starttls_port" jsonschema:"alternative port for sending (STARTTLS)"`
	UserNameIsEmail bool   `json:"user_name_is_address" jsonschema:"the user name is the full e-mail address"`
	DAVURL          string `json:"dav_url,omitempty" jsonschema:"address for calendar and contacts programs"`
}

func addServerTools(s *sdk.Server, svc *control.Service) {
	add(s, &sdk.Tool{
		Name:        "get_settings",
		Title:       "Show the server's settings",
		Description: "Show the mail server's settings: its name, public addresses, postmaster address, certificate and the filters for incoming mail.",
		Annotations: annotations("Show the server's settings", true, false, true),
	}, func(ctx context.Context, c call, _ noInput) (settingsOutput, error) {
		v, err := svc.Settings(ctx, c.actor)
		return settingsOf(v), err
	})

	add(s, &sdk.Tool{
		Name:  "update_settings",
		Title: "Change the server's settings",
		Description: "Change settings of the mail server; fields left out stay as they are. Changing the mail server's name " +
			"affects every mail program and the MX records of every domain: only do it when the user asked for it. Returns the settings.",
		Annotations: annotations("Change the server's settings", false, false, true),
	}, func(ctx context.Context, c call, in updateSettingsInput) (settingsOutput, error) {
		v, err := svc.UpdateSettings(ctx, c.actor, control.SettingsUpdate{MailHost: in.MailHost, PostmasterAddress: in.PostmasterAddress,
			ServerIPs: in.ServerIPs, ACMEEmail: in.ACMEEmail, MailBlocklistsDefault: in.MailBlocklistsDefault, MailBlocklists: in.MailBlocklists,
			MailJunkScore: in.MailJunkScore, MailGreylisting: in.MailGreylisting, MailCheckService: in.MailCheckService,
			MailMalwareLists: in.MailMalwareLists})
		return settingsOf(v), err
	})

	add(s, &sdk.Tool{
		Name:        "list_activity",
		Title:       "Show the activity log",
		Description: "Show what was changed on the server, by whom and when, newest first.",
		Annotations: annotations("Show the activity log", true, false, true),
	}, func(ctx context.Context, c call, in activityInput) (activityOutput, error) {
		list, err := svc.Activities(ctx, c.actor, in.Limit)
		if err != nil {
			return activityOutput{}, err
		}
		out := activityOutput{Entries: []activityInfo{}}
		for _, e := range list {
			out.Entries = append(out.Entries, activityInfo{At: stamp(e.At), Actor: e.Actor, Action: e.Action, Target: e.Target, Detail: e.Detail})
		}
		return out, nil
	})

	add(s, &sdk.Tool{
		Name:        "get_mailbox_setup",
		Title:       "Show how mail programs connect to a mailbox",
		Description: "Show what to enter in a mail program for a mailbox: server, ports and user name. The password is the person's.",
		Annotations: annotations("Show how mail programs connect to a mailbox", true, false, true),
	}, func(ctx context.Context, c call, in mailboxIDInput) (mailboxSetupOutput, error) {
		v, err := svc.MailboxSetupOf(ctx, c.actor, in.ID)
		if err != nil {
			return mailboxSetupOutput{}, err
		}
		return mailboxSetupOutput{Address: v.Address, Server: v.Client.Server, IMAPPort: v.Client.IMAPPort, SMTPPort: v.Client.SMTPPort,
			SMTPStartTLS: v.Client.SMTPStartTLS, UserNameIsEmail: v.Client.UserNameIsEmail, DAVURL: v.Client.DAVURL}, nil
	})
}

package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

// Organisations, display names and app passwords. App passwords can be
// listed and revoked here, but new ones are made in the web interface:
// they are passwords, and passwords never pass through an AI program
// (neither does "mail programs only with app passwords", a security
// setting a program should not weaken).

type organisationInfo struct {
	ID        string   `json:"id" jsonschema:"organisation id; pass it to set_mail_domain_organisation, set_mail_organisation or delete_mail_organisation"`
	Name      string   `json:"name" jsonschema:"the organisation's name"`
	Domains   []string `json:"domains" jsonschema:"mail domains in the organisation; their mailboxes can share with each other and see each other in the address book"`
	CreatedAt string   `json:"created_at" jsonschema:"when it was created, RFC 3339 (UTC)"`
}

func organisationInfoOf(o control.Organisation) organisationInfo {
	return organisationInfo{ID: o.ID, Name: o.Name, Domains: nonNil(o.Domains), CreatedAt: stamp(o.CreatedAt)}
}

type organisationsOutput struct {
	Organisations []organisationInfo `json:"organisations"`
}

type organisationOutput struct {
	Organisation organisationInfo `json:"organisation"`
}

type setOrganisationInput struct {
	ID   string `json:"id,omitempty" jsonschema:"id of an existing organisation to rename; leave empty to create a new one"`
	Name string `json:"name" jsonschema:"the organisation's name, e.g. the company, at most 64 characters"`
}

type deleteOrganisationInput struct {
	ID          string `json:"id" jsonschema:"organisation id from list_mail_organisations"`
	ConfirmName string `json:"confirm_name" jsonschema:"the organisation's name exactly as listed; confirms that its domains stand alone again"`
}

type domainOrganisationInput struct {
	Domain       string `json:"domain" jsonschema:"the mail domain"`
	Organisation string `json:"organisation" jsonschema:"organisation id from list_mail_organisations; empty lets the domain stand alone"`
}

type displayNameInput struct {
	ID          string `json:"id" jsonschema:"mailbox id from list_mailboxes"`
	DisplayName string `json:"display_name" jsonschema:"the name shown as sender and in address books, at most 64 characters, without < > or quotes; empty removes it"`
}

type appPasswordInfo struct {
	ID              string `json:"id" jsonschema:"app password id; pass it to revoke_mailbox_app_password"`
	Name            string `json:"name" jsonschema:"what it was made for, e.g. the phone's mail program"`
	CreatedAt       string `json:"created_at" jsonschema:"when it was made, RFC 3339 (UTC)"`
	LastUsedAt      string `json:"last_used_at" jsonschema:"when it was last used, RFC 3339 (UTC); empty if never"`
	LastUsedNetwork string `json:"last_used_network" jsonschema:"the network it was last used from"`
	SendOnly        bool   `json:"send_only" jsonschema:"a sending key: it only sends mail from the person's own programs and never reads mail"`
}

type appPasswordsOutput struct {
	AppPasswords []appPasswordInfo `json:"app_passwords"`
}

type revokeAppPasswordInput struct {
	ID            string `json:"id" jsonschema:"mailbox id from list_mailboxes"`
	AppPasswordID string `json:"app_password_id" jsonschema:"app password id from list_mailbox_app_passwords"`
}

type revokedOutput struct {
	Revoked string `json:"revoked" jsonschema:"name of the app password that no longer works"`
}

func addMailAccountTools(s *sdk.Server, svc *control.Service) {
	add(s, &sdk.Tool{
		Name:  "list_mail_organisations",
		Title: "List mail organisations",
		Description: "List the organisations. An organisation groups mail domains (e.g. example.com and example.de of one " +
			"company): only mailboxes of one organisation can share with each other and see each other in the address " +
			"book. A domain outside every organisation stands alone.",
		Annotations: annotations("List mail organisations", true, false, true),
	}, func(ctx context.Context, c call, _ noInput) (organisationsOutput, error) {
		list, err := svc.Organisations(ctx, c.actor)
		if err != nil {
			return organisationsOutput{}, err
		}
		out := organisationsOutput{Organisations: []organisationInfo{}}
		for _, o := range list {
			out.Organisations = append(out.Organisations, organisationInfoOf(o))
		}
		return out, nil
	})

	add(s, &sdk.Tool{
		Name:  "set_mail_organisation",
		Title: "Create or rename a mail organisation",
		Description: "Create an organisation (without id) or rename one (with id). Put domains into it with " +
			"set_mail_domain_organisation. Returns the organisation.",
		Annotations: annotations("Create or rename a mail organisation", false, false, false),
	}, func(ctx context.Context, c call, in setOrganisationInput) (organisationOutput, error) {
		var o control.Organisation
		var err error
		if in.ID != "" {
			o, err = svc.RenameOrganisation(ctx, c.actor, in.ID, in.Name)
		} else {
			o, err = svc.CreateOrganisation(ctx, c.actor, in.Name)
		}
		return organisationOutput{organisationInfoOf(o)}, err
	})

	add(s, &sdk.Tool{
		Name:  "delete_mail_organisation",
		Title: "Delete a mail organisation",
		Description: "Delete an organisation; its domains then stand alone and their mailboxes can no longer share with " +
			"each other. Only call it when the user asked for it, and repeat the name in confirm_name.",
		Annotations: annotations("Delete a mail organisation", false, true, false),
	}, func(ctx context.Context, c call, in deleteOrganisationInput) (deletedOutput, error) {
		list, err := svc.Organisations(ctx, c.actor)
		if err != nil {
			return deletedOutput{}, err
		}
		for _, o := range list {
			if o.ID != in.ID {
				continue
			}
			if in.ConfirmName != o.Name {
				return deletedOutput{}, plainError("not deleted: confirm_name does not match the organisation's name " + o.Name + "; repeat it exactly")
			}
			if err := svc.DeleteOrganisation(ctx, c.actor, in.ID); err != nil {
				return deletedOutput{}, err
			}
			return deletedOutput{Deleted: o.Name}, nil
		}
		return deletedOutput{}, svc.DeleteOrganisation(ctx, c.actor, in.ID) // answers "not found"
	})

	add(s, &sdk.Tool{
		Name:        "set_mail_domain_organisation",
		Title:       "Put a mail domain into an organisation",
		Description: "Put a mail domain into an organisation, or let it stand alone again (organisation empty). Returns the domain.",
		Annotations: annotations("Put a mail domain into an organisation", false, false, true),
	}, func(ctx context.Context, c call, in domainOrganisationInput) (mailDomainOutput, error) {
		d, err := svc.SetMailDomainOrganisation(ctx, c.actor, in.Domain, in.Organisation)
		return mailDomainOutput{mailDomainInfoOf(d)}, err
	})

	add(s, &sdk.Tool{
		Name:  "set_mailbox_display_name",
		Title: "Set a mailbox's display name",
		Description: "Set the name of a mailbox's owner (a person or team), shown as the sender's name and in address books. " +
			"Returns the mailbox.",
		Annotations: annotations("Set a mailbox's display name", false, false, true),
	}, func(ctx context.Context, c call, in displayNameInput) (mailboxOutput, error) {
		m, err := svc.SetMailboxAccount(ctx, c.actor, in.ID, control.MailboxAccount{DisplayName: &in.DisplayName})
		return mailboxOutput{mailboxInfoOf(m)}, err
	})

	add(s, &sdk.Tool{
		Name:  "list_mailbox_app_passwords",
		Title: "List a mailbox's app passwords",
		Description: "List the app passwords of a mailbox (extra passwords for single mail programs and AI programs), with " +
			"when and from where each was last used. The passwords themselves are never shown; new ones are made in the web interface.",
		Annotations: annotations("List a mailbox's app passwords", true, false, true),
	}, func(ctx context.Context, c call, in mailboxIDInput) (appPasswordsOutput, error) {
		list, err := svc.AppPasswords(ctx, c.actor, in.ID)
		if err != nil {
			return appPasswordsOutput{}, err
		}
		out := appPasswordsOutput{AppPasswords: []appPasswordInfo{}}
		for _, p := range list {
			out.AppPasswords = append(out.AppPasswords, appPasswordInfo{ID: p.ID, Name: p.Name, CreatedAt: stamp(p.CreatedAt),
				LastUsedAt: rfc3339(p.LastUsedAt), LastUsedNetwork: p.LastUsedNetwork, SendOnly: p.SendOnly})
		}
		return out, nil
	})

	add(s, &sdk.Tool{
		Name:  "revoke_mailbox_app_password",
		Title: "Revoke an app password",
		Description: "Revoke one app password of a mailbox: the mail program or AI program using it is signed out at once. " +
			"Only call it when the user asked for it.",
		Annotations: annotations("Revoke an app password", false, true, true),
	}, func(ctx context.Context, c call, in revokeAppPasswordInput) (revokedOutput, error) {
		list, err := svc.AppPasswords(ctx, c.actor, in.ID)
		if err != nil {
			return revokedOutput{}, err
		}
		name := in.AppPasswordID
		for _, p := range list {
			if p.ID == in.AppPasswordID {
				name = p.Name
			}
		}
		if err := svc.RevokeAppPassword(ctx, c.actor, in.ID, in.AppPasswordID); err != nil {
			return revokedOutput{}, err
		}
		return revokedOutput{Revoked: name}, nil
	})
}

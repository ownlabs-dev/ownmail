package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

// Whether mailboxes may be used from AI programs: the same operations
// as PUT /api/mail/domains/{domain}/may-use-ai and
// PUT /api/mail/mailboxes/{id}/may-use-ai.

type mailDomainAIAccessInput struct {
	Domain  string `json:"domain" jsonschema:"the mail domain, e.g. example.com"`
	Allowed bool   `json:"allowed" jsonschema:"true lets the domain's mailboxes be used from AI programs (the default); false turns it off for every mailbox of the domain"`
}

type mailDomainSignatureInput struct {
	Domain string `json:"domain" jsonschema:"the mail domain, e.g. example.com"`
	Add    bool   `json:"add" jsonschema:"true adds each mailbox's own signature to mail sent to outside addresses, also from mail programs; false leaves mail as the program sent it (the default)"`
}

type mailDomainPlusAddressingInput struct {
	Domain string `json:"domain" jsonschema:"the mail domain, e.g. example.com"`
	On     bool   `json:"on" jsonschema:"true lets mail to name+anything@ reach name@ (the default); false refuses such mail unless the domain takes all mail or the whole address is set up"`
}

type mailboxAIAccessInput struct {
	ID      string `json:"id" jsonschema:"mailbox id from list_mailboxes"`
	Allowed bool   `json:"allowed" jsonschema:"true lets the mailbox be used from AI programs (the default); false turns it off"`
}

func addMailAIAccessTools(s *sdk.Server, svc *control.Service) {
	add(s, &sdk.Tool{
		Name:  "set_mail_domain_ai_access",
		Title: "Allow AI programs for a mail domain",
		Description: "Allow or forbid using the mailboxes of a mail domain from AI programs (assistants that read and organise " +
			"mail with an app password). Allowed by default; when off, no mailbox of the domain can be used that way, whatever " +
			"its own setting. Only call it with allowed false when the user asked for it. Safe to repeat. Returns the mail domain.",
		Annotations: annotations("Allow AI programs for a mail domain", false, false, true),
	}, func(ctx context.Context, c call, in mailDomainAIAccessInput) (mailDomainOutput, error) {
		d, err := svc.SetMailDomainMayUseAI(ctx, c.actor, in.Domain, in.Allowed)
		return mailDomainOutput{mailDomainInfoOf(d)}, err
	})

	add(s, &sdk.Tool{
		Name:  "set_mail_domain_signature",
		Title: "Add signatures to a mail domain's mail",
		Description: "Turn on or off that the server adds each mailbox's own signature (set by its person in their own area) at the " +
			"end of mail sent from the domain to outside addresses, also from mail programs such as Outlook or phones. A message " +
			"that holds the signature already, and signed or encrypted mail, is left as it is. Off by default. Safe to repeat. " +
			"Returns the mail domain.",
		Annotations: annotations("Add signatures to a mail domain's mail", false, false, true),
	}, func(ctx context.Context, c call, in mailDomainSignatureInput) (mailDomainOutput, error) {
		d, err := svc.SetMailDomainAddSignature(ctx, c.actor, in.Domain, in.Add)
		return mailDomainOutput{mailDomainInfoOf(d)}, err
	})

	add(s, &sdk.Tool{
		Name:  "set_mail_domain_plus_addressing",
		Title: "Tagged addresses for a mail domain",
		Description: "Turn on or off that mail to name+anything@domain (a tag people add to sort mail or to see who passed their " +
			"address on) reaches name@domain, for mailboxes, forwarding addresses and groups alike, and that a mailbox may send " +
			"from its addresses with a tag. An address set up with the whole name+tag wins. On by default; when off, such mail is " +
			"refused unless the domain takes all mail. Only call it with on false when the user asked for it. Safe to repeat. " +
			"Returns the mail domain.",
		Annotations: annotations("Tagged addresses for a mail domain", false, false, true),
	}, func(ctx context.Context, c call, in mailDomainPlusAddressingInput) (mailDomainOutput, error) {
		d, err := svc.SetMailDomainPlusAddressing(ctx, c.actor, in.Domain, in.On)
		return mailDomainOutput{mailDomainInfoOf(d)}, err
	})

	add(s, &sdk.Tool{
		Name:  "set_mailbox_ai_access",
		Title: "Allow AI programs for a mailbox",
		Description: "Allow or forbid using one mailbox from AI programs (assistants that read and organise mail with an app " +
			"password). Allowed by default; it also needs may_use_ai of the mailbox's mail domain. Only call it with allowed " +
			"false when the user asked for it. Safe to repeat. Returns the mailbox.",
		Annotations: annotations("Allow AI programs for a mailbox", false, false, true),
	}, func(ctx context.Context, c call, in mailboxAIAccessInput) (mailboxOutput, error) {
		m, err := svc.SetMailboxMayUseAI(ctx, c.actor, in.ID, in.Allowed)
		return mailboxOutput{mailboxInfoOf(m)}, err
	})
}

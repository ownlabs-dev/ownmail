package mcp

import (
	"context"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ownlabs-dev/ownmail/internal/control"
)

// What waits to be sent (#176): only reading; trying again and removing
// are left to people in the web interface or the API.

type mailQueueRecipient struct {
	Address    string `json:"address"`
	Domain     string `json:"domain"`
	Attempts   int    `json:"attempts" jsonschema:"delivery attempts so far"`
	NextTry    string `json:"next_try" jsonschema:"when it is tried next, RFC 3339 (UTC)"`
	LastAnswer string `json:"last_answer" jsonschema:"what the receiving server answered last, or what went wrong; empty before the first attempt"`
}

type mailQueueMessage struct {
	ID           string               `json:"id" jsonschema:"the queue id; the mail server's log names it in every line about the message"`
	Sender       string               `json:"sender" jsonschema:"envelope sender; empty for delivery reports of the mail server"`
	SenderDomain string               `json:"sender_domain" jsonschema:"the domain of this server the message comes from; empty for forwarded mail and delivery reports"`
	Queued       string               `json:"queued" jsonschema:"when it was queued, RFC 3339 (UTC)"`
	Size         int64                `json:"size" jsonschema:"size in bytes"`
	Recipients   []mailQueueRecipient `json:"recipients" jsonschema:"recipients still waiting"`
}

type mailQueueOutput struct {
	Total    int                `json:"total" jsonschema:"messages waiting that you may see"`
	Messages []mailQueueMessage `json:"messages" jsonschema:"the oldest first, at most 500"`
}

func addMailQueueTools(s *sdk.Server, svc *control.Service) {
	add(s, &sdk.Tool{
		Name:  "list_mail_queue",
		Title: "List mail waiting to be sent",
		Description: "List the messages waiting to be sent to other mail servers: sender, recipients, when queued, how often " +
			"tried, the next try and what the receiving server answered last. Never the content. Administrators of some " +
			"domains see only messages from their domains. Messages are tried again by themselves for up to 5 days.",
		Annotations: annotations("List mail waiting to be sent", true, false, true),
	}, func(ctx context.Context, c call, _ noInput) (mailQueueOutput, error) {
		l, err := svc.MailQueueList(ctx, c.actor)
		if err != nil {
			return mailQueueOutput{}, err
		}
		out := mailQueueOutput{Total: l.Total, Messages: make([]mailQueueMessage, 0, len(l.Messages))}
		for _, m := range l.Messages {
			qm := mailQueueMessage{ID: m.ID, Sender: m.Sender, SenderDomain: m.SenderDomain, Queued: m.Queued.UTC().Format(time.RFC3339),
				Size: m.Size, Recipients: make([]mailQueueRecipient, 0, len(m.Recipients))}
			for _, r := range m.Recipients {
				qm.Recipients = append(qm.Recipients, mailQueueRecipient{Address: r.Address, Domain: r.Domain, Attempts: r.Attempts,
					NextTry: r.NextTry.UTC().Format(time.RFC3339), LastAnswer: r.LastAnswer})
			}
			out.Messages = append(out.Messages, qm)
		}
		return out, nil
	})
}

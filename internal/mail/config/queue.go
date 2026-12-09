package config

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// The outgoing queue for administrators (#176) on the admin socket. Never
// a message's content; who may see which message is decided by the panel
// (by QueuedMessage.SenderDomain).
//
//	GET    /queue?domain=…&domain=…         QueueList: messages from those sender domains (all without domain), oldest first
//	GET    /queue/message?id=               QueuedMessage (404: not waiting)
//	POST   /queue/retry   QueueRetry        QueueRetried: due now
//	POST   /queue/remove  QueueRemove       204 (404: not waiting, 409: being delivered right now)
const (
	PathQueue        = "/queue"
	PathQueueMessage = "/queue/message"
	PathQueueRetry   = "/queue/retry"
	PathQueueRemove  = "/queue/remove"
)

// MaxQueueList bounds the messages in one QueueList; Total counts all.
const MaxQueueList = 500

// QueuedMessage is a message waiting to be sent, with its recipients still
// waiting.
type QueuedMessage struct {
	ID string `json:"id"`
	// Sender is the envelope sender ("" for a delivery report).
	Sender string `json:"sender"`
	// SenderDomain is the configured domain the message comes from: that
	// of the sending mailbox, else that of Sender. "" when it is none of
	// them (forwarded mail, delivery reports): only for administrators of
	// the whole server.
	SenderDomain string            `json:"sender_domain"`
	Queued       time.Time         `json:"queued"`
	Size         int64             `json:"size"`
	Recipients   []QueuedRecipient `json:"recipients"`
}

// QueuedRecipient is one recipient still waiting.
type QueuedRecipient struct {
	Address  string    `json:"address"`
	Domain   string    `json:"domain"`
	Attempts int       `json:"attempts"`
	NextTry  time.Time `json:"next_try"`
	// LastAnswer is what the receiving server answered last, or what went
	// wrong ("" before the first attempt).
	LastAnswer string `json:"last_answer"`
}

// QueueList is the waiting messages, at most MaxQueueList of Total.
type QueueList struct {
	Messages []QueuedMessage `json:"messages"`
	Total    int             `json:"total"`
}

// QueueRetry asks to try waiting messages again now: message ID (only to
// Domain when set), or, without ID, every message to Domain from
// SenderDomains (from anyone with AnySender).
type QueueRetry struct {
	ID            string   `json:"id,omitempty"`
	Domain        string   `json:"domain,omitempty"`
	SenderDomains []string `json:"sender_domains,omitempty"`
	AnySender     bool     `json:"any_sender,omitempty"`
}

// QueueRetried tells how many messages and recipients will be tried now.
type QueueRetried struct {
	Messages   int `json:"messages"`
	Recipients int `json:"recipients"`
}

// QueueRemove takes a message out of the queue; Bounce sends its sender a
// report that it was not delivered.
type QueueRemove struct {
	ID     string `json:"id"`
	Bounce bool   `json:"bounce"`
}

// Queue lists the waiting messages from senderDomains (all when nil).
func (c *Client) Queue(ctx context.Context, senderDomains []string) (QueueList, error) {
	path := PathQueue
	if len(senderDomains) > 0 {
		path += "?" + url.Values{"domain": senderDomains}.Encode()
	}
	var l QueueList
	err := c.do(ctx, http.MethodGet, path, nil, &l)
	return l, err
}

// QueuedMessage returns one waiting message.
func (c *Client) QueuedMessage(ctx context.Context, id string) (QueuedMessage, error) {
	var m QueuedMessage
	err := c.do(ctx, http.MethodGet, PathQueueMessage+"?"+url.Values{"id": {id}}.Encode(), nil, &m)
	return m, err
}

// RetryQueue makes waiting messages due now.
func (c *Client) RetryQueue(ctx context.Context, r QueueRetry) (QueueRetried, error) {
	var out QueueRetried
	err := c.do(ctx, http.MethodPost, PathQueueRetry, r, &out)
	return out, err
}

// RemoveQueued takes a message out of the queue.
func (c *Client) RemoveQueued(ctx context.Context, r QueueRemove) error {
	return c.do(ctx, http.MethodPost, PathQueueRemove, r, nil)
}

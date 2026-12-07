package config

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// The record of filtered mail (#157) on the admin socket:
//
//	GET    /filtered?domain=&q=&cursor=     FilteredResult, newest first
//	POST   /filtered/move  {domain, id}     FilteredEntry: its message moved from Junk to the inbox (409: not movable)
//	GET    /learned?storage_id=             LearnedCounts of the mailbox's spam filter
//	DELETE /learned?storage_id=             forget what the mailbox's filter learned
const (
	PathFiltered     = "/filtered"
	PathFilteredMove = "/filtered/move"
	PathLearned      = "/learned"
)

// Outcomes of filtered mail.
const (
	FilteredRefused = "refused"
	FilteredJunk    = "junk"
)

// FilteredEntry is a message that was refused or went to Junk: when, to
// and from whom, the subject and why. Never its content.
type FilteredEntry struct {
	ID        string     `json:"id"`
	At        time.Time  `json:"at"`
	Domain    string     `json:"domain"`
	Recipient string     `json:"recipient"`
	Sender    string     `json:"sender"`
	From      string     `json:"from"`
	Subject   string     `json:"subject"`
	Outcome   string     `json:"outcome"`
	Reasons   string     `json:"reasons"`
	Moved     *time.Time `json:"moved,omitempty"`
	Movable   bool       `json:"movable"`
}

// FilteredResult is a page of the record, newest first; Next goes on.
type FilteredResult struct {
	Entries []FilteredEntry `json:"entries"`
	Next    string          `json:"next,omitempty"`
}

// LearnedCounts are how many spam and wanted messages a mailbox's filter
// learned from.
type LearnedCounts struct {
	Spam int64 `json:"spam"`
	Ham  int64 `json:"ham"`
}

// SearchFiltered lists a page of a domain's filtered mail.
func (c *Client) SearchFiltered(ctx context.Context, domain, text, cursor string) (FilteredResult, error) {
	v := url.Values{"domain": {domain}}
	if text != "" {
		v.Set("q", text)
	}
	if cursor != "" {
		v.Set("cursor", cursor)
	}
	var r FilteredResult
	err := c.do(ctx, http.MethodGet, PathFiltered+"?"+v.Encode(), nil, &r)
	return r, err
}

// MoveFilteredToInbox moves the message of a Junk entry to the mailbox's
// inbox.
func (c *Client) MoveFilteredToInbox(ctx context.Context, domain, id string) (FilteredEntry, error) {
	var e FilteredEntry
	err := c.do(ctx, http.MethodPost, PathFilteredMove, map[string]string{"domain": domain, "id": id}, &e)
	return e, err
}

// Learned returns what a mailbox's filter learned.
func (c *Client) Learned(ctx context.Context, storageID string) (LearnedCounts, error) {
	var l LearnedCounts
	err := c.do(ctx, http.MethodGet, PathLearned+"?"+url.Values{"storage_id": {storageID}}.Encode(), nil, &l)
	return l, err
}

// ForgetLearned makes a mailbox's filter forget what it learned.
func (c *Client) ForgetLearned(ctx context.Context, storageID string) error {
	return c.do(ctx, http.MethodDelete, PathLearned+"?"+url.Values{"storage_id": {storageID}}.Encode(), nil, nil)
}

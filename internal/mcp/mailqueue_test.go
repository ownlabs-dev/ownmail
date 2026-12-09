package mcp

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

func (f *fakeMail) Queue(context.Context, []string) (config.QueueList, error) {
	return config.QueueList{Total: 1, Messages: []config.QueuedMessage{{ID: "q1", Sender: "a@example.com", SenderDomain: "example.com",
		Queued: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), Size: 99,
		Recipients: []config.QueuedRecipient{{Address: "b@remote.test", Domain: "remote.test", Attempts: 2, NextTry: time.Date(2026, 3, 1, 12, 20, 0, 0, time.UTC), LastAnswer: "451 later"}}}}}, nil
}

func (f *fakeMail) QueuedMessage(context.Context, string) (config.QueuedMessage, error) {
	return config.QueuedMessage{}, &config.Error{Status: http.StatusNotFound}
}

func (f *fakeMail) RetryQueue(context.Context, config.QueueRetry) (config.QueueRetried, error) {
	return config.QueueRetried{}, nil
}

func (f *fakeMail) RemoveQueued(context.Context, config.QueueRemove) error { return nil }

// TestListMailQueue: a read token lists what waits to be sent.
func TestListMailQueue(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.read)
	out := run[mailQueueOutput](t, cs, "list_mail_queue", nil)
	if out.Total != 1 || len(out.Messages) != 1 {
		t.Fatalf("queue %+v", out)
	}
	m := out.Messages[0]
	if m.ID != "q1" || m.SenderDomain != "example.com" || m.Queued != "2026-03-01T12:00:00Z" || len(m.Recipients) != 1 ||
		m.Recipients[0].NextTry != "2026-03-01T12:20:00Z" || m.Recipients[0].LastAnswer != "451 later" || m.Recipients[0].Attempts != 2 {
		t.Fatalf("message %+v", m)
	}
}

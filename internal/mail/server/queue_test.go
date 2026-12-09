package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
)

// TestAdminQueue: a message that cannot be delivered is listed with its
// sender domain, tried again on request and removed, on the admin socket.
func TestAdminQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// A port nobody listens on: every attempt fails for now.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	l.Close()
	in := run(t, t.TempDir(), socketDir(t), func(o *Options) {
		o.QueueResolver = &mailtest.Resolver{
			MX: map[string][]*net.MX{"remote.test": {{Host: "mx.remote.test", Pref: 10}}},
			IP: map[string][]net.IPAddr{"mx.remote.test": mailtest.Localhost},
		}
		o.QueuePort = port
		o.AllowPrivateMX = true
	})
	defer in.stop(t)
	if err := in.client.Load(ctx, testConfig(t)); err != nil {
		t.Fatal(err)
	}
	if err := in.client.Send(ctx, config.OutgoingMail{From: "no-reply@example.org", To: "carol@remote.test", Subject: "Hi", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	var list config.QueueList
	for deadline := time.Now().Add(10 * time.Second); ; {
		if list, err = in.client.Queue(ctx, nil); err != nil {
			t.Fatal(err)
		}
		if len(list.Messages) == 1 && list.Messages[0].Recipients[0].Attempts > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not tried: %+v", list)
		}
		time.Sleep(20 * time.Millisecond)
	}
	m := list.Messages[0]
	r := m.Recipients[0]
	if list.Total != 1 || m.Sender != "no-reply@example.org" || m.SenderDomain != "example.org" || m.ID == "" ||
		r.Address != "carol@remote.test" || r.Domain != "remote.test" || r.LastAnswer == "" || !r.NextTry.After(time.Now()) {
		t.Fatalf("listed %+v", list)
	}
	if other, err := in.client.Queue(ctx, []string{"other.test"}); err != nil || len(other.Messages) != 0 || other.Total != 0 {
		t.Fatalf("other sender domain: %+v %v", other, err)
	}
	if mine, err := in.client.Queue(ctx, []string{"example.org"}); err != nil || len(mine.Messages) != 1 {
		t.Fatalf("own sender domain: %+v %v", mine, err)
	}
	if got, err := in.client.QueuedMessage(ctx, m.ID); err != nil || got.ID != m.ID || got.SenderDomain != "example.org" {
		t.Fatalf("message: %+v %v", got, err)
	}
	if res, err := in.client.RetryQueue(ctx, config.QueueRetry{Domain: "remote.test", SenderDomains: []string{"other.test"}}); err != nil || res.Messages != 0 {
		t.Fatalf("retry for another sender domain: %+v %v", res, err)
	}
	if res, err := in.client.RetryQueue(ctx, config.QueueRetry{Domain: "remote.test", AnySender: true}); err != nil || res.Messages != 1 || res.Recipients != 1 {
		t.Fatalf("retry domain: %+v %v", res, err)
	}
	// Removing waits for the attempt the retry started.
	for deadline := time.Now().Add(10 * time.Second); ; {
		err = in.client.RemoveQueued(ctx, config.QueueRemove{ID: m.ID})
		var ce *config.Error
		if !errors.As(err, &ce) || ce.Status != http.StatusConflict || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	if list, err := in.client.Queue(ctx, nil); err != nil || len(list.Messages) != 0 {
		t.Fatalf("after remove: %+v %v", list, err)
	}
	var ce *config.Error
	if err := in.client.RemoveQueued(ctx, config.QueueRemove{ID: m.ID}); !errors.As(err, &ce) || ce.Status != http.StatusNotFound {
		t.Fatalf("remove again: %v", err)
	}
	if _, err := in.client.QueuedMessage(ctx, "../x"); !errors.As(err, &ce) || ce.Status != http.StatusBadRequest {
		t.Fatalf("bad id: %v", err)
	}
	if _, err := in.client.RetryQueue(ctx, config.QueueRetry{}); !errors.As(err, &ce) || ce.Status != http.StatusBadRequest {
		t.Fatalf("retry without message or domain: %v", err)
	}
}

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// queueMail is a mail service with one message waiting.
type queueMail struct {
	fakeMailService
	mu      sync.Mutex
	retries []config.QueueRetry
	removes []config.QueueRemove
}

var waiting = config.QueuedMessage{ID: "q1", Sender: "a@example.com", SenderDomain: "example.com", Queued: time.Unix(1700000000, 0).UTC(), Size: 120,
	Recipients: []config.QueuedRecipient{{Address: "b@remote.test", Domain: "remote.test", Attempts: 3, NextTry: time.Unix(1700003600, 0).UTC(), LastAnswer: "451 later"}}}

func (f *queueMail) Queue(context.Context, []string) (config.QueueList, error) {
	return config.QueueList{Messages: []config.QueuedMessage{waiting}, Total: 1}, nil
}

func (f *queueMail) QueuedMessage(_ context.Context, id string) (config.QueuedMessage, error) {
	if id != waiting.ID {
		return config.QueuedMessage{}, &config.Error{Status: http.StatusNotFound}
	}
	return waiting, nil
}

func (f *queueMail) RetryQueue(_ context.Context, r config.QueueRetry) (config.QueueRetried, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retries = append(f.retries, r)
	return config.QueueRetried{Messages: 1, Recipients: 1}, nil
}

func (f *queueMail) RemoveQueued(_ context.Context, r config.QueueRemove) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removes = append(f.removes, r)
	return nil
}

// TestMailQueueRoutes: the outgoing queue's routes pass on to the control
// plane; a read token lists but does not change.
func TestMailQueueRoutes(t *testing.T) {
	t.Parallel()
	mail := &queueMail{}
	e := newMailEnvWith(t, mail)

	rec := e.as("GET", "/api/mail/queue", "")
	if rec.Code != 200 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	l := decode[map[string]any](t, rec)
	msgs, _ := l["messages"].([]any)
	if l["total"] != float64(1) || len(msgs) != 1 {
		t.Fatalf("list %s", rec.Body)
	}
	for _, k := range []string{`"id":"q1"`, `"sender":"a@example.com"`, `"sender_domain":"example.com"`, `"queued":`, `"recipients":[{"address":"b@remote.test","domain":"remote.test","attempts":3,"next_try":`, `"last_answer":"451 later"`} {
		if !strings.Contains(rec.Body.String(), k) {
			t.Errorf("list lacks %s: %s", k, rec.Body)
		}
	}
	if rec := e.as("POST", "/api/mail/queue/q1/retry", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"recipients":1`) {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
	if rec := e.as("POST", "/api/mail/queue/retry-domain", `{"domain":"remote.test"}`); rec.Code != 200 {
		t.Fatalf("retry domain: %d %s", rec.Code, rec.Body)
	}
	if rec := e.as("POST", "/api/mail/queue/retry-domain", `nope`); rec.Code != 400 {
		t.Fatalf("retry domain without JSON: %d", rec.Code)
	}
	if rec := e.as("POST", "/api/mail/queue/q1/remove", `{"bounce":true}`); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if rec := e.as("POST", "/api/mail/queue/gone/remove", `{"bounce":false}`); rec.Code != 404 || !strings.Contains(rec.Body.String(), "not_queued") {
		t.Fatalf("remove missing: %d %s", rec.Code, rec.Body)
	}
	if len(mail.retries) != 2 || mail.retries[0].ID != "q1" || mail.retries[1].Domain != "remote.test" || !mail.retries[1].AnySender ||
		len(mail.removes) != 1 || mail.removes[0] != (config.QueueRemove{ID: "q1", Bounce: true}) {
		t.Fatalf("asked %+v %+v", mail.retries, mail.removes)
	}

	rec = e.as("POST", "/api/tokens", jsonOf("name", "reader", "access", "read"))
	if rec.Code != 201 {
		t.Fatalf("token: %d %s", rec.Code, rec.Body)
	}
	var tok struct{ Token string }
	json.Unmarshal(rec.Body.Bytes(), &tok)
	bearer := func(method, path, body string) int {
		return e.do(req{method: method, path: path, body: body, headers: map[string]string{"Authorization": "Bearer " + tok.Token}}).Code
	}
	if c := bearer("GET", "/api/mail/queue", ""); c != 200 {
		t.Errorf("read token lists: %d", c)
	}
	if c := bearer("POST", "/api/mail/queue/q1/retry", ""); c != 403 {
		t.Errorf("read token retries: %d", c)
	}
	if c := bearer("POST", "/api/mail/queue/q1/remove", `{"bounce":false}`); c != 403 {
		t.Errorf("read token removes: %d", c)
	}
}

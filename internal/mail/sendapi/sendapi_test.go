package sendapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
	"github.com/ownlabs-dev/ownmail/internal/mail/server"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
	"github.com/ownlabs-dev/ownmail/internal/mail/web"
)

var (
	idAlice = mailtest.ID('a')
	idCarol = mailtest.ID('c')
)

type env struct {
	t    *testing.T
	srv  *server.Server
	http *httptest.Server
	// key is alice's sending key, app her app password for mail programs.
	key, app string
}

func newEnv(t *testing.T, now func() time.Time) *env {
	t.Helper()
	srv, err := server.New(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		FreeBytes: func() (int64, error) { return 10 << 30, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Store().Close() })
	mac := config.NewAppPasswordKey()
	e := &env{t: t, srv: srv}
	kid, ksecret, key := config.NewAppPassword()
	aid, asecret, app := config.NewAppPassword()
	e.key, e.app = key, app
	cfg := &config.Config{
		Hostname:       "mail.example.net",
		Certificates:   []config.Certificate{mailtest.Cert(t, "mail.example.net", false)},
		AppPasswordKey: mac,
		Domains:        []config.Domain{{Name: "example.org"}},
		Mailboxes: []config.Mailbox{
			{StorageID: idAlice, Address: "alice@example.org", PasswordHash: mailtest.CheapHash("alice-pw"), AppPasswords: []config.AppPassword{
				{ID: kid, Name: "Shop", SendOnly: true, MAC: config.AppPasswordMAC(mac, idAlice, kid, ksecret, true)},
				{ID: aid, Name: "Phone", MAC: config.AppPasswordMAC(mac, idAlice, aid, asecret, false)},
			}},
			{StorageID: idCarol, Address: "carol@example.org", PasswordHash: mailtest.CheapHash("carol-pw")},
		},
		Aliases: []config.Alias{{Address: "shop@example.org", Targets: []string{"alice@example.org"}}},
	}
	if err := srv.Load(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	e.http = httptest.NewServer(web.Handler(web.Options{Send: Handler(Options{Backend: srv, Now: now,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})}))
	t.Cleanup(e.http.Close)
	return e
}

type answer struct {
	ID         string `json:"id"`
	StatusCode int    `json:"statusCode"`
	Name       string `json:"name"`
	Message    string `json:"message"`
}

// post sends body to path with token as bearer ("" for none).
func (e *env) post(path, token, body string) (int, answer) {
	e.t.Helper()
	req, _ := http.NewRequest("POST", e.http.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "192.0.2.10")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var a answer
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		e.t.Fatalf("answer: %v", err)
	}
	return resp.StatusCode, a
}

func (e *env) folder(sid, name string) []string {
	e.t.Helper()
	ctx := context.Background()
	if err := e.srv.Store().EnsureMailbox(ctx, sid); err != nil {
		e.t.Fatal(err)
	}
	_, msgs, err := e.srv.Store().Select(ctx, sid, name)
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range msgs {
		f, err := e.srv.Store().Open(m)
		if err != nil {
			e.t.Fatal(err)
		}
		b, _ := io.ReadAll(f)
		f.Close()
		out = append(out, string(b))
	}
	return out
}

func TestSend(t *testing.T) {
	e := newEnv(t, nil)
	pdf := base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 test"))
	// The shape Resend's libraries send: to as a string, a name with the
	// sender, html alone.
	status, a := e.post("/send/emails", e.key, `{"from": "Shop <shop@example.org>", "to": "carol@example.org",
		"subject": "Your order", "html": "<p>Thanks for your <b>order</b>.</p>", "reply_to": ["help@example.org"],
		"attachments": [{"filename": "invoice.pdf", "content": "`+pdf+`", "content_type": "application/pdf"}]}`)
	if status != http.StatusOK || a.ID == "" {
		t.Fatalf("send: %d %+v", status, a)
	}
	in := e.folder(idCarol, storage.Inbox)
	if len(in) != 1 {
		t.Fatalf("carol's inbox %d", len(in))
	}
	for _, want := range []string{"Received: from [192.0.2.10] (authenticated)", "with HTTPS (sending key)",
		`From: "Shop" <shop@example.org>`, "Reply-To: <help@example.org>", "Subject: Your order", "Message-Id: <" + a.ID + ">",
		"text/plain", "Thanks for your order", "text/html", "filename=invoice.pdf"} {
		if !strings.Contains(in[0], want) {
			t.Errorf("message lacks %q:\n%s", want, in[0])
		}
	}
	// No copy in Sent: a shop's mail would fill the mailbox.
	if sent := e.folder(idAlice, "Sent"); len(sent) != 0 {
		t.Fatalf("Sent copies %d", len(sent))
	}
}

func TestSendRefused(t *testing.T) {
	e := newEnv(t, nil)
	ok := `{"from": "alice@example.org", "to": ["carol@example.org"], "subject": "Hi", "text": "Hello."}`
	for _, c := range []struct {
		name, token, body string
		status            int
		errName, msg      string
	}{
		{"no key", "", ok, 401, "invalid_api_key", "sending key"},
		{"app password", e.app, ok, 401, "invalid_api_key", "only for sending"},
		{"main password", "alice-pw", ok, 401, "invalid_api_key", ""},
		{"not someone she may send as", e.key, strings.Replace(ok, "alice@", "carol@", 1), 422, "validation_error", "may not send as"},
		{"no recipient", e.key, `{"from": "alice@example.org", "subject": "Hi", "text": "x"}`, 422, "validation_error", "recipient"},
		{"no text", e.key, `{"from": "alice@example.org", "to": "carol@example.org", "subject": "Hi"}`, 422, "validation_error", "text, html"},
		{"header fields", e.key, strings.Replace(ok, `"text"`, `"headers": {"Bcc": "x@example.com"}, "text"`, 1), 422, "validation_error", "Header fields"},
		{"unknown field", e.key, strings.Replace(ok, `"text"`, `"priority": 1, "text"`, 1), 422, "validation_error", "priority"},
		{"attachment by URL", e.key, strings.Replace(ok, `"text"`, `"attachments": [{"filename": "a.pdf", "path": "http://127.0.0.1/a.pdf"}], "text"`, 1),
			422, "validation_error", "does not fetch"},
		{"two messages", e.key, ok + ok, 422, "validation_error", "one message"},
		{"line break in the name", e.key, strings.Replace(ok, `"alice@example.org"`, `"Alice\r\nBcc: x <alice@example.org>"`, 1), 422, "validation_error", ""},
	} {
		status, a := e.post("/send/emails", c.token, c.body)
		if status != c.status || a.Name != c.errName || a.StatusCode != c.status || !strings.Contains(a.Message, c.msg) {
			t.Errorf("%s: %d %+v", c.name, status, a)
		}
	}
	if in := e.folder(idCarol, storage.Inbox); len(in) != 0 {
		t.Fatalf("something was sent: %d", len(in))
	}
	if status, a := e.post("/send/other", e.key, ok); status != 404 {
		t.Fatalf("other path: %d %+v", status, a)
	}
}

func TestSendLimits(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	e := newEnv(t, func() time.Time { return now })
	bad := `{"from": "alice@example.org"}`
	for i := range KeyLimit {
		if status, a := e.post("/send/emails", e.key, bad); status != 422 {
			t.Fatalf("request %d: %d %+v", i, status, a)
		}
	}
	status, a := e.post("/send/emails", e.key, bad)
	if status != http.StatusTooManyRequests || a.Name != "rate_limit_exceeded" {
		t.Fatalf("over the limit: %d %+v", status, a)
	}
	now = now.Add(Window)
	if status, _ := e.post("/send/emails", e.key, bad); status != 422 {
		t.Fatalf("next window: %d", status)
	}
}

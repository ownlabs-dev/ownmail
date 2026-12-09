package mcp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ownlabs-dev/ablage/memstore"
	"github.com/ownlabs-dev/panzerschrank"

	"github.com/ownlabs-dev/ownmail/internal/control"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

// newPassword makes a password for a test, so no password-like literal is
// in the sources.
func newPassword() string {
	b := make([]byte, 15)
	rand.Read(b)
	return "pw-" + base64.RawURLEncoding.EncodeToString(b)
}

// fakeMail is the mail service: it takes every configuration and keeps
// the filters of each mailbox.
type fakeMail struct {
	mu    sync.Mutex
	hash  string
	rules map[string]*config.MailRules
}

func (f *fakeMail) Load(_ context.Context, cfg *config.Config) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hash = cfg.Hash()
	return nil
}

func (f *fakeMail) Status(context.Context) (config.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return config.Status{ConfigHash: f.hash}, nil
}

func (f *fakeMail) Events(context.Context, int64) ([]config.Event, error) { return nil, nil }
func (f *fakeMail) Unblock(context.Context, string) error                 { return nil }
func (f *fakeMail) DeleteMailbox(context.Context, string) error           { return nil }
func (f *fakeMail) CheckOutbound(context.Context) (config.OutboundCheck, error) {
	return config.OutboundCheck{OK: true}, nil
}

func (f *fakeMail) Traffic(context.Context) ([]config.TrafficHour, error) {
	return []config.TrafficHour{{At: time.Now().UTC().Truncate(time.Hour), Received: 5, Sent: 2, Rejected: 1}}, nil
}

func (f *fakeMail) rulesOf(id string) *config.MailRules {
	if f.rules == nil {
		f.rules = map[string]*config.MailRules{}
	}
	if f.rules[id] == nil {
		f.rules[id] = &config.MailRules{Managed: true, Filters: []config.FilterRule{}}
	}
	return f.rules[id]
}

func (f *fakeMail) MailRules(_ context.Context, id string) (config.MailRules, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.rulesOf(id), nil
}

func (f *fakeMail) SetOutOfOffice(_ context.Context, id string, ch config.OutOfOfficeChange) (config.MailRules, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.rulesOf(id)
	r.OutOfOffice = ch.OutOfOffice
	return *r, nil
}

func (f *fakeMail) SetForwarding(_ context.Context, id string, ch config.ForwardingChange) (config.MailRules, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.rulesOf(id)
	r.Forwarding = ch.Forwarding
	return *r, nil
}

// mxHere: every domain's MX points to the mail host.
type mxHere struct{}

func (mxHere) LookupMX(context.Context, string) ([]*net.MX, error) {
	return []*net.MX{{Host: "mail.example.net.", Pref: 10}}, nil
}

// noRecords answers every other lookup with "no such record".
type noRecords struct{}

func notFound(name string) error {
	return &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (noRecords) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	return nil, notFound(host)
}
func (noRecords) LookupTXT(_ context.Context, name string) ([]string, error) {
	return nil, notFound(name)
}
func (noRecords) LookupSRV(_ context.Context, _, _, name string) (string, []*net.SRV, error) {
	return "", nil, notFound(name)
}
func (noRecords) LookupAddr(_ context.Context, addr string) ([]string, error) {
	return nil, notFound(addr)
}

type env struct {
	svc     *control.Service
	srv     *httptest.Server
	admin   control.Actor // signed in with a password
	session string        // their session secret
	write   string        // write token
	read    string        // read token
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.New(memstore.New())
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, panzerschrank.KeySize)
	rand.Read(key)
	box, err := panzerschrank.New(key)
	if err != nil {
		t.Fatal(err)
	}
	return newEnvWith(t, control.Config{Store: st, Secrets: box, Mail: &fakeMail{}})
}

// newEnvWith is newEnv with the store, secrets, mail service and data
// directory of cfg.
func newEnvWith(t *testing.T, cfg control.Config) *env {
	t.Helper()
	ctx := context.Background()
	cfg.MXResolver, cfg.Resolver = mxHere{}, noRecords{}
	cfg.Interfaces = func() ([]netip.Addr, error) { return nil, nil }
	svc, err := control.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, session, err := svc.Setup(ctx, svc.SetupCode(), control.Credentials{Email: "admin@example.org", Password: newPassword(), ClientIP: "192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := svc.SessionActor(ctx, session)
	if err != nil {
		t.Fatal(err)
	}
	host := "mail.example.net"
	if _, err := svc.UpdateSettings(ctx, admin, control.SettingsUpdate{MailHost: &host}); err != nil {
		t.Fatal(err)
	}
	e := &env{svc: svc, admin: admin, session: session}
	e.write = e.token(t, "write")
	e.read = e.token(t, "read")
	mux := http.NewServeMux()
	mux.Handle(Path, Handler(svc, "test"))
	// The authorization server, with the session in the cookie "s".
	oauth := svc.OAuthHandler(func(r *http.Request) string {
		c, err := r.Cookie("s")
		if err != nil {
			return ""
		}
		return c.Value
	}, func(*http.Request) string { return "192.0.2.1" })
	for _, p := range []string{control.OAuthBasePath + "/", control.OAuthServerMetadataPath, control.OAuthResourceMetadataPath} {
		mux.Handle(p, oauth)
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) token(t *testing.T, access string) string {
	t.Helper()
	// Write tokens here may forward outside: the tools are tested, not
	// that restriction (internal/control tests it).
	tok, err := e.svc.CreateToken(context.Background(), e.admin, access+" token", access, 0,
		control.TokenOptions{MayForwardOutside: access == "write"})
	if err != nil {
		t.Fatal(err)
	}
	return tok.Secret
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func (e *env) connect(t *testing.T, token string) *sdk.ClientSession {
	t.Helper()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint:             e.srv.URL + Path,
		HTTPClient:           &http.Client{Transport: bearer{token}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// run runs a tool and returns its structured output, or fails the test
// when the tool reports an error.
func run[T any](t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s: %s", name, text(res))
	}
	var out T
	b, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("%s: %s: %v", name, b, err)
	}
	return out
}

// failing runs a tool that must fail and returns its message.
func failing(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if !res.IsError {
		t.Fatalf("%s did not fail", name)
	}
	return text(res)
}

func text(res *sdk.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, " ")
}

// wantTools is every tool, sorted. A new tool is added here and to
// docs/MCP.md.
var wantTools = []string{
	"activate_mail_domain", "backup_status", "cancel_mail_import", "check_deliverability", "check_mail_domain", "clear_mailbox_forwarding", "clear_mailbox_out_of_office",
	"create_mailbox", "delete_mail_alias", "delete_mail_domain", "delete_mail_organisation", "delete_mailbox", "enable_mail_domain",
	"get_deliverability_check", "get_mail_health", "get_mail_records", "get_mail_status", "get_mail_traffic", "get_mailbox", "get_mailbox_restore", "get_mailbox_rules", "get_mailbox_setup",
	"get_settings", "get_tls_reports", "get_update_status", "list_activity", "list_backup_runs", "list_backup_snapshots", "list_mail_aliases", "list_mail_domains", "list_mail_imports",
	"list_mail_organisations", "list_mail_queue", "list_mailbox_app_passwords", "list_mailbox_backups", "list_mailboxes", "remove_mailbox_access",
	"revoke_mailbox_app_password",
	"run_backup_now", "set_mail_alias", "set_mail_domain_ai_access", "set_mail_domain_client_host",
	"set_mail_domain_organisation", "set_mail_domain_plus_addressing", "set_mail_domain_signature", "set_mail_organisation", "set_mailbox_access", "set_mailbox_ai_access", "set_mailbox_display_name",
	"set_mailbox_forwarding", "set_mailbox_kind", "set_mailbox_limits", "set_mailbox_may_forward", "set_mailbox_out_of_office",
	"set_resource_booking", "unblock_mailbox", "update_settings",
}

func TestToolList(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, e.read)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" || tool.Title == "" || tool.Annotations == nil {
			t.Errorf("%s: missing description, title or annotations", tool.Name)
		}
		// No tool takes a password or writes DNS records.
		schema, _ := json.Marshal(tool.InputSchema)
		if strings.Contains(string(schema), `"password"`) {
			t.Errorf("%s takes a password", tool.Name)
		}
		// No tool starts a restore, changes a backup target, leaves a
		// mailbox out or shows the recovery key (backups.go).
		if tool.Name == "restore_mailbox" || strings.Contains(tool.Name, "backup_target") || strings.Contains(tool.Name, "recovery") ||
			strings.Contains(tool.Name, "backup_excluded") || strings.Contains(tool.Name, "retention") || strings.Contains(tool.Name, "backup_schedule") ||
			strings.Contains(tool.Name, "set_up_") {
			t.Errorf("unexpected tool %s", tool.Name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, wantTools) {
		t.Fatalf("tools:\n%v\nwant\n%v", names, wantTools)
	}
	if init := cs.InitializeResult(); init == nil || !strings.Contains(init.Instructions, "never changes DNS") {
		t.Fatalf("instructions: %+v", init)
	}
}

// post sends a bare MCP request with the Authorization header auth ("":
// none).
func (e *env) post(t *testing.T, auth string) (int, string, string) {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	req, _ := http.NewRequest("POST", e.srv.URL+Path, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header.Get("WWW-Authenticate")
}

func TestAuthentication(t *testing.T) {
	e := newEnv(t)
	if code, body, _ := e.post(t, "Bearer "+e.write); code != 200 || !strings.Contains(body, "list_mail_domains") {
		t.Fatalf("valid token: %d %s", code, body)
	}
	// No token, the wrong scheme, an unknown token and a mailbox's app
	// password are all refused.
	for _, auth := range []string{"", "Basic abc", "Bearer ", "Bearer oma_unknown", "Bearer op_someapppassword", "Bearer " + e.write + "x"} {
		code, body, challenge := e.post(t, auth)
		if code != http.StatusUnauthorized || !strings.HasPrefix(challenge, "Bearer") || strings.Contains(body, "list_mail_domains") {
			t.Fatalf("%q: %d %q %s", auth, code, challenge, body)
		}
	}
	// A cookie is not a credential here.
	req, _ := http.NewRequest("POST", e.srv.URL+Path, strings.NewReader(`{}`))
	req.AddCookie(&http.Cookie{Name: "ownmail_session", Value: "anything"})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("cookie: %d", resp.StatusCode)
	}
	// Browsers' cross-site requests are refused even with a token.
	req, _ = http.NewRequest("POST", e.srv.URL+Path, strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+e.write)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site: %d", resp.StatusCode)
	}
}

// TestRevoke: a revoked token stops at once, also for a client that
// connected with it before.
func TestRevoke(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tok, err := e.svc.CreateToken(ctx, e.admin, "short-lived", "write", 0)
	if err != nil {
		t.Fatal(err)
	}
	cs := e.connect(t, tok.Secret)
	run[mailDomainsOutput](t, cs, "list_mail_domains", nil)
	if err := e.svc.DeleteToken(ctx, e.admin, tok.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.post(t, "Bearer "+tok.Secret); code != http.StatusUnauthorized {
		t.Fatalf("revoked: %d", code)
	}
	if _, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_mail_domains"}); err == nil {
		t.Fatal("call with a revoked token worked")
	}
}

func TestReadOnlyToken(t *testing.T) {
	e := newEnv(t)
	w := e.connect(t, e.write)
	run[mailDomainOutput](t, w, "enable_mail_domain", map[string]any{"domain": "example.com"})
	r := e.connect(t, e.read)
	if out := run[mailDomainsOutput](t, r, "list_mail_domains", nil); len(out.MailDomains) != 1 {
		t.Fatalf("read: %+v", out)
	}
	run[settingsOutput](t, r, "get_settings", nil)
	run[activityOutput](t, r, "list_activity", nil)
	if msg := failing(t, r, "enable_mail_domain", map[string]any{"domain": "example.net"}); !strings.Contains(msg, "only read") {
		t.Fatalf("write with read token: %s", msg)
	}
	if msg := failing(t, r, "update_settings", map[string]any{"mail_greylisting": true}); !strings.Contains(msg, "only read") {
		t.Fatalf("settings with read token: %s", msg)
	}
}

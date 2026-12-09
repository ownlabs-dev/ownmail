package jmap

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/dav"
	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
	"github.com/ownlabs-dev/ownmail/internal/mail/server"
	"github.com/ownlabs-dev/ownmail/internal/mail/signin"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
	"github.com/ownlabs-dev/ownmail/internal/mail/web"
)

var (
	idAlice = mailtest.ID('a')
	idBob   = mailtest.ID('b')
	idTeam  = mailtest.ID('c')
	idRead  = mailtest.ID('d')
	idCarol = mailtest.ID('e')
)

type env struct {
	t    *testing.T
	srv  *server.Server
	http *httptest.Server
	dav  *dav.Handler
}

func newEnv(t *testing.T) *env {
	t.Helper()
	srv, err := server.New(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		FreeBytes: func() (int64, error) { return 10 << 30, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Store().Close() })
	cfg := &config.Config{
		Hostname:     "mail.example.net",
		Certificates: []config.Certificate{mailtest.Cert(t, "mail.example.net", false)},
		Domains:      []config.Domain{{Name: "example.org"}},
		Mailboxes: []config.Mailbox{
			{StorageID: idAlice, Address: "alice@example.org", DisplayName: "Alice", PasswordHash: mailtest.CheapHash("alice-pw")},
			{StorageID: idBob, Address: "bob@example.org", PasswordHash: mailtest.CheapHash("bob-pw")},
			{StorageID: idCarol, Address: "carol@example.org", PasswordHash: mailtest.CheapHash("carol-pw")},
			{StorageID: idTeam, Address: "team@example.org", Kind: config.KindShared, Grants: []config.Grant{
				{StorageID: idAlice, Rights: []string{"write", "send-as"}}}},
			{StorageID: idRead, Address: "news@example.org", Kind: config.KindShared, Grants: []config.Grant{
				{StorageID: idAlice, Rights: []string{"read"}}}},
		},
	}
	if err := srv.Load(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := dav.New(dav.Options{Backend: srv, Logger: quiet, BookInline: 5 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go d.Run(ctx)
	h := New(Options{Backend: srv, Logger: quiet, Calendars: d})
	e := &env{t: t, srv: srv, dav: d}
	e.http = httptest.NewServer(web.Handler(web.Options{JMAP: h, DAV: d}))
	t.Cleanup(e.http.Close)
	return e
}

func (e *env) deliver(sid, folder, msg string, flags ...string) {
	e.t.Helper()
	if _, err := e.srv.Store().Append(context.Background(), sid, folder, strings.NewReader(strings.ReplaceAll(msg, "\n", "\r\n")),
		storage.AppendOptions{Flags: flags}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) do(user, pass, method, path, ctype string, body io.Reader) *http.Response {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.http.URL+path, body)
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

// call runs one JMAP request as alice and returns its method responses.
func (e *env) call(user, pass string, calls ...[]any) [][]any {
	e.t.Helper()
	body, _ := json.Marshal(map[string]any{
		"using":       []string{capCore, capMail, capSubmit, capVacation, capContacts, capCalendars},
		"methodCalls": calls,
	})
	resp := e.do(user, pass, "POST", "/jmap/api", "application/json", strings.NewReader(string(body)))
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		e.t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	var out struct {
		MethodResponses [][]any `json:"methodResponses"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		e.t.Fatal(err)
	}
	return out.MethodResponses
}

func (e *env) alice(calls ...[]any) [][]any { return e.call("alice@example.org", "alice-pw", calls...) }

func args(r []any) map[string]any { return r[1].(map[string]any) }

func want(t *testing.T, r []any, name string) map[string]any {
	t.Helper()
	if r[0] != name {
		t.Fatalf("got %v, want %s", r, name)
	}
	return args(r)
}

func ids(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestSessionAndSignIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	resp := e.do("", "", "GET", "/.well-known/jmap", "", nil)
	if resp.StatusCode != http.StatusTemporaryRedirect || resp.Header.Get("Location") != sessionPath {
		t.Fatalf("well-known %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp := e.do("", "", "GET", sessionPath, "", nil); resp.StatusCode != 401 {
		t.Fatalf("anonymous %d", resp.StatusCode)
	}
	if resp := e.do("alice@example.org", "wrong", "GET", sessionPath, "", nil); resp.StatusCode != 401 {
		t.Fatalf("wrong password %d", resp.StatusCode)
	}
	resp = e.do("alice@example.org", "alice-pw", "GET", sessionPath, "", nil)
	var s struct {
		Accounts        map[string]map[string]any `json:"accounts"`
		PrimaryAccounts map[string]string         `json:"primaryAccounts"`
		APIURL          string                    `json:"apiUrl"`
		Username        string                    `json:"username"`
	}
	json.NewDecoder(resp.Body).Decode(&s)
	if len(s.Accounts) != 3 || s.PrimaryAccounts[capMail] != idAlice || s.Username != "alice@example.org" ||
		!strings.HasSuffix(s.APIURL, apiPath) {
		t.Fatalf("session %+v", s)
	}
	if s.Accounts[idRead]["isReadOnly"] != true || s.Accounts[idTeam]["isReadOnly"] != false || s.Accounts[idAlice]["isPersonal"] != true {
		t.Fatalf("accounts %+v", s.Accounts)
	}
	// Bob reaches only his own.
	r := e.call("bob@example.org", "bob-pw", []any{"Mailbox/get", map[string]any{"accountId": idAlice}, "0"})
	if want(t, r[0], "error")["type"] != "accountNotFound" {
		t.Fatalf("other account %v", r)
	}
	// Request errors.
	resp = e.do("alice@example.org", "alice-pw", "POST", apiPath, "application/json",
		strings.NewReader(`{"using":["urn:x"],"methodCalls":[]}`))
	if resp.StatusCode != 400 {
		t.Fatalf("unknown capability %d", resp.StatusCode)
	}
	r = e.alice([]any{"Nope/get", map[string]any{}, "0"}, []any{"Core/echo", map[string]any{"x": 1.0}, "1"})
	if want(t, r[0], "error")["type"] != "unknownMethod" || want(t, r[1], "Core/echo")["x"] != 1.0 {
		t.Fatalf("calls %v", r)
	}
}

func TestReadMail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.deliver(idAlice, "INBOX", `Message-ID: <one@x>
From: Ann Example <ann@other.test>
To: alice@example.org
Subject: =?utf-8?q?Gr=C3=BC=C3=9Fe?=
Date: Mon, 02 Jan 2026 10:00:00 +0000
Content-Type: multipart/mixed; boundary=b

--b
Content-Type: text/plain; charset=utf-8

Hello Alice, the report is attached.
--b
Content-Type: application/pdf
Content-Disposition: attachment; filename=report.pdf
Content-Transfer-Encoding: base64

JVBERi0xLjQgZGF0YQ==
--b--
`)
	e.deliver(idAlice, "INBOX", `Message-ID: <two@x>
In-Reply-To: <one@x>
From: alice@example.org
To: ann@other.test
Subject: Re: Grüße
Date: Mon, 02 Jan 2026 11:00:00 +0000

Thanks!
`, storage.FlagSeen)

	r := e.alice(
		[]any{"Email/query", map[string]any{"accountId": idAlice, "sort": []any{map[string]any{"property": "sentAt", "isAscending": true}},
			"calculateTotal": true}, "q"},
		[]any{"Email/get", map[string]any{"accountId": idAlice, "#ids": map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
			"properties":          []string{"threadId", "subject", "from", "keywords", "hasAttachment", "preview", "attachments", "mailboxIds", "textBody", "bodyValues", "header:X-Missing"},
			"fetchTextBodyValues": true}, "g"},
		[]any{"Mailbox/get", map[string]any{"accountId": idAlice}, "m"},
	)
	q := want(t, r[0], "Email/query")
	if q["total"] != 2.0 {
		t.Fatalf("query %v", q)
	}
	list := want(t, r[1], "Email/get")["list"].([]any)
	if len(list) != 2 {
		t.Fatalf("get %v", r[1])
	}
	one, two := list[0].(map[string]any), list[1].(map[string]any)
	if one["subject"] != "Grüße" || one["hasAttachment"] != true || !strings.HasPrefix(one["preview"].(string), "Hello Alice") {
		t.Fatalf("one %v", one)
	}
	from := one["from"].([]any)[0].(map[string]any)
	if from["name"] != "Ann Example" || from["email"] != "ann@other.test" {
		t.Fatalf("from %v", from)
	}
	atts := one["attachments"].([]any)
	if len(atts) != 1 || atts[0].(map[string]any)["name"] != "report.pdf" || atts[0].(map[string]any)["type"] != "application/pdf" {
		t.Fatalf("attachments %v", atts)
	}
	tb := one["textBody"].([]any)[0].(map[string]any)
	bv := one["bodyValues"].(map[string]any)[tb["partId"].(string)].(map[string]any)
	if !strings.Contains(bv["value"].(string), "report is attached") {
		t.Fatalf("body values %v", one["bodyValues"])
	}
	if one["threadId"] != two["threadId"] || one["header:X-Missing"] != nil {
		t.Fatalf("threads %v %v", one["threadId"], two["threadId"])
	}
	if kw := two["keywords"].(map[string]any); kw["$seen"] != true {
		t.Fatalf("keywords %v", kw)
	}
	boxes := want(t, r[2], "Mailbox/get")["list"].([]any)
	var inbox map[string]any
	for _, b := range boxes {
		if b.(map[string]any)["role"] == "inbox" {
			inbox = b.(map[string]any)
		}
	}
	if inbox["totalEmails"] != 2.0 || inbox["unreadEmails"] != 1.0 || inbox["totalThreads"] != 1.0 {
		t.Fatalf("inbox %v", inbox)
	}

	// Downloading the attachment.
	blob := atts[0].(map[string]any)["blobId"].(string)
	resp := e.do("alice@example.org", "alice-pw", "GET", "/jmap/download/"+idAlice+"/"+blob+"/report.pdf?type=application/pdf", "", nil)
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(b) != "%PDF-1.4 data" || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") ||
		resp.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("download %d %q %v", resp.StatusCode, b, resp.Header)
	}
	// Bob cannot.
	if resp := e.do("bob@example.org", "bob-pw", "GET", "/jmap/download/"+idAlice+"/"+blob+"/x", "", nil); resp.StatusCode != 404 {
		t.Fatalf("bob downloads %d", resp.StatusCode)
	}

	// Threads, searching, snippets.
	r = e.alice(
		[]any{"Thread/get", map[string]any{"accountId": idAlice, "ids": []string{one["threadId"].(string)}}, "t"},
		[]any{"Email/query", map[string]any{"accountId": idAlice, "filter": map[string]any{"text": "report"}}, "s1"},
		[]any{"Email/query", map[string]any{"accountId": idAlice, "filter": map[string]any{"from": "ann@other"}}, "s2"},
		[]any{"Email/query", map[string]any{"accountId": idAlice, "collapseThreads": true}, "s3"},
		[]any{"Email/query", map[string]any{"accountId": idAlice, "filter": map[string]any{"operator": "NOT",
			"conditions": []any{map[string]any{"hasKeyword": "$seen"}}}}, "s4"},
		[]any{"SearchSnippet/get", map[string]any{"accountId": idAlice, "filter": map[string]any{"text": "report"}, "emailIds": []string{one["id"].(string)}}, "sn"},
	)
	if got := ids(want(t, r[0], "Thread/get")["list"].([]any)[0].(map[string]any)["emailIds"]); len(got) != 2 || got[0] != one["id"] {
		t.Fatalf("thread %v", got)
	}
	for i := 1; i <= 4; i++ {
		got := ids(want(t, r[i], "Email/query")["ids"])
		if len(got) != 1 || got[0] != one["id"] && i != 3 {
			t.Fatalf("query %d: %v", i, got)
		}
	}
	sn := want(t, r[5], "SearchSnippet/get")["list"].([]any)[0].(map[string]any)
	if !strings.Contains(sn["preview"].(string), "<mark>report</mark>") {
		t.Fatalf("snippet %v", sn)
	}
}

func mailboxID(t *testing.T, e *env, user, pass, account, role string) string {
	t.Helper()
	r := e.call(user, pass, []any{"Mailbox/query", map[string]any{"accountId": account, "filter": map[string]any{"role": role}}, "0"})
	got := ids(want(t, r[0], "Mailbox/query")["ids"])
	if len(got) != 1 {
		t.Fatalf("no %s mailbox: %v", role, r)
	}
	return got[0]
}

func TestWriteAndSend(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	drafts := mailboxID(t, e, "alice@example.org", "alice-pw", idAlice, "drafts")
	sent := mailboxID(t, e, "alice@example.org", "alice-pw", idAlice, "sent")
	r := e.alice([]any{"Email/get", map[string]any{"accountId": idAlice, "ids": []string{}}, "0"},
		[]any{"Identity/get", map[string]any{"accountId": idAlice}, "1"})
	state0 := want(t, r[0], "Email/get")["state"].(string)
	idents := want(t, r[1], "Identity/get")["list"].([]any)
	if len(idents) != 1 || idents[0].(map[string]any)["email"] != "alice@example.org" {
		t.Fatalf("identities %v", idents)
	}
	identity := idents[0].(map[string]any)["id"].(string)
	if idents[0].(map[string]any)["textSignature"] != "" {
		t.Fatalf("signature before one was set: %v", idents[0])
	}
	// The person's signature, as text and as HTML; the state changes with it.
	identState := want(t, r[1], "Identity/get")["state"]
	if err := e.srv.Store().SetSignature(t.Context(), idAlice, "Alice <A>\nExample"); err != nil {
		t.Fatal(err)
	}
	g := want(t, e.alice([]any{"Identity/get", map[string]any{"accountId": idAlice}, "0"})[0], "Identity/get")
	if id0 := g["list"].([]any)[0].(map[string]any); id0["textSignature"] != "Alice <A>\nExample" || id0["htmlSignature"] != "Alice &lt;A&gt;<br>Example" || g["state"] == identState {
		t.Fatalf("signature %v", g)
	}

	// An upload to attach.
	resp := e.do("alice@example.org", "alice-pw", "POST", "/jmap/upload/"+idAlice+"/", "text/csv", strings.NewReader("a,b\n1,2\n"))
	var up map[string]any
	json.NewDecoder(resp.Body).Decode(&up)
	if resp.StatusCode != 201 || up["size"] != 8.0 {
		t.Fatalf("upload %d %v", resp.StatusCode, up)
	}

	r = e.alice(
		[]any{"Email/set", map[string]any{"accountId": idAlice, "create": map[string]any{"d1": map[string]any{
			"mailboxIds":  map[string]bool{drafts: true},
			"keywords":    map[string]bool{"$draft": true, "$seen": true},
			"from":        []any{map[string]any{"name": "Alice", "email": "alice@example.org"}},
			"to":          []any{map[string]any{"email": "bob@example.org"}},
			"subject":     "Numbers",
			"bodyValues":  map[string]any{"t": map[string]any{"value": "See the table."}},
			"textBody":    []any{map[string]any{"partId": "t", "type": "text/plain"}},
			"attachments": []any{map[string]any{"blobId": up["blobId"], "type": "text/csv", "name": "table.csv"}},
		}}}, "c"},
		[]any{"EmailSubmission/set", map[string]any{"accountId": idAlice,
			"create": map[string]any{"s1": map[string]any{"identityId": identity, "emailId": "#d1"}},
			"onSuccessUpdateEmail": map[string]any{"#s1": map[string]any{
				"mailboxIds/" + drafts: nil, "mailboxIds/" + sent: true, "keywords/$draft": nil}}}, "s"},
	)
	created := want(t, r[0], "Email/set")["created"].(map[string]any)["d1"].(map[string]any)
	sub := want(t, r[1], "EmailSubmission/set")
	if sub["created"] == nil {
		t.Fatalf("not sent: %v", sub)
	}
	follow := want(t, r[2], "Email/set")
	if _, ok := follow["updated"].(map[string]any)[created["id"].(string)]; !ok {
		t.Fatalf("follow-up %v", follow)
	}

	// The draft is now a sent message; the changes say so.
	r = e.alice(
		[]any{"Email/get", map[string]any{"accountId": idAlice, "ids": []string{created["id"].(string)}, "properties": []string{"mailboxIds", "keywords", "attachments", "sender", "from"}}, "g"},
		[]any{"Email/changes", map[string]any{"accountId": idAlice, "sinceState": state0}, "ch"},
		[]any{"Mailbox/changes", map[string]any{"accountId": idAlice, "sinceState": state0}, "mc"},
	)
	got := want(t, r[0], "Email/get")["list"].([]any)[0].(map[string]any)
	if got["mailboxIds"].(map[string]any)[sent] != true || got["keywords"].(map[string]any)["$draft"] != nil ||
		len(got["attachments"].([]any)) != 1 {
		t.Fatalf("sent message %v", got)
	}
	ch := want(t, r[1], "Email/changes")
	if c := ids(ch["created"]); len(c) != 1 || c[0] != created["id"] {
		t.Fatalf("changes %v", ch)
	}
	if mc := want(t, r[2], "Mailbox/changes"); len(ids(mc["updated"])) != 2 {
		t.Fatalf("mailbox changes %v", mc)
	}

	// Bob got it, without a Bcc and with the attachment.
	bobInbox := mailboxID(t, e, "bob@example.org", "bob-pw", idBob, "inbox")
	deadline := time.Now().Add(5 * time.Second)
	for {
		r = e.call("bob@example.org", "bob-pw",
			[]any{"Email/query", map[string]any{"accountId": idBob, "filter": map[string]any{"inMailbox": bobInbox}}, "q"},
			[]any{"Email/get", map[string]any{"accountId": idBob, "#ids": map[string]any{"resultOf": "q", "name": "Email/query", "path": "/ids"},
				"properties": []string{"subject", "hasAttachment", "from"}}, "g"})
		if l := want(t, r[1], "Email/get")["list"].([]any); len(l) == 1 {
			m := l[0].(map[string]any)
			if m["subject"] != "Numbers" || m["hasAttachment"] != true {
				t.Fatalf("bob got %v", m)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("bob got nothing")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Sending as someone else is refused.
	r = e.alice([]any{"Email/set", map[string]any{"accountId": idAlice, "create": map[string]any{"x": map[string]any{
		"mailboxIds": map[string]bool{drafts: true}, "from": []any{map[string]any{"email": "bob@example.org"}},
		"to": []any{map[string]any{"email": "carol@example.org"}}, "subject": "fake"}}}, "0"})
	if nc := want(t, r[0], "Email/set")["notCreated"].(map[string]any)["x"].(map[string]any); nc["type"] != "invalidProperties" {
		t.Fatalf("send as bob %v", nc)
	}

	// Destroying.
	r = e.alice([]any{"Email/set", map[string]any{"accountId": idAlice, "destroy": []string{created["id"].(string)}}, "0"})
	if d := ids(want(t, r[0], "Email/set")["destroyed"]); len(d) != 1 {
		t.Fatalf("destroy %v", r)
	}
}

func TestMailboxesAndSharedRights(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.alice([]any{"Mailbox/set", map[string]any{"accountId": idAlice, "create": map[string]any{
		"p": map[string]any{"name": "Projects"},
		"c": map[string]any{"name": "Apollo", "parentId": "#p"},
	}}, "0"}, []any{"Mailbox/get", map[string]any{"accountId": idAlice, "properties": []string{"name", "parentId"}}, "1"})
	created := want(t, r[0], "Mailbox/set")["created"].(map[string]any)
	p, c := created["p"].(map[string]any)["id"].(string), created["c"].(map[string]any)["id"].(string)
	found := false
	for _, b := range want(t, r[1], "Mailbox/get")["list"].([]any) {
		m := b.(map[string]any)
		if m["id"] == c && m["name"] == "Apollo" && m["parentId"] == p {
			found = true
		}
	}
	if !found {
		t.Fatalf("child not found: %v", r[1])
	}
	r = e.alice([]any{"Mailbox/set", map[string]any{"accountId": idAlice, "destroy": []string{p}}, "0"},
		[]any{"Mailbox/set", map[string]any{"accountId": idAlice, "update": map[string]any{c: map[string]any{"name": "Gemini"}}}, "1"})
	if want(t, r[0], "Mailbox/set")["notDestroyed"].(map[string]any)[p].(map[string]any)["type"] != "mailboxHasChild" {
		t.Fatalf("destroy parent %v", r[0])
	}
	if _, ok := want(t, r[1], "Mailbox/set")["updated"].(map[string]any)[c]; !ok {
		t.Fatalf("rename %v", r[1])
	}
	folders, _ := e.srv.Store().ListFolders(context.Background(), idAlice)
	if !strings.Contains(func() string {
		var s []string
		for _, f := range folders {
			s = append(s, f.Name)
		}
		return strings.Join(s, ",")
	}(), "Projects/Gemini") {
		t.Fatalf("folders %v", folders)
	}

	// Read only: the own read state alone.
	e.deliver(idRead, "INBOX", "Subject: news\n\nhello\n")
	r = e.alice([]any{"Email/query", map[string]any{"accountId": idRead}, "q"})
	nid := ids(want(t, r[0], "Email/query")["ids"])[0]
	r = e.alice(
		[]any{"Email/set", map[string]any{"accountId": idRead, "update": map[string]any{nid: map[string]any{"keywords/$seen": true}}}, "0"},
		[]any{"Email/set", map[string]any{"accountId": idRead, "update": map[string]any{nid: map[string]any{"keywords/$flagged": true}}}, "1"},
		[]any{"Email/set", map[string]any{"accountId": idRead, "destroy": []string{nid}}, "2"},
		[]any{"Mailbox/set", map[string]any{"accountId": idRead, "create": map[string]any{"x": map[string]any{"name": "X"}}}, "3"},
	)
	if u, _ := want(t, r[0], "Email/set")["updated"].(map[string]any); u == nil {
		t.Fatalf("seen %v", r[0])
	}
	if want(t, r[1], "Email/set")["notUpdated"].(map[string]any)[nid].(map[string]any)["type"] != "forbidden" {
		t.Fatalf("flagged %v", r[1])
	}
	if want(t, r[2], "error")["type"] != "accountReadOnly" || want(t, r[3], "error")["type"] != "accountReadOnly" {
		t.Fatalf("read only %v %v", r[2], r[3])
	}
	// The read state is alice's own.
	items, _ := e.srv.Store().QueryMail(context.Background(), idRead, storage.MailFilter{}, "")
	if items[0].HasFlag(storage.FlagSeen) {
		t.Fatal("stored \\Seen changed")
	}

	// Copying from the shared mailbox into the own one.
	inbox := mailboxID(t, e, "alice@example.org", "alice-pw", idAlice, "inbox")
	r = e.alice([]any{"Email/copy", map[string]any{"fromAccountId": idRead, "accountId": idAlice,
		"create": map[string]any{"k": map[string]any{"id": nid, "mailboxIds": map[string]bool{inbox: true}}}}, "0"})
	if want(t, r[0], "Email/copy")["created"] == nil {
		t.Fatalf("copy %v", r)
	}
}

func TestPushAndVacation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	resp := e.do("alice@example.org", "alice-pw", "GET", "/jmap/eventsource?types=*&closeafter=state&ping=0", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("event source %d", resp.StatusCode)
	}
	done := make(chan string, 1)
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		var lines []string
		for sc.Scan() {
			lines = append(lines, sc.Text())
		}
		done <- strings.Join(lines, "\n")
	}()
	time.Sleep(100 * time.Millisecond)
	e.deliver(idAlice, "INBOX", "Subject: ping\n\nx\n")
	select {
	case s := <-done:
		if !strings.Contains(s, "event: state") || !strings.Contains(s, `"StateChange"`) || !strings.Contains(s, idAlice) {
			t.Fatalf("events %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no state event")
	}

	r := e.alice([]any{"VacationResponse/set", map[string]any{"accountId": idAlice, "update": map[string]any{"singleton": map[string]any{
		"isEnabled": true, "subject": "Away", "textBody": "Back on Monday.", "fromDate": "2026-12-20T00:00:00Z", "toDate": "2027-01-04T00:00:00Z"}}}, "0"},
		[]any{"VacationResponse/get", map[string]any{"accountId": idAlice}, "1"})
	if _, ok := want(t, r[0], "VacationResponse/set")["updated"].(map[string]any)["singleton"]; !ok {
		t.Fatalf("set %v", r[0])
	}
	v := want(t, r[1], "VacationResponse/get")["list"].([]any)[0].(map[string]any)
	if v["isEnabled"] != true || v["subject"] != "Away" || v["fromDate"] != "2026-12-20T00:00:00Z" || v["toDate"] != "2027-01-04T00:00:00Z" {
		t.Fatalf("vacation %v", v)
	}
	// Only managers may see another mailbox's reply.
	r = e.alice([]any{"VacationResponse/get", map[string]any{"accountId": idRead}, "0"})
	if want(t, r[0], "error")["type"] != "forbidden" {
		t.Fatalf("other %v", r)
	}
}

// Case folding that changes byte lengths never cuts a match wrongly.
func TestHighlightFolding(t *testing.T) {
	t.Parallel()
	if got := highlight("ȺȺȺȺȺȺx", []string{"x"}); got != "ȺȺȺȺȺȺ<mark>x</mark>" {
		t.Fatalf("got %q", got)
	}
	if got := highlight("Straße <b>", []string{"STRASSE", "straße"}); got != "<mark>Straße</mark> &lt;b&gt;" {
		t.Fatalf("got %q", got)
	}
	if got := highlight("ⱥbc", []string{"Ⱥ"}); got != "<mark>ⱥ</mark>bc" {
		t.Fatalf("got %q", got)
	}
}

// A back-reference names the response by call id and name: the implicit
// Email/set of a submission can be referred to.
func TestResultReferenceByName(t *testing.T) {
	t.Parallel()
	responses := []invocation{
		{Name: "EmailSubmission/set", Args: json.RawMessage(`{"created":{}}`), ID: "c"},
		{Name: "Email/set", Args: json.RawMessage(`{"updated":{"e1":null},"destroyed":["e2"]}`), ID: "c"},
	}
	out, err := resolveRefs(json.RawMessage(`{"#ids":{"resultOf":"c","name":"Email/set","path":"/destroyed"}}`), responses)
	if err != nil || string(out) != `{"ids":["e2"]}` {
		t.Fatalf("%s %v", out, err)
	}
	if _, err := resolveRefs(json.RawMessage(`{"#ids":{"resultOf":"c","name":"Email/get","path":"/list"}}`), responses); err == nil {
		t.Fatal("unknown response accepted")
	}
}

// A message as a page: harmless by its policy, pictures of the message
// inside, pictures from the internet only when asked for.
func TestView(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.deliver(idAlice, "INBOX", `Subject: html
Content-Type: multipart/related; boundary=r

--r
Content-Type: text/html; charset=utf-8

<meta http-equiv="refresh" content="0;url=https://evil.test/"><p>Hi <img src="cid:logo@x"> <img src="https://tracker.test/p.gif"></p><script>alert(1)</script>
--r
Content-Type: image/png
Content-ID: <logo@x>
Content-Transfer-Encoding: base64

iVBORw0KGgo=
--r--
`)
	r := e.alice([]any{"Email/query", map[string]any{"accountId": idAlice}, "q"})
	id := ids(want(t, r[0], "Email/query")["ids"])[0]
	resp := e.do("alice@example.org", "alice-pw", "GET", "/jmap/view/"+idAlice+"/"+id, "", nil)
	b, _ := io.ReadAll(resp.Body)
	page := string(b)
	csp := resp.Header.Get("Content-Security-Policy")
	if resp.StatusCode != 200 || !strings.HasPrefix(csp, "sandbox") || strings.Contains(csp, "allow-scripts") ||
		strings.Contains(csp, "allow-same-origin") || strings.Contains(csp, "https:") {
		t.Fatalf("%d %q", resp.StatusCode, csp)
	}
	if !strings.Contains(page, "data:image/png;base64,iVBORw0KGgo=") || strings.Contains(page, "http-equiv") ||
		resp.Header.Get(remoteImageHeader) != "1" {
		t.Fatalf("page %q", page)
	}
	resp = e.do("alice@example.org", "alice-pw", "GET", "/jmap/view/"+idAlice+"/"+id+"?images=1", "", nil)
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "img-src data: https:") {
		t.Fatalf("images %q", resp.Header.Get("Content-Security-Policy"))
	}
	// Plain text is escaped.
	e.deliver(idAlice, "INBOX", "Subject: text\n\n<b>not bold</b> https://example.org/x\n")
	r = e.alice([]any{"Email/query", map[string]any{"accountId": idAlice, "filter": map[string]any{"subject": "text"}}, "q"})
	id = ids(want(t, r[0], "Email/query")["ids"])[0]
	resp = e.do("alice@example.org", "alice-pw", "GET", "/jmap/view/"+idAlice+"/"+id, "", nil)
	b, _ = io.ReadAll(resp.Body)
	if !strings.Contains(string(b), "&lt;b&gt;not bold&lt;/b&gt;") || !strings.Contains(string(b), `<a href="https://example.org/x"`) ||
		resp.Header.Get(remoteImageHeader) != "0" {
		t.Fatalf("text %q", b)
	}
	// Another mailbox's message is not found.
	if resp := e.do("bob@example.org", "bob-pw", "GET", "/jmap/view/"+idAlice+"/"+id, "", nil); resp.StatusCode != 404 {
		t.Fatalf("bob %d", resp.StatusCode)
	}
}

// The session of the mailbox area signs in without a password; without it
// a browser is not asked for one.
func TestSessionSignIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	alice, _ := e.srv.Directory().MailboxByStorageID(idAlice)
	h := New(Options{Backend: e.srv, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), SessionCookie: "s",
		Authenticate: func(r *http.Request) (signin.Grant, bool) {
			if c, err := r.Cookie("s"); err == nil && c.Value == "good" {
				return signin.Grant{Mailbox: *alice}, true
			}
			return signin.Grant{}, false
		}})
	srv := httptest.NewServer(web.Handler(web.Options{JMAP: h}))
	defer srv.Close()
	get := func(cookie string) *http.Response {
		req, _ := http.NewRequest("GET", srv.URL+sessionPath, nil)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "s", Value: cookie})
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	if resp := get("good"); resp.StatusCode != 200 {
		t.Fatalf("session %d", resp.StatusCode)
	}
	if resp := get("bad"); resp.StatusCode != 401 || resp.Header.Get("WWW-Authenticate") != "" {
		t.Fatalf("ended session %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	if resp := get(""); resp.StatusCode != 401 || resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("no session %d", resp.StatusCode)
	}
}

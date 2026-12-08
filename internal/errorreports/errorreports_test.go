package errorreports

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// collector is a stand-in for the receiving service: it keeps the bodies
// of what is sent to it.
type collector struct {
	mu     sync.Mutex
	bodies []string
}

func (c *collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body io.Reader = r.Body
	if r.Header.Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		body = z
	}
	b, _ := io.ReadAll(body)
	c.mu.Lock()
	c.bodies = append(c.bodies, string(b))
	c.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func (c *collector) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.bodies...)
}

// newTestReporter returns a reporter that sends to a collector.
func newTestReporter(t *testing.T) (*Reporter, *collector) {
	t.Helper()
	c := &collector{}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	old := DSN
	DSN = "http://publickey@" + strings.TrimPrefix(srv.URL, "http://") + "/1"
	t.Cleanup(func() { DSN = old })
	r, err := New("1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	Use(r)
	t.Cleanup(func() { Use(nil) })
	return r, c
}

func TestNoDSNSendsNothing(t *testing.T) {
	r, err := New("1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if r.Available() {
		t.Fatal("a build without an address offers reports")
	}
	r.SetEnabled(true, NewID())
	r.report(Report{Kind: KindError}) // must not panic
}

func TestOffSendsNothing(t *testing.T) {
	r, c := newTestReporter(t)
	logger := slog.New(LogHandler(slog.NewTextHandler(io.Discard, nil)))
	logger.Error("store message", "err", errors.New("x"))
	r.Flush(2 * time.Second)
	if got := c.all(); len(got) != 0 {
		t.Fatalf("sent while off: %v", got)
	}
}

// What is sent holds the report's fields and nothing that names the
// server, the message or the data of the error.
func TestLoggedErrorSendsOnlyAllowedFields(t *testing.T) {
	r, c := newTestReporter(t)
	id := NewID()
	r.SetEnabled(true, id)
	host, _ := os.Hostname()
	logger := slog.New(LogHandler(slog.NewTextHandler(io.Discard, nil)))
	err := &fs.PathError{Op: "write", Path: "/data/mail/alice@example.com/new", Err: syscall.ENOSPC}
	logger.Error("smtp: store message for alice@example.com", "err", err, "rcpt", "alice@example.com")
	r.Flush(5 * time.Second)
	got := c.all()
	if len(got) != 1 {
		t.Fatalf("sent %d reports, want 1", len(got))
	}
	body := got[0]
	for _, secret := range []string{"alice", "example.com", "/data/mail", "store message", "rcpt"} {
		if strings.Contains(body, secret) {
			t.Errorf("the report holds %q:\n%s", secret, body)
		}
	}
	if host != "" && strings.Contains(body, `"server_name"`) {
		t.Errorf("the report names the server:\n%s", body)
	}
	for _, forbidden := range []string{`"breadcrumbs"`, `"request"`, `"contexts"`, `"modules"`, `"extra"`} {
		if strings.Contains(body, forbidden) {
			t.Errorf("the report holds %s:\n%s", forbidden, body)
		}
	}
	for _, want := range []string{id, "*fs.PathError", "no space left on device", "TestLoggedErrorSendsOnlyAllowedFields", "errorreports_test.go", "ownmail@1.2.3"} {
		if !strings.Contains(body, want) {
			t.Errorf("the report lacks %q:\n%s", want, body)
		}
	}
	// The file is named by its package, never by the directory it was
	// built in.
	wd, _ := os.Getwd()
	if strings.Contains(body, wd) {
		t.Errorf("the report holds the build directory:\n%s", body)
	}
}

// Errors while starting wait for the choice, and are dropped when off.
func TestErrorsBeforeTheChoice(t *testing.T) {
	for _, on := range []bool{true, false} {
		r, _ := newTestReporter(t)
		var sent int
		r.send = func(Report) { sent++ }
		for range maxPending + 3 {
			r.report(Report{Kind: KindError, Place: "p"})
		}
		if sent != 0 {
			t.Fatal("sent before the choice was known")
		}
		r.SetEnabled(on, "id")
		if want := map[bool]int{true: maxPending, false: 0}[on]; sent != want {
			t.Fatalf("on=%v: sent %d, want %d", on, sent, want)
		}
	}
}

func TestHourlyCap(t *testing.T) {
	r, _ := newTestReporter(t)
	var sent int
	r.SetEnabled(true, "id")
	r.send = func(Report) { sent++ }
	for range maxPerHour + 5 {
		r.report(Report{Kind: KindError, Place: "p"})
	}
	if sent != maxPerHour {
		t.Fatalf("sent %d, want %d", sent, maxPerHour)
	}
	now := time.Now().Add(time.Hour + time.Minute)
	r.now = func() time.Time { return now }
	r.report(Report{Kind: KindError, Place: "p"})
	if sent != maxPerHour+1 {
		t.Fatalf("no report after an hour")
	}
}

func TestRecoverReportsAndPanicsOn(t *testing.T) {
	r, _ := newTestReporter(t)
	var got []Report
	r.send = func(rep Report) { got = append(got, rep) }
	r.SetEnabled(true, "id")
	h := Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		var m map[string]int
		m["alice@example.com"] = 1 // panics with a runtime error
	}))
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic did not go on")
			}
		}()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	}()
	if len(got) != 1 {
		t.Fatalf("got %d reports", len(got))
	}
	rep := got[0]
	if rep.Kind != KindPanic || rep.Detail != "assignment to entry in nil map" {
		t.Errorf("report %+v", rep)
	}
	if !strings.Contains(rep.Place, "TestRecoverReportsAndPanicsOn") {
		t.Errorf("place %q, frames %+v", rep.Place, rep.Frames)
	}
}

func TestRecoverLeavesOutOtherPanicValues(t *testing.T) {
	r, _ := newTestReporter(t)
	var got []Report
	r.send = func(rep Report) { got = append(got, rep) }
	r.SetEnabled(true, "id")
	h := Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("no mailbox alice@example.com") }))
	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	}()
	if len(got) != 1 || got[0].Type != "string" || got[0].Detail != "" {
		t.Fatalf("got %+v", got)
	}
}

// TestCrashHelper crashes on purpose when run by TestCrashFile.
func TestCrashHelper(t *testing.T) {
	path := os.Getenv("ERRORREPORTS_CRASH_FILE")
	if path == "" {
		t.Skip("only run by TestCrashFile")
	}
	r, _ := New("1.2.3")
	if err := CrashFile(r, path); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		crashNow("alice@example.com")
	}()
	<-done
}

//go:noinline
func crashNow(s string) {
	var p *struct{ n int }
	if s != "" {
		p.n = len(s)
	}
}

func TestCrashFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "crash.txt")
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashHelper$")
	cmd.Env = append(os.Environ(), "ERRORREPORTS_CRASH_FILE="+path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil {
		t.Fatal("the helper did not crash")
	}
	if !strings.Contains(stderr.String(), "nil pointer dereference") {
		t.Fatalf("the crash is not on standard error:\n%s", stderr.String())
	}

	r, _ := newTestReporter(t)
	var got []Report
	r.send = func(rep Report) { got = append(got, rep) }
	if err := CrashFile(r, path); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); len(b) != 0 {
		t.Fatal("the crash file was not emptied")
	}
	if len(got) != 0 {
		t.Fatal("sent before the choice was known")
	}
	r.SetEnabled(true, "id")
	if len(got) != 1 {
		t.Fatalf("got %d reports", len(got))
	}
	rep := got[0]
	if rep.Kind != KindCrash || rep.Detail != "runtime error: invalid memory address or nil pointer dereference" {
		t.Errorf("report %+v", rep)
	}
	if !strings.HasSuffix(rep.Place, "errorreports.crashNow") {
		t.Errorf("place %q, frames %+v", rep.Place, rep.Frames)
	}
	if rep.Frames[0].File != "github.com/ownlabs-dev/ownmail/internal/errorreports/errorreports_test.go" {
		t.Errorf("file %q", rep.Frames[0].File)
	}
}

func TestParseCrashLeavesOutPanicValues(t *testing.T) {
	out := "panic: no mailbox alice@example.com\n\ngoroutine 7 [running]:\n" +
		"github.com/ownlabs-dev/ownmail/internal/mail/smtpd.(*session).Data(0xc000123, {0x1, 0x2})\n" +
		"\t/home/someone/src/ownmail/internal/mail/smtpd/session.go:612 +0x1d\n" +
		"created by github.com/ownlabs-dev/ownmail/internal/mail/smtpd.serve in goroutine 1\n" +
		"\t/home/someone/src/ownmail/internal/mail/smtpd/server.go:80 +0x2a\n\n" +
		"goroutine 1 [select]:\nmain.main()\n\t/x/main.go:1 +0x1\n"
	rep, ok := parseCrash([]byte(out))
	if !ok {
		t.Fatal("not parsed")
	}
	if rep.Detail != "" || rep.Type != "panic" {
		t.Errorf("type %q detail %q", rep.Type, rep.Detail)
	}
	want := []Frame{
		{Function: "github.com/ownlabs-dev/ownmail/internal/mail/smtpd.(*session).Data", File: "github.com/ownlabs-dev/ownmail/internal/mail/smtpd/session.go", Line: 612},
		{Function: "github.com/ownlabs-dev/ownmail/internal/mail/smtpd.serve", File: "github.com/ownlabs-dev/ownmail/internal/mail/smtpd/server.go", Line: 80},
	}
	if len(rep.Frames) != len(want) {
		t.Fatalf("frames %+v", rep.Frames)
	}
	for i := range want {
		if rep.Frames[i] != want[i] {
			t.Errorf("frame %d: %+v, want %+v", i, rep.Frames[i], want[i])
		}
	}
}

func TestExample(t *testing.T) {
	r, _ := New("1.2.3")
	ex := r.Example("abc")
	if ex.Installation != "abc" || ex.Version != "1.2.3" || ex.System == "" {
		t.Fatalf("%+v", ex)
	}
}

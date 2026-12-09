package queue

import (
	"bufio"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Recipients at three domains that all refuse in the same round get one
// bounce, not three (#177).
func TestOneBouncePerMessage(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.sink.SetRcpt(func(string) error {
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "no such user"}
	})
	e.enqueue("alice@example.org", "x@nomail.test", "y@remote.test", "z@implicit.test")
	e.q.Flush()
	in := e.inbox()
	if len(in) != 1 {
		t.Fatalf("bounces %d", len(in))
	}
	for _, want := range []string{"Final-Recipient: rfc822; x@nomail.test", "Final-Recipient: rfc822; y@remote.test",
		"Final-Recipient: rfc822; z@implicit.test", "Status: 5.1.10", "Status: 5.1.1"} {
		if !strings.Contains(in[0], want) {
			t.Errorf("bounce lacks %q:\n%s", want, in[0])
		}
	}
	if strings.Count(in[0], "Arrival-Date:") != 1 {
		t.Errorf("bounce:\n%s", in[0])
	}
	if e.length() != 0 {
		t.Fatal("still queued")
	}
	if k := e.eventKinds(); len(k) != 1 {
		t.Fatalf("events %v", k)
	}
}

// A recipient that fails later than the others gets a bounce of its own
// then; the first bounce does not wait for it.
func TestLaterFailureBouncesSeparately(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.sink.SetRcpt(func(to string) error {
		if strings.HasPrefix(to, "later@") {
			return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "try later"}
		}
		return nil
	})
	e.enqueue("alice@example.org", "x@nomail.test", "later@remote.test")
	e.q.Flush()
	if in := e.inbox(); len(in) != 1 || !strings.Contains(in[0], "x@nomail.test") || strings.Contains(in[0], "later@") {
		t.Fatalf("first bounces %v", in)
	}
	if e.length() != 1 {
		t.Fatal("removed with a pending recipient")
	}
	e.sink.SetRcpt(func(string) error {
		return &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "no such user"}
	})
	e.clock.Add(5 * time.Minute)
	e.q.Flush()
	in := e.inbox()
	if len(in) != 2 || !strings.Contains(in[1], "later@remote.test") || strings.Contains(in[1], "x@nomail.test") {
		t.Fatalf("bounces %v", in)
	}
	if e.length() != 0 {
		t.Fatal("still queued")
	}
}

// When no server of a domain could be connected to, other messages for it
// are put off without connecting (and without counting an attempt) until
// the mark ends; then the queue connects again.
func TestUnreachableDomainIsRemembered(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.down.Store(true)
	e.enqueue("alice@example.org", "bob@remote.test")
	e.q.Flush()
	if d := e.dial.Load(); d != 2 { // mx1 and mx2
		t.Fatalf("dials %d", d)
	}
	first := e.clock.Now()

	e.clock.Add(time.Minute)
	e.enqueue("alice@example.org", "carol@remote.test", "dave@implicit.test")
	e.q.Flush()
	// implicit.test is another domain: tried (and down as well).
	if d := e.dial.Load(); d != 3 {
		t.Fatalf("dials %d", d)
	}
	ms, err := e.store.QueueDue(t.Context(), e.clock.Now().Add(time.Hour), 10)
	if err != nil || len(ms) != 2 {
		t.Fatalf("due %v %d", err, len(ms))
	}
	var carol storage.QueuedRcpt
	for _, m := range ms {
		for _, r := range m.Rcpts {
			if r.Address == "carol@remote.test" {
				carol = r
			}
		}
	}
	if carol.Attempts != 0 || carol.State != storage.RcptPending ||
		!carol.NextTry.Equal(first.Add(domainDownFor).Truncate(time.Second)) {
		t.Fatalf("put off recipient %+v", carol)
	}

	// The mark ends: both messages for remote.test connect again, and get
	// through now.
	e.down.Store(false)
	e.clock.t.Store(first.Add(domainDownFor).UnixNano())
	e.q.Flush()
	got := e.sink.Messages()
	var to []string
	for _, m := range got {
		to = append(to, m.To...)
	}
	if !strings.Contains(strings.Join(to, ","), "bob@remote.test") || !strings.Contains(strings.Join(to, ","), "carol@remote.test") {
		t.Fatalf("delivered to %v", to)
	}
	if len(e.inbox()) != 0 {
		t.Fatal("bounced")
	}
}

// A message put off because its domain is unreachable still gives up when
// its time is over: the mark never holds it longer than GiveUp.
func TestUnreachableDomainStillGivesUp(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.q.opts.GiveUp = 3 * time.Minute
	e.down.Store(true)
	e.enqueue("alice@example.org", "bob@remote.test")
	e.q.Flush()
	e.enqueue("alice@example.org", "carol@remote.test")
	e.q.Flush()
	if d := e.dial.Load(); d != 2 {
		t.Fatalf("dials %d", d)
	}
	// Both are due at their deadline, while the mark still holds: they
	// give up without connecting.
	e.clock.Add(3 * time.Minute)
	e.q.Flush()
	if d := e.dial.Load(); d != 2 {
		t.Fatalf("dials %d", d)
	}
	if e.length() != 0 {
		t.Fatal("still queued")
	}
	in := e.inbox()
	if len(in) != 2 {
		t.Fatalf("bounces %d", len(in))
	}
	all := in[0] + in[1]
	for _, want := range []string{"gave up after 3m0s: connection failed", "gave up after 3m0s: no mail server of remote.test could be reached"} {
		if !strings.Contains(all, want) {
			t.Fatalf("bounces lack %q:\n%s", want, all)
		}
	}
}

// A server that answers, even with a temporary refusal, is not taken to
// be unreachable.
func TestAnsweringServerIsNotMarked(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.sink.SetRcpt(func(string) error {
		return &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 7, 1}, Message: "greylisted"}
	})
	e.enqueue("alice@example.org", "bob@remote.test")
	e.q.Flush()
	e.enqueue("alice@example.org", "carol@remote.test")
	e.q.Flush()
	if d := e.dial.Load(); d != 2 {
		t.Fatalf("dials %d", d)
	}
	if _, down := e.q.domainDown("remote.test"); down {
		t.Fatal("marked")
	}
}

// At most domainParallel deliveries to one domain run at once; other
// domains are not held up by them.
func TestParallelDeliveriesPerDomain(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	var mu sync.Mutex
	running := map[string]int{}
	most := map[string]int{}
	e.sink.SetRcpt(func(to string) error {
		_, d, _ := strings.Cut(to, "@")
		mu.Lock()
		running[d]++
		most[d] = max(most[d], running[d])
		mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		running[d]--
		mu.Unlock()
		return nil
	})
	for i := 0; i < 6; i++ {
		e.enqueue("alice@example.org", "bob@remote.test")
	}
	e.enqueue("alice@example.org", "dave@implicit.test")
	e.q.Flush()
	if got := len(e.sink.Messages()); got != 7 {
		t.Fatalf("delivered %d", got)
	}
	if most["remote.test"] > domainParallel || most["remote.test"] < 1 || most["implicit.test"] != 1 {
		t.Fatalf("at once %v", most)
	}
	if e.length() != 0 {
		t.Fatal("still queued")
	}
}

// BODY=8BITMIME goes with MAIL FROM when the receiving server offers
// 8BITMIME (go-smtp adds it), and not otherwise (#179).
func TestBody8BitMIME(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.enqueue("alice@example.org", "bob@remote.test")
	e.q.Flush()
	if got := e.sink.Messages(); len(got) != 1 || got[0].Body != smtp.Body8BitMIME {
		t.Fatalf("offered: %+v", got)
	}

	// A server without 8BITMIME.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mailLine atomic.Value
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go plainServer(c, &mailLine)
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	e.q.opts.Port = port
	e.enqueue("alice@example.org", "carol@remote.test")
	e.q.Flush()
	line, _ := mailLine.Load().(string)
	if line == "" || strings.Contains(strings.ToUpper(line), "BODY=") {
		t.Fatalf("not offered: %q", line)
	}
	if e.length() != 0 {
		t.Fatal("still queued")
	}
}

// plainServer is a minimal SMTP server that offers no extension except
// SIZE; it stores the MAIL command in mailLine.
func plainServer(c net.Conn, mailLine *atomic.Value) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(c)
	say := func(s string) { c.Write([]byte(s + "\r\n")) }
	say("220 plain.test")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"):
			say("250-plain.test")
			say("250 SIZE 10000000")
		case strings.HasPrefix(cmd, "MAIL"):
			mailLine.Store(strings.TrimSpace(line))
			say("250 ok")
		case strings.HasPrefix(cmd, "RCPT"):
			say("250 ok")
		case cmd == "DATA":
			say("354 go on")
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
			}
			say("250 ok")
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

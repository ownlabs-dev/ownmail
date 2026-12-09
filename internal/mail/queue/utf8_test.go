package queue

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/lang"
	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
)

// withoutSMTPUTF8 points e's queue at a sink that does not offer SMTPUTF8.
func (e *env) withoutSMTPUTF8() {
	e.close()
	e.sink = mailtest.NewSink(e.t, mailtest.SinkPlain, mailtest.NoSMTPUTF8{})
	e.open()
}

func (e *env) enqueueMsg(body, sender string, rcpts ...string) {
	e.t.Helper()
	if err := e.q.Enqueue(context.Background(), strings.NewReader(body), sender, idAlice, rcpts); err != nil {
		e.t.Fatal(err)
	}
}

// An envelope with non-ASCII characters goes out with SMTPUTF8; an
// internationalized domain as its A-label.
func TestSMTPUTF8Declared(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.res.MX["xn--bcher-kva.test"] = e.res.MX["remote.test"]
	e.enqueue("alice@example.org", "jörg@remote.test", "bob@bücher.test")
	e.enqueue("alice@example.org", "bob@remote.test")
	e.q.Flush()
	got := e.sink.Wait(3, 5*time.Second)
	if len(got) != 3 {
		t.Fatalf("sink: %d messages", len(got))
	}
	utf8, plain := 0, 0
	for _, m := range got {
		switch {
		case len(m.To) == 1 && m.To[0] == "jörg@remote.test" && m.UTF8:
			utf8++
		case len(m.To) == 1 && m.To[0] == "bob@xn--bcher-kva.test" && !m.UTF8:
			// The domain alone was internationalized: ASCII as A-label.
			plain++
		case len(m.To) == 1 && m.To[0] == "bob@remote.test" && !m.UTF8:
			plain++
		default:
			t.Errorf("unexpected %+v", m)
		}
	}
	if utf8 != 1 || plain != 2 || len(e.inbox()) != 0 {
		t.Fatalf("utf8 %d plain %d inbox %d", utf8, plain, len(e.inbox()))
	}
}

// A message whose header has an internationalized address declares
// SMTPUTF8 where it is offered, and still goes out where it is not.
func TestSMTPUTF8ForTheHeader(t *testing.T) {
	body := "From: alice@example.org\r\nTo: Jörg <jörg@remote.test>, bob@remote.test\r\nSubject: hi\r\n\r\nHi.\r\n"
	e := newEnv(t, mailtest.SinkPlain)
	e.enqueueMsg(body, "alice@example.org", "bob@remote.test")
	e.q.Flush()
	if got := e.sink.Messages(); len(got) != 1 || !got[0].UTF8 {
		t.Fatalf("offered: %+v", got)
	}
	e.withoutSMTPUTF8()
	e.enqueueMsg(body, "alice@example.org", "bob@remote.test")
	e.q.Flush()
	if got := e.sink.Messages(); len(got) != 1 || got[0].UTF8 {
		t.Fatalf("not offered: %+v", got)
	}
	if len(e.inbox()) != 0 {
		t.Fatal("bounced")
	}
}

// Without SMTPUTF8 at the receiving server, internationalized recipients
// fail for good with 5.6.7 and a bounce that says why, the others are
// delivered; with an internationalized sender, all fail.
func TestSMTPUTF8NotOffered(t *testing.T) {
	e := newEnv(t, mailtest.SinkPlain)
	e.withoutSMTPUTF8()
	e.enqueue("alice@example.org", "jörg@remote.test", "bob@remote.test")
	e.q.Flush()
	if got := e.sink.Messages(); len(got) != 1 || len(got[0].To) != 1 || got[0].To[0] != "bob@remote.test" || got[0].UTF8 {
		t.Fatalf("sink %+v", got)
	}
	if e.length() != 0 {
		t.Fatal("still queued: the failure must be permanent")
	}
	in := e.inbox()
	if len(in) != 1 {
		t.Fatalf("inbox %d", len(in))
	}
	for _, want := range []string{
		"Content-Type: message/global-delivery-status\r\n",
		"Final-Recipient: utf-8; jörg@remote.test\r\n",
		"Status: 5.6.7\r\n",
		"  <jörg@remote.test>: the receiving server does not accept addresses with non-ASCII characters\r\n",
	} {
		if !strings.Contains(in[0], want) {
			t.Errorf("bounce lacks %q:\n%s", want, in[0])
		}
	}

	// An internationalized sender (a forwarded message): nobody gets it.
	if err := e.q.Enqueue(context.Background(), strings.NewReader(msg), "jörg@remote.test", "", []string{"bob@remote.test"}); err != nil {
		t.Fatal(err)
	}
	e.q.Flush()
	if got := e.sink.Messages(); len(got) != 1 {
		t.Fatalf("sent anyway: %+v", got)
	}
	if e.length() != 0 {
		t.Fatal("still queued")
	}
}

func TestDSNForInternationalizedAddresses(t *testing.T) {
	header := []byte("From: alice@example.org\r\nTo: Jörg <jörg@remote.test>\r\n")
	dsn := string(BuildDSN(lang.English, "mail.example.net", "alice@example.org", time.Now(), time.Now(), header,
		[]Failure{
			{Recipient: "bob@remote.test", Status: "5.1.1", Diagnostic: "550 no"},
			{Recipient: "jörg+x=y@remote.test", Status: "5.6.7", Diagnostic: "no"},
		}))
	for _, want := range []string{
		"Content-Type: message/global-delivery-status\r\n",
		"Final-Recipient: rfc822; bob@remote.test\r\n",
		`Final-Recipient: utf-8; jörg\x{2B}x\x{3D}y@remote.test` + "\r\n",
		"Content-Type: message/global-headers\r\n",
	} {
		if !strings.Contains(dsn, want) {
			t.Errorf("lacks %q:\n%s", want, dsn)
		}
	}
	ascii := string(BuildDSN(lang.English, "mail.example.net", "alice@example.org", time.Now(), time.Now(),
		[]byte("From: alice@example.org\r\n"), []Failure{{Recipient: "bob@remote.test", Status: "5.1.1"}}))
	if !strings.Contains(ascii, "Content-Type: message/delivery-status\r\n") || !strings.Contains(ascii, "Content-Type: text/rfc822-headers\r\n") {
		t.Errorf("ASCII bounce changed:\n%s", ascii)
	}
}

func TestIntlHeader(t *testing.T) {
	for h, want := range map[string]bool{
		"From: a@example.org\r\nSubject: Grüße\r\n":            false,
		"From: =?utf-8?q?J=C3=B6rg?= <j@example.org>\r\n":      false,
		"From: Jörg <j@example.org>\r\n":                       false,
		"From: a@example.org\r\nCc: x@b.test, jörg@b.test\r\n": true,
		"Reply-To: δοκιμή@παράδειγμα.δοκιμή\r\n":               true,
	} {
		if got := intlHeader([]byte(h)); got != want {
			t.Errorf("%q: %v", h, got)
		}
	}
}

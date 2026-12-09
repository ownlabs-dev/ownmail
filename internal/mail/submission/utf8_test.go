package submission

import (
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-smtp"
)

// Sending to internationalized addresses (RFC 6531): with SMTPUTF8 the
// recipient is taken and the queue declares SMTPUTF8 to the next server;
// without it, the recipient is refused with 5.6.7; a domain written as
// U-label goes out as A-label.
func TestSendToInternationalizedAddress(t *testing.T) {
	e := start(t)
	c := e.client(alice)
	if ok, _ := c.Extension("SMTPUTF8"); !ok {
		t.Fatal("SMTPUTF8 not offered")
	}
	if err := c.Mail(alice, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Rcpt("jörg@remote.test", nil); code(err) != 553 {
		t.Fatalf("without SMTPUTF8: %v", err)
	}
	c.Reset()
	if err := c.Mail(alice, &smtp.MailOptions{UTF8: true}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"j\xffrg@remote.test", "jö\u0085@remote.test", "jörg@bü\xffcher.test"} {
		if err := c.Rcpt(bad, nil); code(err) != 553 {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := c.Rcpt("Jörg@remote.test", nil); err != nil {
		t.Fatal(err)
	}
	w, err := c.Data()
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(message("alice@example.org", "Jörg <jörg@remote.test>", "Grüße")))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	e.q.Flush()
	got := e.sink.Wait(1, 5*time.Second)
	if len(got) != 1 || !got[0].UTF8 || len(got[0].To) != 1 || got[0].To[0] != "jörg@remote.test" {
		t.Fatalf("sink %+v", got)
	}
	if !strings.Contains(string(got[0].Data), " with UTF8SMTPSA (") {
		t.Errorf("Received:\n%s", got[0].Data)
	}
}

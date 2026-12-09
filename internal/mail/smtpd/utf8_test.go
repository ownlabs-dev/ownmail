package smtpd

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownmail/internal/mail/auth"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/mailtest"
)

// Senders with internationalized addresses (SMTPUTF8, RFC 6531): the
// message is taken, SPF, DKIM and DMARC are checked for the domain's
// A-label, Sieve sees the addresses, and the stored copy keeps them.
func TestSMTPUTF8Sender(t *testing.T) {
	t.Parallel()
	e := start(t, bigConfig(t))
	const idn = "xn--bcher-kva.test" // bücher.test
	keyPEM, record := mailtest.DKIMKey(t)
	e.res.TXT[idn] = []string{"v=spf1 ip4:192.0.2.0/24 -all"}
	e.res.TXT["s1._domainkey."+idn] = []string{record}
	e.res.TXT["_dmarc."+idn] = []string{"v=DMARC1; p=reject"}
	e.res.PTR["192.0.2.10"] = []string{"mx.sender.test."}
	e.res.IP["mx.sender.test."] = []net.IPAddr{{IP: net.ParseIP("192.0.2.10")}}
	e.from("192.0.2.10")
	ctx := context.Background()
	e.store.EnsureMailbox(ctx, idAlice)
	if err := e.store.CreateFolder(ctx, idAlice, "Intl"); err != nil {
		t.Fatal(err)
	}
	setScript(t, e, idAlice, `require ["fileinto", "envelope"];
if allof (envelope :is "from" "Jörg@xn--bcher-kva.test", address :is :localpart "from" "jörg") { fileinto "Intl"; }`)

	msg := "From: Jörg <jörg@bücher.test>\r\nTo: alice@example.org\r\nSubject: =?utf-8?q?Gr=C3=BC=C3=9Fe?=\r\n" +
		"Date: Mon, 23 Nov 2026 10:00:00 +0000\r\nMessage-ID: <1@bücher.test>\r\n\r\nHallo.\r\n"
	sig, err := auth.NewSigner().Signature(&config.Domain{Name: idn,
		DKIM: []config.DKIMKey{{Selector: "s1", PrivateKeyPEM: keyPEM, Active: true}}}, strings.NewReader(msg))
	if err != nil {
		t.Fatal(err)
	}
	c := dial(t, e.addr, false)
	if ok, _ := c.Extension("SMTPUTF8"); !ok {
		t.Fatal("SMTPUTF8 not offered")
	}
	if err := c.Mail("Jörg@bücher.test", &smtp.MailOptions{UTF8: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.Rcpt("alice@example.org", nil); err != nil {
		t.Fatal(err)
	}
	w, err := c.Data()
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(sig + msg))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got := folder(t, e, idAlice, "Intl")
	if len(got) != 1 {
		t.Fatalf("Intl: %d, INBOX: %q", len(got), inbox(t, e, idAlice))
	}
	m := got[0]
	for _, want := range []string{
		"Return-Path: <Jörg@xn--bcher-kva.test>\r\n",
		"with UTF8SMTP id ",
		"spf=pass smtp.mailfrom=" + idn,
		"dkim=pass header.d=" + idn,
		"dmarc=pass header.from=" + idn,
		"From: Jörg <jörg@bücher.test>\r\n",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("lacks %q:\n%s", want, m)
		}
	}
}

// Addresses with non-ASCII characters need SMTPUTF8 and must be well
// formed; recipients in our domains are looked up as usual.
func TestSMTPUTF8Refusals(t *testing.T) {
	t.Parallel()
	e := start(t, bigConfig(t))
	c := dial(t, e.addr, false)
	var se *smtp.SMTPError
	if err := c.Mail("jörg@example.de", nil); !errors.As(err, &se) || se.Code != 553 || se.EnhancedCode != (smtp.EnhancedCode{5, 6, 7}) {
		t.Fatalf("without SMTPUTF8: %v", err)
	}
	c.Reset()
	if err := c.Mail("a@sender.test", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Rcpt("jörg@example.org", nil); code(err) != 553 {
		t.Fatalf("UTF-8 recipient without SMTPUTF8: %v", err)
	}
	c.Reset()
	for _, bad := range []string{"j\xffrg@example.de", "jö\u0085rg@example.de", "jö\u2028@example.de",
		strings.Repeat("ö", 33) + "@example.de", "jörg@bü\xffcher.de"} {
		if err := c.Mail(bad, &smtp.MailOptions{UTF8: true}); code(err) != 553 {
			t.Errorf("%q: %v", bad, err)
		}
		c.Reset()
	}
	if err := c.Mail("jörg@example.de", &smtp.MailOptions{UTF8: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.Rcpt("jörg@example.org", nil); code(err) != 550 {
		t.Fatalf("unknown UTF-8 recipient: %v", err)
	}
	if err := c.Rcpt("Alice@Example.org", nil); err != nil {
		t.Fatal(err)
	}
	w, err := c.Data()
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("From: jörg@example.de\r\nSubject: hi\r\n\r\nHi.\r\n"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if m := inbox(t, e, idAlice); len(m) != 1 || !strings.HasPrefix(m[0], "Return-Path: <jörg@example.de>\r\n") {
		t.Fatalf("%q", m)
	}
}

// An internationalized sender forwarded through an alias: the SRS address
// keeps the local part, so the copy goes out with SMTPUTF8, and a bounce
// to it finds the way back.
func TestSMTPUTF8Forward(t *testing.T) {
	t.Parallel()
	e := start(t, bigConfig(t))
	c := dial(t, e.addr, false)
	if err := c.Mail("jörg@example.de", &smtp.MailOptions{UTF8: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.Rcpt("out@example.org", nil); err != nil {
		t.Fatal(err)
	}
	w, err := c.Data()
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("From: jörg@example.de\r\nTo: out@example.org\r\nSubject: hi\r\n\r\nHi.\r\n"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	e.q.Flush()
	got := e.sink.Wait(1, 5*time.Second)
	if len(got) != 1 || !got[0].UTF8 || !strings.HasPrefix(got[0].From, "SRS0=") || !strings.Contains(got[0].From, "=jörg@example.org") {
		t.Fatalf("sink %+v", got)
	}
	orig, err := e.srs.Reverse(got[0].From)
	if err != nil || orig != "jörg@example.de" {
		t.Fatalf("reverse %q %v", orig, err)
	}
	// The bounce to the SRS address is taken.
	c2 := dial(t, e.addr, false)
	if err := c2.Mail("", &smtp.MailOptions{UTF8: true}); err != nil {
		t.Fatal(err)
	}
	if err := c2.Rcpt(got[0].From, nil); err != nil {
		t.Fatalf("bounce to SRS: %v", err)
	}
}

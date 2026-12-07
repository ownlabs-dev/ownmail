package submission

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/emersion/go-msgauth/dkim"

	gomessage "github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset"

	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
)

const testSig = "Alice Example\nExample GmbH · Berlin"

// texts returns the decoded text/plain and text/html parts of msg.
func texts(t *testing.T, msg string) (plain, htmlText []string) {
	t.Helper()
	e, err := gomessage.Read(strings.NewReader(msg))
	if err != nil {
		t.Fatalf("read: %v\n%s", err, msg)
	}
	err = e.Walk(func(_ []int, part *gomessage.Entity, err error) error {
		if err != nil {
			return err
		}
		mt, _, _ := part.Header.ContentType()
		if mt != "text/plain" && mt != "text/html" && mt != "" {
			return nil
		}
		b, err := io.ReadAll(part.Body)
		if err != nil {
			return err
		}
		if mt == "text/html" {
			htmlText = append(htmlText, string(b))
		} else {
			plain = append(plain, string(b))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return plain, htmlText
}

func TestAddSignature(t *testing.T) {
	sigCRLF := "-- \r\nAlice Example\r\nExample GmbH · Berlin\r\n"
	t.Run("plain ascii becomes quoted-printable in UTF-8", func(t *testing.T) {
		in := "From: a@example.org\r\nSubject: Hi\r\n\r\nHello.\r\n\r\n> quoted\r\n"
		out, ok := addSignature([]byte(in), testSig)
		if !ok {
			t.Fatal("not changed")
		}
		plain, _ := texts(t, string(out))
		if len(plain) != 1 || plain[0] != "Hello.\r\n\r\n> quoted\r\n\r\n"+sigCRLF {
			t.Fatalf("text %q", plain)
		}
		if !strings.Contains(string(out), "Content-Transfer-Encoding: quoted-printable\r\n") ||
			!strings.Contains(string(out), "Content-Type: text/plain; charset=utf-8\r\n") ||
			!strings.HasPrefix(string(out), "From: a@example.org\r\nSubject: Hi\r\n") {
			t.Fatalf("header:\n%s", out)
		}
	})
	t.Run("an ascii signature leaves the encoding", func(t *testing.T) {
		in := "Subject: Hi\r\n\r\nHello."
		out, ok := addSignature([]byte(in), "Alice")
		if !ok || string(out) != "Subject: Hi\r\n\r\nHello.\r\n\r\n-- \r\nAlice\r\n" {
			t.Fatalf("%v %q", ok, out)
		}
	})
	t.Run("alternative: both parts, attachment untouched", func(t *testing.T) {
		in := "From: a@example.org\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=\"m\"\r\n\r\n" +
			"preamble\r\n--m\r\nContent-Type: multipart/alternative; boundary=alt\r\n\r\n" +
			"--alt\r\nContent-Type: text/plain; charset=utf-8; format=flowed\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nGr=C3=BC=C3=9Fe\r\n" +
			"--alt\r\nContent-Type: text/html; charset=\"UTF-8\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
			"PGh0bWw+PGJvZHk+PHA+R3LDvMOfZTwvcD48L2JvZHk+PC9odG1sPg==\r\n--alt--\r\n" +
			"--m\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=a.txt\r\n\r\nattached\r\n--m--\r\nepilogue\r\n"
		out, ok := addSignature([]byte(in), testSig)
		if !ok {
			t.Fatal("not changed")
		}
		plain, htmlText := texts(t, string(out))
		if len(plain) != 2 || plain[0] != "Grüße\r\n\r\n"+sigCRLF || plain[1] != "attached" {
			t.Fatalf("plain %q", plain)
		}
		if len(htmlText) != 1 || htmlText[0] != `<html><body><p>Grüße</p><div class="ownmail-signature">-- <br>Alice Example<br>Example GmbH · Berlin</div></body></html>` {
			t.Fatalf("html %q", htmlText)
		}
		for _, keep := range []string{"preamble\r\n--m\r\n", "Content-Type: text/plain; charset=utf-8; format=flowed\r\n",
			"--m\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=a.txt\r\n\r\nattached\r\n--m--\r\nepilogue\r\n"} {
			if !strings.Contains(string(out), keep) {
				t.Errorf("lost %q:\n%s", keep, out)
			}
		}
	})
	t.Run("left alone", func(t *testing.T) {
		for name, in := range map[string]string{
			"signed":    "Content-Type: multipart/signed; protocol=\"application/pgp-signature\"; boundary=s\r\n\r\n--s\r\nContent-Type: text/plain\r\n\r\nHi\r\n--s\r\nContent-Type: application/pgp-signature\r\n\r\nx\r\n--s--\r\n",
			"smime":     "Content-Type: application/pkcs7-mime; smime-type=enveloped-data\r\nContent-Transfer-Encoding: base64\r\n\r\nMIIB\r\n",
			"latin1":    "Content-Type: text/plain; charset=iso-8859-1\r\n\r\nGr\xfc\xdfe\r\n",
			"has it":    "Subject: x\r\n\r\nThanks!\r\n\r\n-- \r\nAlice  Example\r\nExample GmbH ·\r\n Berlin\r\n",
			"html has":  "Content-Type: text/html; charset=utf-8\r\n\r\n<p>Hi</p><p>-- <br>Alice Example<br>Example GmbH &middot; Berlin</p>\r\n",
			"unclosed":  "Content-Type: multipart/mixed; boundary=m\r\n\r\n--m\r\nContent-Type: text/plain\r\n\r\nHi\r\n",
			"no body":   "Subject: x\r\n",
			"image":     "Content-Type: image/png\r\n\r\nPNG\r\n",
			"other cte": "Content-Transfer-Encoding: x-uuencode\r\n\r\nbegin\r\n",
		} {
			if out, ok := addSignature([]byte(in), testSig); ok || string(out) != in {
				t.Errorf("%s changed:\n%s", name, out)
			}
		}
		if _, ok := addSignature([]byte("Subject: x\r\n\r\nHi\r\n"), " \n "); ok {
			t.Error("empty signature added")
		}
	})
}

// FuzzAddSignature: a message reports a change exactly when it changed,
// and adding a second time changes nothing.
func FuzzAddSignature(f *testing.F) {
	f.Add("Subject: x\r\n\r\nHi\r\n")
	f.Add("Content-Type: multipart/alternative; boundary=a\r\n\r\n--a\r\nContent-Type: text/plain\r\n\r\nx\r\n--a\r\nContent-Type: text/html\r\n\r\n<b>x</b>\r\n--a--\r\n")
	f.Fuzz(func(t *testing.T, in string) {
		// The pipeline spools with CRLF line ends only.
		in = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(in, "\r", ""), "\n", "\r\n"), "\r\n", "\r\n")
		out, ok := addSignature([]byte(in), testSig)
		if !ok {
			if string(out) != in {
				t.Fatal("changed without saying so")
			}
			return
		}
		if again, ok := addSignature(out, testSig); ok {
			t.Fatalf("added twice:\n%q\n%q", out, again)
		}
	})
}

// With the signature on for example.org, a message alice sends from a mail
// program gets her signature when it goes outside (DKIM signs the result);
// mail that stays inside, and mail that holds it already, is not changed.
func TestPipelineAddsSignature(t *testing.T) {
	e := start(t)
	cfg := testConfig(t)
	for i := range cfg.Domains {
		cfg.Domains[i].AddSignature = cfg.Domains[i].Name == "example.org"
	}
	e.dir.Store(directory.New(cfg))
	ctx := context.Background()
	if err := e.store.SetSignature(ctx, idAlice, testSig); err != nil {
		t.Fatal(err)
	}
	c := e.client(alice)

	if err := send(c, alice, []string{bob}, message(alice, bob, "inside")); err != nil {
		t.Fatal(err)
	}
	if in := e.inbox(idBob); len(in) != 1 || strings.Contains(in[0], "Alice Example") {
		t.Fatalf("inside: %q", in)
	}

	if err := send(c, alice, []string{bob, "friend@remote.test"}, message(alice, "friend@remote.test", "outside")); err != nil {
		t.Fatal(err)
	}
	e.q.Flush()
	got := e.sink.Messages()
	if len(got) != 1 {
		t.Fatalf("sink %d", len(got))
	}
	plain, _ := texts(t, string(got[0].Data))
	if len(plain) != 1 || plain[0] != "Hello.\r\n\r\n-- \r\nAlice Example\r\nExample GmbH · Berlin\r\n" {
		t.Fatalf("sent text %q", plain)
	}
	// bob got the same message as the outside recipient.
	if in := e.inbox(idBob); len(in) != 2 || !strings.Contains(in[1], "Alice Example") {
		t.Fatalf("bob's copy: %q", in)
	}
	_, txt := dkimKey(t)
	v, err := dkim.VerifyWithOptions(strings.NewReader(string(got[0].Data)), &dkim.VerifyOptions{
		LookupTXT: func(string) ([]string, error) { return []string{txt}, nil },
	})
	if err != nil || len(v) != 1 || v[0].Err != nil {
		t.Fatalf("dkim: %v %+v", err, v)
	}

	// Already signed by the program: as it was.
	signed := "From: " + alice + "\r\nTo: x@remote.test\r\nSubject: own\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\nHi\r\n-- \r\nAlice Example\r\nExample GmbH · Berlin\r\n"
	if err := send(c, alice, []string{"x@remote.test"}, signed); err != nil {
		t.Fatal(err)
	}
	e.q.Flush()
	if got := e.sink.Messages(); len(got) != 2 || strings.Count(string(got[1].Data), "Alice Example") != 1 {
		t.Fatalf("signed twice:\n%s", got[len(got)-1].Data)
	}

	// Another domain without the setting: unchanged.
	if err := send(c, "info@other.test", []string{"x@remote.test"}, message("info@other.test", "x@remote.test", "other")); err != nil {
		t.Fatal(err)
	}
	e.q.Flush()
	if got := e.sink.Messages(); len(got) != 3 || strings.Contains(string(got[2].Data), "Alice Example") {
		t.Fatal("other domain signed")
	}
}

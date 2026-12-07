package filter

import (
	"bytes"
	"net/textproto"
	"strings"
	"testing"
)

// FuzzCheckHeader scores header values as anyone on port 25 can send
// them. The domains returned are lowercase, unique and without "@", and a
// message without From is never called unreadable.
func FuzzCheckHeader(f *testing.F) {
	for _, s := range [][3]string{
		{"a@sender.test", "Mon, 23 Nov 2026 10:00:00 +0000", "<1@x>"},
		{"\"Boss boss@example.org\" <x@evil.test>", "x", ""},
		{"=?utf-8?q?J=C3=BCrgen?= <j@Example.ORG>, b@two.test", "", "<2@x>"},
		{"=?x-unknown?b?AAAA?= <a@b.test>", "Mon, 23 Nov 2026", "<3@x>"},
		{"<<<", "", ""},
		{"undisclosed-recipients:;", "", ""},
		{"a@", "", ""},
	} {
		f.Add(s[0], s[1], s[2], "example.org")
	}
	own := func(d string) bool { return d == "example.org" }
	f.Fuzz(func(t *testing.T, from, date, msgID, rcpt string) {
		h := textproto.MIMEHeader{}
		if from != "" {
			h["From"] = strings.Split(from, "\n")
		}
		h.Set("Date", date)
		h.Set("Message-Id", msgID)
		sc, domains, bad := CheckHeader(h, []string{strings.ToLower(rcpt)}, own)
		if sc.Points < 0 {
			t.Fatalf("negative score %v", sc.Points)
		}
		if from == "" && (bad || len(domains) != 0) {
			t.Fatalf("no From: bad %v, domains %q", bad, domains)
		}
		seen := map[string]bool{}
		for _, d := range domains {
			if seen[d] || d != strings.ToLower(d) || strings.Contains(d, "@") {
				t.Fatalf("domains %q", domains)
			}
			seen[d] = true
		}
		_ = sc.Header()
	})
}

// FuzzDangerousAttachment walks the MIME structure of messages as anyone
// on port 25 can send them, and looks into their attachments and zip
// archives, without panicking and with the same answer every time.
func FuzzDangerousAttachment(f *testing.F) {
	nested := "Content-Type: message/rfc822\r\n\r\n" + strings.ReplaceAll(multipart(attachment("run.ps1", "text/plain", []byte("x"))), "b1", "b2")
	for _, s := range []string{
		multipart(attachment("invoice.exe", "application/octet-stream", []byte("MZ"))),
		multipart(attachment("photo.jpg", "image/jpeg", []byte("x"))),
		multipart(nested),
		multipart("Content-Type: application/octet-stream; name=\"x.vbs\"\r\n\r\nx"),
		multipart("Content-Type: application/octet-stream\r\nContent-Disposition: attachment; filename*=utf-8''r%C3%A9sum%C3%A9.js\r\n\r\nx"),
		multipart("Content-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=\"=?utf-8?q?a.scr?=\"\r\n\r\nx"),
		multipart("Content-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=\"a.js;\r\n\r\nx"),
		"From: a@b.test\r\nContent-Type: multipart/mixed; boundary=\"b1\"\r\n\r\n--b1\r\nContent-Type: text/plain\r\n\r\nno end",
		"From: a@b.test\r\n\r\nplain text\r\n",
	} {
		f.Add([]byte(s))
	}
	// zipOf needs a *testing.T only to report errors; writing to memory
	// does not fail.
	f.Add([]byte(multipart(attachment("docs.zip", "application/zip", zipOf(nil, "readme.txt", "dir/payload.js")))))
	f.Add([]byte(multipart(attachment("docs.zip", "application/zip", zipOf(nil, "readme.txt")))))
	f.Add([]byte(multipart(attachment("invoice.pdf", "application/pdf", windowsProgram()))))
	f.Add([]byte(multipart(attachment("letter.doc", "application/msword", oleFile(true)))))
	f.Fuzz(func(t *testing.T, data []byte) {
		name, parsed := DangerousAttachment(bytes.NewReader(data))
		if again, p := DangerousAttachment(bytes.NewReader(data)); again != name || p != parsed {
			t.Fatalf("%q %v, then %q %v", name, parsed, again, p)
		}
	})
}

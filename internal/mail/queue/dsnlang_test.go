package queue

import (
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/lang"
)

// TestDSNInTheSendersLanguage: a bounce into a local mailbox speaks the
// language its person chose; the machine-readable part stays the same.
func TestDSNInTheSendersLanguage(t *testing.T) {
	if err := dsnTexts.Check(); err != nil {
		t.Fatal(err)
	}
	msg := string(BuildDSN(lang.German, "mail.example.net", "alice@example.org", time.Now(), time.Now(), nil,
		[]Failure{{Recipient: "bob@example.com", Status: "5.1.1", Diagnostic: "550 no such user"}}))
	for _, want := range []string{
		"From: Mail-Zustelldienst <MAILER-DAEMON@mail.example.net>\r\n",
		"Subject: Nicht zustellbare Mail\r\n",
		"Hier ist das Mailsystem von mail.example.net.\r\n",
		"Deine Nachricht konnte an folgende Empfänger nicht zugestellt werden:\r\n",
		"  <bob@example.com>: 550 no such user\r\n",
		"Action: failed\r\n",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("lacks %q:\n%s", want, msg)
		}
	}
}

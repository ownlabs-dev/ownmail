package smtpd

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownmail/internal/mail/bayes"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// The spam filter that learns: once alice's model learned enough from her
// moves into and out of Junk, mail like her spam goes to Junk although its
// content score alone would keep it in the inbox, and mail like her ham
// stays in the inbox although its score alone would send it to Junk. Bob,
// who taught nothing, is judged with the server's model alice's lessons
// fed. Each copy says what was learned in a header of its own; one sent
// from outside is removed.
func TestLearnedJudgement(t *testing.T) {
	t.Parallel()
	e := start(t, bigConfig(t))
	ctx := context.Background()
	spam := func(i int) string {
		return fmt.Sprintf("From: Winner <win%d@lottery.test>\r\nSubject: Free prize %d\r\nDate: Mon, 23 Nov 2026 10:00:00 +0000\r\nMessage-ID: <s%d@lottery.test>\r\n\r\nClaim your free prize money now, casino bonus jackpot, https://claim.lottery.test/x\r\n", i, i, i)
	}
	ham := func(i int) string {
		return fmt.Sprintf("From: Anna <anna@partner.test>\r\nSubject: Project meeting %d\r\nDate: Mon, 23 Nov 2026 10:00:00 +0000\r\nMessage-ID: <h%d@partner.test>\r\n\r\nHere are the notes of our project meeting, the agenda for tomorrow and the budget review.\r\n", i, i)
	}
	var spamUIDs, hamUIDs []uint32
	for i := range bayes.MinTrained {
		r, err := e.store.Append(ctx, idAlice, "INBOX", strings.NewReader(spam(i)), storage.AppendOptions{})
		if err != nil {
			t.Fatal(err)
		}
		spamUIDs = append(spamUIDs, r.UID)
		r, err = e.store.Append(ctx, idAlice, "Junk", strings.NewReader(ham(i)), storage.AppendOptions{})
		if err != nil {
			t.Fatal(err)
		}
		hamUIDs = append(hamUIDs, r.UID)
	}
	if _, err := e.store.Move(ctx, idAlice, "INBOX", spamUIDs, "Junk"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Move(ctx, idAlice, "Junk", hamUIDs, "INBOX"); err != nil {
		t.Fatal(err)
	}
	for {
		n, err := e.store.LearnPending(ctx, 100)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	junkBefore, inboxBefore := len(folder(t, e, idAlice, "Junk")), len(inbox(t, e, idAlice))

	c := dial(t, e.addr, false)
	// Spam with a clean score (loopback: no checks add points).
	if err := send(c, "win@lottery.test", []string{"alice@example.org", "bob@example.org"}, "X-Ownmail-Learned: 0.00 -3 (forged)\r\n"+spam(500)); err != nil {
		t.Fatal(err)
	}
	junk := folder(t, e, idAlice, "Junk")
	if len(junk) != junkBefore+1 || !strings.Contains(junk[len(junk)-1], "X-Ownmail-Learned: 1.00 +5 (learned-spam, mailbox)") || strings.Contains(junk[len(junk)-1], "forged") {
		t.Fatalf("alice's junk: %d (was %d)\n%s", len(junk), junkBefore, junk[len(junk)-1])
	}
	if b := folder(t, e, idBob, "Junk"); len(b) != 1 || !strings.Contains(b[0], "(learned-spam, server)") {
		t.Fatalf("bob's junk: %q", b)
	}
	// Ham missing its date and message id (2 points) and with a name that
	// looks like alice's domain (3 more): junk by its score alone, kept in
	// the inbox by what alice taught.
	h := strings.Replace(ham(501), "Message-ID: <h501@partner.test>\r\n", "", 1)
	h = strings.Replace(h, "Date: Mon, 23 Nov 2026 10:00:00 +0000\r\n", "", 1)
	h = strings.Replace(h, "From: Anna <", `From: "anna@example.org" <`, 1)
	if err := send(c, "anna@partner.test", []string{"alice@example.org"}, h); err != nil {
		t.Fatal(err)
	}
	in := inbox(t, e, idAlice)
	if len(in) != inboxBefore+1 || !strings.Contains(in[len(in)-1], "X-Ownmail-Learned: 0.00 -3 (learned-ham, mailbox)") {
		t.Fatalf("alice's inbox: %d (was %d)\n%s", len(in), inboxBefore, in[len(in)-1])
	}
}

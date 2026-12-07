package storage

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ablage"

	"github.com/ownlabs-dev/ownmail/internal/mail/bayes"
)

func spamText(i int) string {
	return fmt.Sprintf("From: winner%d@lottery.example\r\nSubject: You won a free prize %d\r\n\r\nClaim your free prize money now, casino bonus, click https://claim.lottery.example/now\r\n", i, i)
}

func hamText(i int) string {
	return fmt.Sprintf("From: anna@colleague.example\r\nSubject: Meeting notes %d\r\n\r\nHere are the notes from our project meeting, the agenda for tomorrow and the budget review.\r\n", i)
}

func learnAll(t *testing.T, s *Store) {
	t.Helper()
	for {
		n, err := s.LearnPending(context.Background(), 50)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

// Moving into Junk teaches spam, out of Junk ham; each message once per
// model, a move the other way takes the earlier lesson back, and moving
// from Junk to Trash teaches nothing.
func TestLearnFromMoves(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir(), 0)
	// Spam arrived in the inbox; the person moves it to Junk.
	var spamUIDs []uint32
	for i := range 3 {
		spamUIDs = append(spamUIDs, appendMsg(t, s, idA, "INBOX", spamText(i)).UID)
	}
	if _, err := s.Move(ctx, idA, "INBOX", spamUIDs, "Junk"); err != nil {
		t.Fatal(err)
	}
	// Ham that landed in Junk, moved back to the inbox; spam in Junk thrown away.
	ham := appendMsg(t, s, idA, "Junk", hamText(1))
	if _, err := s.Move(ctx, idA, "Junk", []uint32{ham.UID}, "INBOX"); err != nil {
		t.Fatal(err)
	}
	junkOnly := appendMsg(t, s, idA, "Junk", spamText(9))
	if _, err := s.Move(ctx, idA, "Junk", []uint32{junkOnly.UID}, "Trash"); err != nil {
		t.Fatal(err)
	}
	learnAll(t, s)
	for _, scope := range []string{idA, ServerModel} {
		if sp, h, err := s.LearnedCounts(ctx, scope); err != nil || sp != 3 || h != 1 {
			t.Fatalf("%s: spam %d ham %d %v", scope, sp, h, err)
		}
	}

	// Copying the same messages to Junk again: learned already.
	_, inbox, _ := s.Select(ctx, idA, "INBOX")
	if _, err := s.Copy(ctx, idA, "INBOX", []uint32{inbox[0].UID}, "Junk"); err != nil {
		t.Fatal(err)
	}
	learnAll(t, s)
	// The ham message moved to Junk after all: now spam, no longer ham.
	if sp, h, _ := s.LearnedCounts(ctx, idA); sp != 4 || h != 0 {
		t.Fatalf("after correcting: spam %d ham %d", sp, h)
	}
	// Moves inside the inbox's folders teach nothing.
	if err := s.CreateFolder(ctx, idA, "Work"); err != nil {
		t.Fatal(err)
	}
	other := appendMsg(t, s, idA, "INBOX", hamText(2))
	if _, err := s.Move(ctx, idA, "INBOX", []uint32{other.UID}, "Work"); err != nil {
		t.Fatal(err)
	}
	learnAll(t, s)
	if sp, h, _ := s.LearnedCounts(ctx, idA); sp != 4 || h != 0 {
		t.Fatalf("after an ordinary move: spam %d ham %d", sp, h)
	}

	// Deleting the mailbox removes its model, not what the server learned.
	if err := s.DeleteMailbox(ctx, idA); err != nil {
		t.Fatal(err)
	}
	if sp, h, _ := s.LearnedCounts(ctx, idA); sp != 0 || h != 0 {
		t.Fatalf("deleted mailbox's model: %d %d", sp, h)
	}
	if sp, _, _ := s.LearnedCounts(ctx, ServerModel); sp != 4 {
		t.Fatalf("server model after delete: %d", sp)
	}
	var left int
	s.read(ctx, func(tx *repos) error {
		n, err := tx.learnTokens.Count(ctx, ablage.Eq("scope", idA))
		left = int(n)
		return err
	})
	if left != 0 {
		t.Fatalf("%d tokens of the deleted mailbox left", left)
	}
}

// Once a model learned enough, it judges: the mailbox's own, else the
// server's; before, nothing judges.
func TestJudge(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir(), 0)
	tokens := func(text string) []uint64 { return bayes.Tokens(strings.NewReader(text)) }
	if j, err := s.Judge(ctx, idA, tokens(spamText(100))); err != nil || j.Model != "" || j.Probability != 0.5 {
		t.Fatalf("untrained: %+v %v", j, err)
	}
	// Mailbox B teaches the server enough.
	teach := func(id string, n int) {
		var spam, ham []uint32
		for i := range n {
			spam = append(spam, appendMsg(t, s, id, "INBOX", spamText(i)).UID)
			ham = append(ham, appendMsg(t, s, id, "Junk", hamText(i)).UID)
		}
		if _, err := s.Move(ctx, id, "INBOX", spam, "Junk"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Move(ctx, id, "Junk", ham, "INBOX"); err != nil {
			t.Fatal(err)
		}
		learnAll(t, s)
	}
	teach(idB, bayes.MinTrained)
	j, err := s.Judge(ctx, idA, tokens(spamText(200)))
	if err != nil || j.Model != ServerModel || j.Probability < 0.99 {
		t.Fatalf("spam with the server's model: %+v %v", j, err)
	}
	if j, _ := s.Judge(ctx, idA, tokens(hamText(200))); j.Probability > 0.01 {
		t.Fatalf("ham with the server's model: %+v", j)
	}
	if j, _ := s.Judge(ctx, idB, tokens(spamText(200))); j.Model != idB {
		t.Fatalf("B's own model: %+v", j)
	}
}

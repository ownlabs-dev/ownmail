package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func changeIDs(list []MailChange, gone bool) []string {
	var out []string
	for _, c := range list {
		if c.Gone == gone {
			out = append(out, c.ID)
		}
	}
	return out
}

func itemByUID(t *testing.T, s *Store, sid, folder string, uid uint32) MailItem {
	t.Helper()
	ctx := context.Background()
	fs, err := s.MailFolders(ctx, sid, "")
	if err != nil {
		t.Fatal(err)
	}
	var fid string
	for _, f := range fs {
		if f.Name == folder {
			fid = f.ID
		}
	}
	items, err := s.QueryMail(ctx, sid, MailFilter{FolderIDs: []string{fid}}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.UID == uid {
			return it
		}
	}
	t.Fatalf("no message %d in %s", uid, folder)
	return MailItem{}
}

// Every write raises the mailbox's counter once and stamps what it
// changed; deletions are remembered.
func TestMailChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := open(t, t.TempDir(), 0)
	st0, err := s.MailStateOf(ctx, idA)
	if err != nil {
		t.Fatal(err)
	}
	if st0.ModSeq != 0 {
		t.Fatalf("new mailbox at %d", st0.ModSeq)
	}
	r1 := appendMsg(t, s, idA, "INBOX", "Message-ID: <a@x>\r\nSubject: Hello\r\nFrom: Ann <ann@x.test>\r\nTo: bob@y.test\r\nDate: Mon, 02 Jan 2006 15:04:05 +0000\r\n\r\nhi\r\n")
	st1, _ := s.MailStateOf(ctx, idA)
	if st1.ModSeq != 1 {
		t.Fatalf("after append %d", st1.ModSeq)
	}
	m1 := itemByUID(t, s, idA, "INBOX", r1.UID)
	if !m1.HeaderKnown || m1.Subject != "Hello" || m1.From != `"Ann" <ann@x.test>` && m1.From != "Ann <ann@x.test>" || m1.MessageID != "a@x" ||
		m1.SentAt.IsZero() || m1.CreatedSeq != 1 || m1.ModSeq != 1 {
		t.Fatalf("item %+v", m1)
	}
	// A reply joins the conversation, another message starts its own.
	r2 := appendMsg(t, s, idA, "INBOX", "Message-ID: <b@x>\r\nIn-Reply-To: <a@x>\r\nSubject: Re: Hello\r\n\r\nyes\r\n")
	r3 := appendMsg(t, s, idA, "INBOX", "Message-ID: <c@x>\r\nSubject: Other\r\n\r\nno\r\n")
	m2, m3 := itemByUID(t, s, idA, "INBOX", r2.UID), itemByUID(t, s, idA, "INBOX", r3.UID)
	if m2.Thread != m1.Thread || m3.Thread == m1.Thread || m1.Thread == "" {
		t.Fatalf("threads %q %q %q", m1.Thread, m2.Thread, m3.Thread)
	}

	msgs, folders, ok, err := s.MailChanges(ctx, idA, st1.ModSeq)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := changeIDs(msgs, false); !slices.Equal(got, []string{m2.ID, m3.ID}) || len(folders) != 1 {
		t.Fatalf("changes %v %v", msgs, folders)
	}
	if !msgs[0].Created {
		t.Fatalf("not created: %+v", msgs[0])
	}

	// Flags, moving and deleting.
	st3, _ := s.MailStateOf(ctx, idA)
	if _, err := s.SetFlags(ctx, idA, "INBOX", []uint32{r1.UID}, FlagsAdd, []string{FlagSeen}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(ctx, idA, "INBOX", []uint32{r2.UID}, "Archive"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Remove(ctx, idA, "INBOX", []uint32{r3.UID}); err != nil {
		t.Fatal(err)
	}
	msgs, folders, ok, err = s.MailChanges(ctx, idA, st3.ModSeq)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got := changeIDs(msgs, false); !slices.Equal(got, []string{m1.ID, m2.ID}) {
		t.Fatalf("changed %v", got)
	}
	if got := changeIDs(msgs, true); !slices.Equal(got, []string{m3.ID}) || msgs[2].Thread != m3.Thread {
		t.Fatalf("gone %v", msgs)
	}
	for _, c := range msgs {
		if c.Created {
			t.Errorf("created %+v", c)
		}
	}
	if len(folders) != 2 { // INBOX and Archive
		t.Fatalf("folders %v", folders)
	}
	// A moved message keeps its id.
	if it := itemByUID(t, s, idA, "Archive", 1); it.ID != m2.ID {
		t.Fatalf("moved %+v", it)
	}

	// Folders.
	st4, _ := s.MailStateOf(ctx, idA)
	if err := s.CreateFolder(ctx, idA, "Projects"); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameFolder(ctx, idA, "Projects", "Work"); err != nil {
		t.Fatal(err)
	}
	_, folders, _, _ = s.MailChanges(ctx, idA, st4.ModSeq)
	if len(folders) != 1 || !folders[0].Created {
		t.Fatalf("folders %+v", folders)
	}
	work := folders[0].ID
	st5, _ := s.MailStateOf(ctx, idA)
	if err := s.DeleteFolder(ctx, idA, "Work"); err != nil {
		t.Fatal(err)
	}
	_, folders, _, _ = s.MailChanges(ctx, idA, st5.ModSeq)
	if len(folders) != 1 || !folders[0].Gone || folders[0].ID != work {
		t.Fatalf("folders %+v", folders)
	}
	// A folder made and deleted later is reported as gone (a program may
	// have fetched it in between).
	if err := s.CreateFolder(ctx, idA, "Brief"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFolder(ctx, idA, "Brief"); err != nil {
		t.Fatal(err)
	}
	_, folders, _, _ = s.MailChanges(ctx, idA, st5.ModSeq)
	if len(folders) != 2 || !folders[1].Gone || folders[1].ID == work {
		t.Fatalf("folders %+v", folders)
	}

	// Too old or not ours.
	st, _ := s.MailStateOf(ctx, idA)
	if _, _, ok, _ := s.MailChanges(ctx, idA, st.ModSeq+1); ok {
		t.Fatal("future state accepted")
	}
	if _, _, ok, _ := s.MailChanges(ctx, idA, st.ModSeq); !ok {
		t.Fatal("current state refused")
	}
}

// Pruned deletions make older states unusable.
func TestPruneMailGone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Now()
	s, err := Open(t.TempDir(), Options{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := appendMsg(t, s, idA, "INBOX", "Subject: x\r\n\r\nx\r\n")
	if _, err := s.Remove(ctx, idA, "INBOX", []uint32{r.UID}); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := s.MailChanges(ctx, idA, 0); !ok {
		t.Fatal("refused")
	}
	now = now.Add(GoneRetention + time.Hour)
	if err := s.PruneMailGone(ctx); err != nil {
		t.Fatal(err)
	}
	st, _ := s.MailStateOf(ctx, idA)
	if st.GoneFloor != 2 {
		t.Fatalf("floor %d", st.GoneFloor)
	}
	if _, _, ok, _ := s.MailChanges(ctx, idA, 1); ok {
		t.Fatal("state from before the floor accepted")
	}
	if _, _, ok, _ := s.MailChanges(ctx, idA, 2); !ok {
		t.Fatal("state at the floor refused")
	}
}

// Messages stored before get their header fields filled in; copies to
// another mailbox start their own conversation there.
func TestFillHeadersAndCopyAcross(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := open(t, t.TempDir(), 0)
	r := appendMsg(t, s, idA, "INBOX", "Message-ID: <a@x>\r\nSubject: Old\r\n\r\nhi\r\n")
	// Pretend it was stored before the header fields were kept.
	m := itemByUID(t, s, idA, "INBOX", r.UID)
	if err := s.write(ctx, func(tx *repos, _ *changes) error {
		return tx.messages.Patch(ctx, m.ID, headerCols{}.row())
	}); err != nil {
		t.Fatal(err)
	}
	if it := itemByUID(t, s, idA, "INBOX", r.UID); it.HeaderKnown || it.Thread != "M"+m.ID {
		t.Fatalf("before %+v", it)
	}
	before, _ := s.MailStateOf(ctx, idA)
	n, err := s.FillHeaders(ctx, 10)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, _ := s.FillHeaders(ctx, 10); n != 0 {
		t.Fatalf("again %d", n)
	}
	it := itemByUID(t, s, idA, "INBOX", r.UID)
	if !it.HeaderKnown || it.Subject != "Old" || it.Thread == "" || it.Thread[0] != 'T' {
		t.Fatalf("after %+v", it)
	}
	// The message changed, and the conversation it was shown in ended.
	msgs, _, _, _ := s.MailChanges(ctx, idA, before.ModSeq)
	if len(msgs) != 2 || !msgs[0].ThreadOnly || msgs[0].Thread != "M"+m.ID || msgs[1].ID != m.ID || msgs[1].Gone {
		t.Fatalf("fill not reported: %+v", msgs)
	}

	if _, err := s.CopyAcross(ctx, idA, "INBOX", []uint32{r.UID}, idB, "INBOX", CrossOptions{}); err != nil {
		t.Fatal(err)
	}
	c := itemByUID(t, s, idB, "INBOX", 1)
	if c.Subject != "Old" || c.Thread == it.Thread || c.CreatedSeq != 1 {
		t.Fatalf("copy %+v", c)
	}
}

// After restoring a backup the epoch changes, so mail programs start over.
func TestRestoreChangesEpoch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir, 0)
	appendMsg(t, s, idA, "INBOX", "Subject: x\r\n\r\nx\r\n")
	before, _ := s.MailStateOf(ctx, idA)
	s.Close()
	if err := os.WriteFile(filepath.Join(dir, RestoredFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := open(t, dir, 0)
	if _, err := s2.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	after, _ := s2.MailStateOf(ctx, idA)
	if after.Epoch == before.Epoch || after.ModSeq != before.ModSeq {
		t.Fatalf("before %+v after %+v", before, after)
	}
}

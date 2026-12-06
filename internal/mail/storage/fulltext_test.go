package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func indexAll(t *testing.T, s *Store) {
	t.Helper()
	for {
		n, err := s.IndexText(context.Background(), 100)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

func searchUIDs(t *testing.T, s *Store, sid, text string, field TextField) (match, unknown []uint32) {
	t.Helper()
	ctx := context.Background()
	m, err := s.SearchText(ctx, sid, text, field)
	if err != nil {
		t.Fatal(err)
	}
	_, msgs, err := s.Select(ctx, sid, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range msgs {
		ok, known := m.Has(msg)
		switch {
		case !known:
			unknown = append(unknown, msg.UID)
		case ok:
			match = append(match, msg.UID)
		}
	}
	return match, unknown
}

func TestFullText(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir, 0)
	appendMsg(t, s, idA, "INBOX", "Subject: Grüße aus München\r\nFrom: Ann <ann@example.org>\r\n\r\nThe quarterly report is ready.\r\n")
	appendMsg(t, s, idA, "INBOX", "Subject: Lunch\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/html\r\n\r\n<p>Pizza <b>tomorrow</b></p><script>secretword</script>\r\n--b\r\nContent-Type: application/pdf\r\nContent-Disposition: attachment; filename=menu.pdf\r\n\r\nquarterly\r\n--b--\r\n")
	appendMsg(t, s, idB, "INBOX", "Subject: report\r\n\r\nreport for B\r\n")

	// Before indexing nothing is known.
	if m, u := searchUIDs(t, s, idA, "report", TextAll); len(m) != 0 || len(u) != 2 {
		t.Fatalf("before %v %v", m, u)
	}
	indexAll(t, s)
	for _, c := range []struct {
		text  string
		field TextField
		want  []uint32
	}{
		{"report", TextAll, []uint32{1}},
		{"REP", TextAll, []uint32{1}},         // word beginnings, no case
		{"munchen", TextAll, []uint32{1}},     // no accents
		{"ann example", TextAll, []uint32{1}}, // the sender, every word
		{"report pizza", TextAll, nil},
		{"tomorrow", TextBody, []uint32{2}}, // HTML as text
		{"secretword", TextAll, nil},        // scripts are not text
		{"menu", TextAll, []uint32{2}},      // attachment names
		{"menu", TextBody, nil},
		{"quarterly", TextAll, []uint32{1}}, // attachments' content is not
	} {
		m, u := searchUIDs(t, s, idA, c.text, c.field)
		if len(u) != 0 || len(m) != len(c.want) || (len(m) > 0 && m[0] != c.want[0]) {
			t.Errorf("%q: got %v (unknown %v), want %v", c.text, m, u, c.want)
		}
	}
	if m, err := s.SearchText(ctx, idA, "  ,; ", TextAll); err != nil || m != nil {
		t.Fatalf("no words: %v %v", m, err)
	}

	// New mail is unknown until indexed; a copy shares the document.
	appendMsg(t, s, idA, "INBOX", "Subject: another report\r\n\r\nx\r\n")
	if m, u := searchUIDs(t, s, idA, "report", TextAll); len(m) != 1 || len(u) != 1 || u[0] != 3 {
		t.Fatalf("new %v %v", m, u)
	}
	indexAll(t, s)
	if _, err := s.Copy(ctx, idA, "INBOX", []uint32{1}, "INBOX"); err != nil {
		t.Fatal(err)
	}
	indexAll(t, s)
	if m, u := searchUIDs(t, s, idA, "report", TextAll); len(m) != 3 || len(u) != 0 {
		t.Fatalf("copy %v %v", m, u)
	}

	// Gone messages leave the index.
	if _, err := s.Remove(ctx, idA, "INBOX", []uint32{1, 4}); err != nil {
		t.Fatal(err)
	}
	if err := s.SweepText(ctx); err != nil {
		t.Fatal(err)
	}
	st, _ := s.TextStatusOf(ctx, idA)
	if st.Indexed != 2 || st.Behind != 0 {
		t.Fatalf("status %+v", st)
	}

	// After a restore the index is made again.
	s.Close()
	os.WriteFile(filepath.Join(dir, RestoredFile), nil, 0o600)
	s2 := open(t, dir, 0)
	if st, _ := s2.TextStatusOf(ctx, idA); st.Indexed != 0 || st.Behind != 2 {
		t.Fatalf("after restore %+v", st)
	}
	indexAll(t, s2)
	if m, _ := searchUIDs(t, s2, idA, "another", TextAll); len(m) != 1 {
		t.Fatalf("reindexed %v", m)
	}
}

// A broken index file is replaced.
func TestFullTextBroken(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, TextFileName), []byte("not a database at all, really not"), 0o600)
	s := open(t, dir, 0)
	appendMsg(t, s, idA, "INBOX", "Subject: hello\r\n\r\nx\r\n")
	indexAll(t, s)
	if m, _ := searchUIDs(t, s, idA, "hello", TextAll); len(m) != 1 {
		t.Fatalf("got %v", m)
	}
}

package control

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// archiveMail is the fake mail service with an archive.
type archiveMail struct {
	*fakeMail
	asked []config.ArchiveSearch
}

func (m *archiveMail) SearchArchive(_ context.Context, q config.ArchiveSearch) (config.ArchiveResult, error) {
	m.asked = append(m.asked, q)
	return config.ArchiveResult{Entries: []config.ArchiveEntry{{ID: "a1", Mailbox: "info@" + q.Domain, Subject: "Rechnung"}}}, nil
}

func (m *archiveMail) ArchivedMessage(_ context.Context, domain, id string) (io.ReadCloser, error) {
	if id != "a1" {
		return nil, &config.Error{Status: 404, Msg: "no such archived message"}
	}
	return io.NopCloser(strings.NewReader("Subject: Rechnung\r\n\r\nx")), nil
}

func (m *archiveMail) ExportArchive(_ context.Context, q config.ArchiveSearch) (io.ReadCloser, error) {
	m.asked = append(m.asked, q)
	return io.NopCloser(strings.NewReader("PK")), nil
}

func TestMailArchive(t *testing.T) {
	ctx := context.Background()
	w := newMailWorld(t)
	am := &archiveMail{fakeMail: w.mail}
	w.svc.mail = am
	const dom = "bobsite.example.com"
	bob := domainAdmin(t, w.svc, "keeper@example.org", dom)

	// Settings: within range, pushed, recorded.
	if _, err := w.svc.SetMailDomainArchive(ctx, bob, dom, MailDomainArchive{Years: 31}); kindOf(err) != Invalid {
		t.Fatalf("31 years: %v", err)
	}
	v, err := w.svc.SetMailDomainArchive(ctx, bob, dom, MailDomainArchive{Years: 10, Hold: true})
	if err != nil || v.Archive != (MailDomainArchive{Years: 10, Hold: true}) {
		t.Fatalf("set: %+v %v", v.Archive, err)
	}
	var pushed *config.Domain
	for i, d := range w.mail.last().Domains {
		if d.Name == dom {
			pushed = &w.mail.last().Domains[i]
		}
	}
	if pushed == nil || pushed.ArchiveYears != 10 || !pushed.ArchiveHold {
		t.Fatalf("pushed: %+v", pushed)
	}
	if acts := w.activity(t, "mail.domain.archive"); len(acts) != 1 || acts[0].Detail != "kept 10 years; on hold" {
		t.Fatalf("activity: %+v", acts)
	}
	// Another admin's domain does not exist for bob.
	if _, err := w.svc.SetMailDomainArchive(ctx, bob, "rootsite.example.com", MailDomainArchive{Years: 1}); kindOf(err) != NotFound {
		t.Fatalf("other domain: %v", err)
	}

	// Looking into it: a password session only; every look recorded.
	token := bob
	token.Via = ViaToken
	if _, err := w.svc.SearchMailArchive(ctx, token, dom, ArchiveQuery{}); kindOf(err) != Forbidden {
		t.Fatalf("token: %v", err)
	}
	after := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	res, err := w.svc.SearchMailArchive(ctx, bob, dom, ArchiveQuery{Text: "rechnung", After: after})
	if err != nil || len(res.Entries) != 1 || am.asked[0].Domain != dom || am.asked[0].Text != "rechnung" {
		t.Fatalf("search: %+v %v %+v", res, err, am.asked)
	}
	if _, err := w.svc.SearchMailArchive(ctx, bob, dom, ArchiveQuery{Text: "rechnung", Cursor: "next"}); err != nil {
		t.Fatal(err)
	}
	if acts := w.activity(t, "mail.archive.searched"); len(acts) != 1 || acts[0].Detail != `"rechnung", from 2026-01-01` {
		t.Fatalf("searched (only the first page counts): %+v", acts)
	}
	body, err := w.svc.ArchivedMailMessage(ctx, bob, dom, "a1")
	if err != nil {
		t.Fatal(err)
	}
	body.Close()
	if _, err := w.svc.ArchivedMailMessage(ctx, bob, dom, "nope"); kindOf(err) != NotFound {
		t.Fatalf("unknown message: %v", err)
	}
	ex, err := w.svc.ExportMailArchive(ctx, bob, dom, ArchiveQuery{})
	if err != nil || !strings.HasPrefix(ex.FileName, "archive-"+dom+"-") {
		t.Fatalf("export: %+v %v", ex, err)
	}
	ex.Body.Close()
	for _, action := range []string{"mail.archive.opened", "mail.archive.exported"} {
		if len(w.activity(t, action)) != 1 {
			t.Fatalf("%s not recorded", action)
		}
	}
	if _, err := w.svc.SearchMailArchive(ctx, bob, "rootsite.example.com", ArchiveQuery{}); kindOf(err) != NotFound {
		t.Fatalf("other domain's archive: %v", err)
	}
}

func kindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	if err == nil {
		return ok
	}
	return -1
}

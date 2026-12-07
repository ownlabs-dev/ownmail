package control

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// The archive of a domain (#41): a copy of every message that reaches or
// leaves one of its mailboxes, kept for the years the domain says, apart
// from the mailboxes. The mail service keeps it; here admins of the
// domain set it and look into it. Looking into it shows other people's
// mail, so it needs a password session (never an access token), and
// every search, opened message and export is recorded in the activity
// log with what was asked.

// MailDomainArchive is how a domain keeps its archive: Years (0: it keeps
// none) and Hold (nothing is removed, also past the years).
type MailDomainArchive struct {
	Years int  `json:"years"`
	Hold  bool `json:"hold"`
}

// MailArchive is what OwnMail needs from the mail service for the
// archive; *config.Client satisfies it.
type MailArchive interface {
	SearchArchive(ctx context.Context, q config.ArchiveSearch) (config.ArchiveResult, error)
	ArchivedMessage(ctx context.Context, domain, id string) (io.ReadCloser, error)
	ExportArchive(ctx context.Context, q config.ArchiveSearch) (io.ReadCloser, error)
}

var _ MailArchive = (*config.Client)(nil)

func (s *Service) archiveService() (MailArchive, error) {
	if s.mail == nil {
		return nil, coded(Conflict, "mail_service_down", "the mail service is not running")
	}
	m, ok := s.mail.(MailArchive)
	if !ok {
		return nil, coded(Conflict, "no_archive", "this mail service keeps no archive")
	}
	return m, nil
}

func archiveDetail(a MailDomainArchive) string {
	if a.Years == 0 {
		if a.Hold {
			return "no new copies; on hold"
		}
		return "no new copies"
	}
	d := "kept " + strconv.Itoa(a.Years) + " years"
	if a.Hold {
		d += "; on hold"
	}
	return d
}

// SetMailDomainArchive sets how long the domain keeps a copy of all its
// mail (0: no new copies) and whether nothing may be removed (hold).
func (s *Service) SetMailDomainArchive(ctx context.Context, a Actor, domain string, in MailDomainArchive) (MailDomain, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return MailDomain{}, err
	}
	if err := needMailWrite(a); err != nil {
		return MailDomain{}, err
	}
	if in.Years < 0 || in.Years > config.MaxArchiveYears {
		return MailDomain{}, coded(Invalid, "archive_years", "mail is kept between 1 and {max} years, or not at all", "max", strconv.Itoa(config.MaxArchiveYears))
	}
	if md.ArchiveYears == in.Years && md.ArchiveHold == in.Hold {
		return s.mailDomainViewFor(ctx, a, md)
	}
	if err := s.store.SetMailDomainArchive(ctx, md.Domain, in.Years, in.Hold); err != nil {
		return MailDomain{}, storeError(err)
	}
	s.record(ctx, a, "mail.domain.archive", md.Domain, archiveDetail(in))
	md.ArchiveYears, md.ArchiveHold = in.Years, in.Hold
	v, err := s.mailDomainViewFor(ctx, a, md)
	if err != nil {
		return MailDomain{}, err
	}
	return v, s.mailChanged(ctx, md.Domain)
}

// ArchiveQuery is a search of a domain's archive: Text in sender,
// recipients, subject and mailbox; After and Before bound when the copy
// was made; Cursor goes on from an earlier page.
type ArchiveQuery struct {
	Text   string
	After  time.Time
	Before time.Time
	Cursor string
}

func (q ArchiveQuery) detail() string {
	var parts []string
	if t := strings.TrimSpace(q.Text); t != "" {
		if len(t) > 100 {
			t = t[:100]
		}
		parts = append(parts, strconv.Quote(t))
	}
	if !q.After.IsZero() {
		parts = append(parts, "from "+q.After.UTC().Format("2006-01-02"))
	}
	if !q.Before.IsZero() {
		parts = append(parts, "until "+q.Before.UTC().Format("2006-01-02"))
	}
	if len(parts) == 0 {
		return "everything"
	}
	return strings.Join(parts, ", ")
}

// archiveAccess checks that the actor may look into the domain's archive.
func (s *Service) archiveAccess(ctx context.Context, a Actor, domain string) (string, MailArchive, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return "", nil, err
	}
	if err := needSession(a, "looking into the archive"); err != nil {
		return "", nil, err
	}
	m, err := s.archiveService()
	return md.Domain, m, err
}

func archiveError(err error) error {
	var e *config.Error
	if errors.As(err, &e) && e.Status == 404 {
		return coded(NotFound, "archived_not_found", "the archive has no such message")
	}
	return transferError(err, "the archive")
}

// SearchMailArchive lists a page of the domain's archive, newest first.
// The first page of a search is recorded in the activity log.
func (s *Service) SearchMailArchive(ctx context.Context, a Actor, domain string, q ArchiveQuery) (config.ArchiveResult, error) {
	d, m, err := s.archiveAccess(ctx, a, domain)
	if err != nil {
		return config.ArchiveResult{}, err
	}
	if len(q.Text) > 200 {
		return config.ArchiveResult{}, coded(Invalid, "archive_search_long", "search for at most 200 characters")
	}
	res, err := m.SearchArchive(ctx, config.ArchiveSearch{Domain: d, Text: q.Text, After: q.After, Before: q.Before, Cursor: q.Cursor})
	if err != nil {
		return config.ArchiveResult{}, archiveError(err)
	}
	if q.Cursor == "" {
		s.record(ctx, a, "mail.archive.searched", d, q.detail())
	}
	return res, nil
}

// ArchivedMailMessage streams one archived message of the domain; the
// caller closes it. It is recorded in the activity log.
func (s *Service) ArchivedMailMessage(ctx context.Context, a Actor, domain, id string) (io.ReadCloser, error) {
	d, m, err := s.archiveAccess(ctx, a, domain)
	if err != nil {
		return nil, err
	}
	body, err := m.ArchivedMessage(ctx, d, id)
	if err != nil {
		return nil, archiveError(err)
	}
	s.record(ctx, a, "mail.archive.opened", d, "message "+id)
	return body, nil
}

// ExportMailArchive streams the matching messages of the domain's archive
// as a zip file; the caller closes Body. It is recorded in the activity
// log.
func (s *Service) ExportMailArchive(ctx context.Context, a Actor, domain string, q ArchiveQuery) (MailExport, error) {
	d, m, err := s.archiveAccess(ctx, a, domain)
	if err != nil {
		return MailExport{}, err
	}
	body, err := m.ExportArchive(ctx, config.ArchiveSearch{Domain: d, Text: q.Text, After: q.After, Before: q.Before})
	if err != nil {
		return MailExport{}, archiveError(err)
	}
	s.record(ctx, a, "mail.archive.exported", d, q.detail())
	return MailExport{Body: body, FileName: "archive-" + d + "-" + s.now().UTC().Format("2006-01-02") + ".zip"}, nil
}

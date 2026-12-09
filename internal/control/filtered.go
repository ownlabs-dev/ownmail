package control

import (
	"context"
	"errors"
	"strconv"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// Filtered mail (#157): what the mail service refused or put in Junk, per
// domain, with when, to and from whom, the subject and why, never the
// content. Admins of the domain look into it with a password session
// (it shows other people's subjects); every look and every message moved
// out of Junk is recorded in the activity log. Dangerous mail from a
// trusted relay is held in the mail service's quarantine (#180): they
// release it into the recipient's Junk or delete it, both recorded too.
// Per mailbox, they see how much its spam filter learned and can make it
// forget.

// MailFiltered is what OwnMail needs from the mail service for it;
// *config.Client satisfies it.
type MailFiltered interface {
	SearchFiltered(ctx context.Context, domain, text, cursor string) (config.FilteredResult, error)
	MoveFilteredToInbox(ctx context.Context, domain, id string) (config.FilteredEntry, error)
	ReleaseFiltered(ctx context.Context, domain, id string) (config.FilteredEntry, error)
	DeleteFiltered(ctx context.Context, domain, id string) (config.FilteredEntry, error)
	Learned(ctx context.Context, storageID string) (config.LearnedCounts, error)
	ForgetLearned(ctx context.Context, storageID string) error
}

var _ MailFiltered = (*config.Client)(nil)

func (s *Service) filteredService() (MailFiltered, error) {
	if s.mail == nil {
		return nil, coded(Conflict, "mail_service_down", "the mail service is not running")
	}
	m, ok := s.mail.(MailFiltered)
	if !ok {
		return nil, coded(Conflict, "no_filtered", "this mail service keeps no record of filtered mail")
	}
	return m, nil
}

// filteredAccess checks that the actor may look into the domain's
// filtered mail.
func (s *Service) filteredAccess(ctx context.Context, a Actor, domain string) (string, MailFiltered, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return "", nil, err
	}
	if err := needSession(a, "looking at filtered mail"); err != nil {
		return "", nil, err
	}
	m, err := s.filteredService()
	return md.Domain, m, err
}

// FilteredMail lists a page of the domain's filtered mail, newest first.
// The first page of a look is recorded in the activity log.
func (s *Service) FilteredMail(ctx context.Context, a Actor, domain, text, cursor string) (config.FilteredResult, error) {
	d, m, err := s.filteredAccess(ctx, a, domain)
	if err != nil {
		return config.FilteredResult{}, err
	}
	if len(text) > 200 {
		return config.FilteredResult{}, coded(Invalid, "filtered_search_long", "search for at most 200 characters")
	}
	res, err := m.SearchFiltered(ctx, d, text, cursor)
	if err != nil {
		return config.FilteredResult{}, transferError(err, "the record of filtered mail")
	}
	if cursor == "" {
		detail := "everything"
		if text != "" {
			detail = strconv.Quote(text)
		}
		s.record(ctx, a, "mail.filtered.viewed", d, detail)
	}
	return res, nil
}

// MoveFilteredToInbox moves a message that went to Junk to its mailbox's
// inbox, which also teaches the mailbox's filter that it is wanted.
func (s *Service) MoveFilteredToInbox(ctx context.Context, a Actor, domain, id string) (config.FilteredEntry, error) {
	d, m, err := s.filteredAccess(ctx, a, domain)
	if err != nil {
		return config.FilteredEntry{}, err
	}
	if err := needMailWrite(a); err != nil {
		return config.FilteredEntry{}, err
	}
	e, err := m.MoveFilteredToInbox(ctx, d, id)
	var ce *config.Error
	if errors.As(err, &ce) && ce.Status == 409 {
		return config.FilteredEntry{}, coded(Conflict, "not_in_junk", "this message is no longer in Junk: someone moved or deleted it")
	}
	if err != nil {
		return config.FilteredEntry{}, transferError(err, "moving the message")
	}
	s.record(ctx, a, "mail.filtered.moved", e.Recipient, "from "+e.Sender)
	return e, nil
}

// ReleaseQuarantined puts a message held in the quarantine (a dangerous
// attachment or known malware, from a trusted relay) into its recipient's
// Junk folder, with a warning in front of its subject.
func (s *Service) ReleaseQuarantined(ctx context.Context, a Actor, domain, id string) (config.FilteredEntry, error) {
	d, m, err := s.filteredAccess(ctx, a, domain)
	if err != nil {
		return config.FilteredEntry{}, err
	}
	if err := needMailWrite(a); err != nil {
		return config.FilteredEntry{}, err
	}
	e, err := m.ReleaseFiltered(ctx, d, id)
	var ce *config.Error
	switch {
	case errors.As(err, &ce) && ce.Status == 409:
		return config.FilteredEntry{}, coded(Conflict, "not_quarantined", "this message is no longer held: someone released or deleted it")
	case errors.As(err, &ce) && ce.Status == 507:
		return config.FilteredEntry{}, coded(Conflict, "quarantine_mailbox_full", "the mailbox is full; the message stays held")
	case err != nil:
		return config.FilteredEntry{}, transferError(err, "releasing the message")
	}
	s.record(ctx, a, "mail.filtered.released", e.Recipient, "from "+e.Sender)
	return e, nil
}

// DeleteQuarantined deletes a message held in the quarantine for one
// recipient; the message itself goes once no other recipient's entry
// keeps it.
func (s *Service) DeleteQuarantined(ctx context.Context, a Actor, domain, id string) error {
	d, m, err := s.filteredAccess(ctx, a, domain)
	if err != nil {
		return err
	}
	if err := needMailWrite(a); err != nil {
		return err
	}
	e, err := m.DeleteFiltered(ctx, d, id)
	var ce *config.Error
	if errors.As(err, &ce) && ce.Status == 404 {
		return coded(NotFound, "not_quarantined", "this message is no longer held: someone released or deleted it")
	}
	if err != nil {
		return transferError(err, "deleting the message")
	}
	s.record(ctx, a, "mail.filtered.deleted", e.Recipient, "from "+e.Sender)
	return nil
}

// MailboxLearned tells how much a mailbox's spam filter learned.
func (s *Service) MailboxLearned(ctx context.Context, a Actor, id string) (config.LearnedCounts, error) {
	mb, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return config.LearnedCounts{}, err
	}
	m, err := s.filteredService()
	if err != nil {
		return config.LearnedCounts{}, err
	}
	l, err := m.Learned(ctx, mb.StorageID)
	if err != nil {
		return config.LearnedCounts{}, transferError(err, "the spam filter")
	}
	return l, nil
}

// ForgetMailboxLearned makes a mailbox's spam filter forget what it
// learned; it starts over (the server's filter keeps what it learned).
func (s *Service) ForgetMailboxLearned(ctx context.Context, a Actor, id string) error {
	mb, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return err
	}
	if err := needMailWrite(a); err != nil {
		return err
	}
	m, err := s.filteredService()
	if err != nil {
		return err
	}
	if err := m.ForgetLearned(ctx, mb.StorageID); err != nil {
		return transferError(err, "the spam filter")
	}
	s.record(ctx, a, "mail.mailbox.forget-learned", mb.LocalPart+"@"+mb.Domain, "")
	return nil
}

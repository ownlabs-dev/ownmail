package storage

import (
	"context"
	"errors"
	"time"

	"github.com/ownlabs-dev/ablage"
)

// prefs reads the mailbox's settings (the defaults when it made none).
func (s *Store) prefs(ctx context.Context, id string) (accountPrefRec, error) {
	if err := checkID(id); err != nil {
		return accountPrefRec{}, err
	}
	r, err := s.r.accountPrefs.Get(ctx, id)
	if errors.Is(err, ablage.ErrNotFound) {
		return accountPrefRec{ID: id}, nil
	}
	return r, err
}

// setPrefs changes the mailbox's settings with fn, leaving the others.
func (s *Store) setPrefs(ctx context.Context, id string, fn func(*accountPrefRec)) error {
	if err := checkID(id); err != nil {
		return err
	}
	return s.write(ctx, func(tx *repos, _ *changes) error {
		r, err := tx.accountPrefs.Get(ctx, id)
		if errors.Is(err, ablage.ErrNotFound) {
			r, err = accountPrefRec{ID: id}, nil
		}
		if err != nil {
			return err
		}
		fn(&r)
		return tx.accountPrefs.Upsert(ctx, &r)
	})
}

// FreeBusyHidden tells whether the mailbox's person turned off showing
// others in the organisation when they are busy (G5a); off by default.
func (s *Store) FreeBusyHidden(ctx context.Context, id string) (bool, error) {
	r, err := s.prefs(ctx, id)
	return r.FreeBusyHidden, err
}

// SetFreeBusyHidden sets whether others in the organisation may not see
// when the mailbox's person is busy.
func (s *Store) SetFreeBusyHidden(ctx context.Context, id string, hidden bool) error {
	return s.setPrefs(ctx, id, func(r *accountPrefRec) { r.FreeBusyHidden = hidden })
}

// InvitationMail tells whether the mailbox's person gets a notification
// mail for invitations, changes and cancellations that reach their
// calendar from inside the organisation (G5b-1b); on by default.
func (s *Store) InvitationMail(ctx context.Context, id string) (bool, error) {
	r, err := s.prefs(ctx, id)
	return !r.InvitationMailOff, err
}

// SetInvitationMail turns the notification mail for invitations on or off.
func (s *Store) SetInvitationMail(ctx context.Context, id string, on bool) error {
	return s.setPrefs(ctx, id, func(r *accountPrefRec) { r.InvitationMailOff = !on })
}

// Language is the language of the mails to the mailbox's person, as they
// chose it in the mailbox area ("" before they chose one: English).
func (s *Store) Language(ctx context.Context, id string) (string, error) {
	r, err := s.prefs(ctx, id)
	return r.Language, err
}

// SetLanguage sets the language of the mails to the mailbox's person.
func (s *Store) SetLanguage(ctx context.Context, id, language string) error {
	return s.setPrefs(ctx, id, func(r *accountPrefRec) { r.Language = language })
}

// MaxSignature bounds a signature (characters).
const MaxSignature = 4000

// Signature is the text the mailbox's person signs their mail with ("" for
// none).
func (s *Store) Signature(ctx context.Context, id string) (string, error) {
	r, err := s.prefs(ctx, id)
	return r.Signature, err
}

// SetSignature sets the text the mailbox's person signs their mail with.
func (s *Store) SetSignature(ctx context.Context, id, signature string) error {
	return s.setPrefs(ctx, id, func(r *accountPrefRec) { r.Signature = signature })
}

// ScheduleDefault is the id of the calendar the mailbox chose for new
// invitations ("" for none chosen). The calendar may be gone since.
func (s *Store) ScheduleDefault(ctx context.Context, id string) (string, error) {
	r, err := s.prefs(ctx, id)
	return r.ScheduleDefault, err
}

// SetScheduleDefault sets the calendar new invitations go to ("" for the
// usual one).
func (s *Store) SetScheduleDefault(ctx context.Context, id, collection string) error {
	return s.setPrefs(ctx, id, func(r *accountPrefRec) { r.ScheduleDefault = collection })
}

// TwoFactorOnAt is when the mailbox's person turned on two-factor sign-in
// to the mailbox area; zero when it is off. An admin turning it off is
// compared with it (config.Mailbox.TwoFactorOffAt).
func (s *Store) TwoFactorOnAt(ctx context.Context, id string) (time.Time, error) {
	r, err := s.prefs(ctx, id)
	return r.TwoFactorOnAt, err
}

// SetTwoFactorOnAt records when two-factor sign-in was turned on; the zero
// time records that it is off.
func (s *Store) SetTwoFactorOnAt(ctx context.Context, id string, at time.Time) error {
	return s.setPrefs(ctx, id, func(r *accountPrefRec) { r.TwoFactorOnAt = at })
}

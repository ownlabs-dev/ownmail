package control

import (
	"context"
	"log/slog"

	"github.com/ownlabs-dev/ownmail/internal/errorreports"
)

// Error reports: OwnMail can send anonymous reports of crashes and errors
// to its developers (package errorreports). They are off until the person
// setting up the server or an administrator who manages the whole server
// turns them on; nothing is chosen for them. Only a release build that
// knows where to send them offers the choice, and -error-reports=false
// turns them off for good. Changing the choice needs a password session,
// like changing how OwnMail updates: a program with an access token never
// decides what leaves the server.

// Keys of the settings table.
const (
	keyErrorReports   = "error_reports"    // "on", "off" or unset (not chosen yet)
	keyErrorReportsID = "error_reports_id" // the random id of this installation, new each time they are turned on
)

// States of error reports.
const (
	ErrorReportsOn        = "on"
	ErrorReportsOff       = "off"
	ErrorReportsUndecided = "undecided"
)

// ErrorReporter sends the reports; *errorreports.Reporter satisfies it.
type ErrorReporter interface {
	Available() bool
	SetEnabled(on bool, id string)
	Example(id string) errorreports.Report
}

// ErrorReports is what the settings show of error reports.
type ErrorReports struct {
	// Available: this build can send reports. Without, the choice is not
	// offered.
	Available bool `json:"available"`
	// State is "on", "off" or "undecided".
	State string `json:"state"`
	// Locked: turned off when the server was started (-error-reports=false).
	Locked bool `json:"locked"`
	// Example is a report as one would be sent from this server.
	Example *errorreports.Report `json:"example"`
}

func (s *Service) errorReportsAvailable() bool {
	return s.reporter != nil && s.reporter.Available()
}

func (s *Service) errorReportsState(m map[string]string) string {
	if s.opts.ErrorReportsOff {
		return ErrorReportsOff
	}
	switch m[keyErrorReports] {
	case ErrorReportsOn:
		return ErrorReportsOn
	case ErrorReportsOff:
		return ErrorReportsOff
	}
	return ErrorReportsUndecided
}

// applyErrorReports hands the stored choice to the reporter.
func (s *Service) applyErrorReports(m map[string]string) {
	if s.reporter == nil {
		return
	}
	on := s.errorReportsAvailable() && s.errorReportsState(m) == ErrorReportsOn && m[keyErrorReportsID] != ""
	s.reporter.SetEnabled(on, m[keyErrorReportsID])
}

func (s *Service) errorReportsView(m map[string]string) ErrorReports {
	v := ErrorReports{Available: s.errorReportsAvailable(), State: s.errorReportsState(m), Locked: s.opts.ErrorReportsOff}
	if v.Available {
		// Before reports are turned on there is no id yet: "".
		ex := s.reporter.Example(m[keyErrorReportsID])
		v.Example = &ex
	}
	return v
}

// ErrorReports returns the state of error reports.
func (s *Service) ErrorReports(ctx context.Context, a Actor) (ErrorReports, error) {
	if err := needAdminRead(a); err != nil {
		return ErrorReports{}, err
	}
	m, err := s.store.Settings(ctx)
	if err != nil {
		return ErrorReports{}, storeError(err)
	}
	return s.errorReportsView(m), nil
}

// SetErrorReports turns error reports on or off.
func (s *Service) SetErrorReports(ctx context.Context, a Actor, on bool) (ErrorReports, error) {
	if err := needAdmin(a); err != nil {
		return ErrorReports{}, err
	}
	if err := needSession(a, "turning error reports on or off"); err != nil {
		return ErrorReports{}, err
	}
	s.settingsWrite.Lock()
	defer s.settingsWrite.Unlock()
	m, err := s.saveErrorReports(ctx, a, on)
	if err != nil {
		return ErrorReports{}, err
	}
	return s.errorReportsView(m), nil
}

// saveErrorReports stores the choice and applies it; the caller holds
// settingsWrite.
func (s *Service) saveErrorReports(ctx context.Context, a Actor, on bool) (map[string]string, error) {
	if on && !s.errorReportsAvailable() {
		return nil, coded(Conflict, "error_reports_unavailable", "this version of OwnMail cannot send error reports")
	}
	if on && s.opts.ErrorReportsOff {
		return nil, lockedError("-error-reports=false")
	}
	m, err := s.store.Settings(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	values := map[string]string{}
	if on && s.errorReportsState(m) != ErrorReportsOn {
		values[keyErrorReports], values[keyErrorReportsID] = ErrorReportsOn, errorreports.NewID()
	}
	if !on && m[keyErrorReports] != ErrorReportsOff {
		values[keyErrorReports], values[keyErrorReportsID] = ErrorReportsOff, ""
	}
	if len(values) > 0 {
		if err := s.store.PutSettings(ctx, values); err != nil {
			return nil, storeError(err)
		}
		for k, v := range values {
			if v == "" {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		s.record(ctx, a, "settings.error_reports", "", map[bool]string{true: "sends anonymous error reports", false: "sends no error reports"}[on])
	}
	s.applyErrorReports(m)
	return m, nil
}

// loadErrorReports applies the stored choice at start.
func (s *Service) loadErrorReports(ctx context.Context) {
	m, err := s.store.Settings(ctx)
	if err != nil {
		slog.Warn("error reports stay off: settings not read", "err", err)
		if s.reporter != nil {
			s.reporter.SetEnabled(false, "")
		}
		return
	}
	s.applyErrorReports(m)
}

// ErrorReportsOffered tells the setup screen whether to ask about error
// reports: this build can send them and they are not turned off for good.
// Anyone may ask; it only tells whether this is a release build.
func (s *Service) ErrorReportsOffered() bool {
	return s.errorReportsAvailable() && !s.opts.ErrorReportsOff
}

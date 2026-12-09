package control

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// A relay per mail domain (#179): mail a domain's mailboxes and addresses
// send to other servers goes through the domain's own relay instead of the
// server-wide one (relay.go) or directly, for example because the domain's
// provider wants its mail sent through its own server. The mail service
// decides which mail is the domain's (queue.relayFor). It is stored with
// the domain in the same shape as the server-wide relay, the password
// sealed under the same relayPurpose: it is the same kind of secret, used
// the same way, and the purpose is a stored format that must not grow
// variants without need.
//
// Who may set it: admins of the domain, also those who manage only some
// domains. It sends that domain's own mail through a server of their
// choice, which they could do as well from a mail program with the
// domain's mailboxes; mail of other domains and the server's addresses
// are not touched. As for the server-wide relay, only a person signed in
// with a password may set or test it: a relay sees every message the
// domain sends, so an access token must not be able to point mail at
// one, and the password is a secret.

// domainRelaySettings is the stored relay of d, nil for none.
func domainRelaySettings(d store.MailDomain) *relaySettings {
	if d.Relay == "" {
		return nil
	}
	var r relaySettings
	if err := json.Unmarshal([]byte(d.Relay), &r); err != nil || r.Host == "" {
		slog.Warn("ignoring the stored relay of a domain", "domain", d.Domain, "err", err)
		return nil
	}
	return &r
}

// domainRelay is the relay of d to push, nil for none.
func (s *Service) domainRelay(d store.MailDomain) (*config.Relay, error) {
	r, err := s.openRelay(domainRelaySettings(d))
	if err != nil {
		return nil, fmt.Errorf("domain %s: %w", d.Domain, err)
	}
	return r, nil
}

// SetMailDomainRelay sets the domain's own relay; an empty Host removes
// it, and the domain's mail goes out like that of the others again. A
// password left out is kept only for the same host and user name.
func (s *Service) SetMailDomainRelay(ctx context.Context, a Actor, domain string, in RelayInput) (MailDomain, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return MailDomain{}, err
	}
	if err := needMailWrite(a); err != nil {
		return MailDomain{}, err
	}
	if err := needPerson(a, "setting a relay"); err != nil {
		return MailDomain{}, err
	}
	cur := domainRelaySettings(md)
	var stored, detail string
	if strings.TrimSpace(in.Host) == "" {
		if cur == nil {
			return s.mailDomainViewFor(ctx, a, md)
		}
		detail = "removed"
	} else {
		r, err := s.relayFrom(in, cur)
		if err != nil {
			return MailDomain{}, err
		}
		if _, stored, err = s.sealRelay(r); err != nil {
			return MailDomain{}, err
		}
		detail = fmt.Sprintf("%s:%d", r.Host, r.Port)
		if r.Username != "" {
			detail += " as " + r.Username
		}
	}
	if err := s.store.SetMailDomainRelay(ctx, md.Domain, stored); err != nil {
		return MailDomain{}, storeError(err)
	}
	s.record(ctx, a, "mail.domain.relay", md.Domain, detail)
	md.Relay = stored
	v, err := s.mailDomainViewFor(ctx, a, md)
	if err != nil {
		return MailDomain{}, err
	}
	return v, s.mailChanged(ctx, md.Domain)
}

// TestMailDomainRelay connects to the relay in (with the domain's saved
// password when none is given and host and user name are the saved ones)
// and signs in, as sending would. Nothing is sent or saved.
func (s *Service) TestMailDomainRelay(ctx context.Context, a Actor, domain string, in RelayInput) (config.RelayCheck, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return config.RelayCheck{}, err
	}
	if err := needMailWrite(a); err != nil {
		return config.RelayCheck{}, err
	}
	if err := needPerson(a, "testing a relay"); err != nil {
		return config.RelayCheck{}, err
	}
	r, err := s.relayFrom(in, domainRelaySettings(md))
	if err != nil {
		return config.RelayCheck{}, err
	}
	return s.checkRelay(ctx, r)
}

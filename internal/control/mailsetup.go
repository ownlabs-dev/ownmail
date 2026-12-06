package control

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mailsetup"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// Automatic setup of mail programs. Mail programs find their settings by
// themselves:
//
//   - Thunderbird (and others) at https://autoconfig.<domain>/mail/config-v1.1.xml
//     and https://<domain>/.well-known/autoconfig/mail/config-v1.1.xml;
//   - Outlook by POST to https://autodiscover.<domain>/autodiscover/autodiscover.xml;
//   - Apple devices from a profile the owner downloads for a mailbox.
//
// The public answers exist only for active mail domains and say nothing a
// DNS lookup would not (the mail host and the ports); never whether a
// mailbox exists.
//
// Thunderbird and Outlook fetch those names over HTTPS, so the reverse
// proxy in front of OwnMail needs a certificate for each of them and must
// pass them on to it. Mail domains come and go, so the shipped proxy
// configurations get those certificates when a mail program first asks
// (Caddy's on-demand certificates) and ask OwnMail first whether a name is
// one of them (ProxyCertificateAllowed), so nobody can make the proxy
// request certificates for arbitrary names.

// Names below a mail domain that mail programs look up.
const (
	autoconfigLabel   = "autoconfig"
	autodiscoverLabel = "autodiscover"
)

// MailClientSetup is what a mail program needs to set itself up for an
// address of Domain.
type MailClientSetup struct {
	Domain string             `json:"domain"`
	Client MailClientSettings `json:"client"`
}

// clientSettings are the settings for programs of the domain d: its own
// name for mail programs while its certificate is valid, else the mail
// host; calendars and contacts (on the mail host) only when it serves
// them.
func (s *Service) clientSettings(host string, d store.MailDomain) MailClientSettings {
	c := mailsetup.Settings(host)
	if host == s.MailHost() && s.selfServiceProblem() == "" {
		c = c.WithDAV()
	}
	return c.WithServer(s.clientHostInUse(d))
}

// errNoMailSetup is the answer of the public setup for everything that is
// not an active mail domain here.
var errNoMailSetup = coded(NotFound, "mail_setup_none", "no settings for mail programs here")

// MailSetupFor returns the settings for mail programs of an active mail
// domain. It needs no sign-in: mail programs ask before they have a
// password. Everything else (unknown or inactive domains, no mail host)
// answers NotFound alike, and nothing depends on a mailbox.
func (s *Service) MailSetupFor(ctx context.Context, domain string) (MailClientSetup, error) {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	host := s.MailHost()
	if host == "" || d == host || !config.ValidDomain(d) {
		return MailClientSetup{}, errNoMailSetup
	}
	md, err := s.store.MailDomain(ctx, d)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !md.Active) {
		return MailClientSetup{}, errNoMailSetup
	}
	if err != nil {
		return MailClientSetup{}, storeError(err)
	}
	return MailClientSetup{Domain: md.Domain, Client: s.clientSettings(host, md)}, nil
}

// ProxyCertificateAllowed tells the reverse proxy whether it may get a
// certificate for name: autoconfig.<domain> or autodiscover.<domain> of an
// active mail domain. Like MailSetupFor it needs no sign-in and says no
// more than the public setup answers already do. An error is only for
// failures (the proxy then gets no certificate this time).
func (s *Service) ProxyCertificateAllowed(ctx context.Context, name string) (bool, error) {
	n := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	if _, ok, err := s.MTASTSPolicyFor(ctx, n); ok || err != nil {
		return ok, err
	}
	for _, label := range []string{autoconfigLabel, autodiscoverLabel} {
		d, ok := strings.CutPrefix(n, label+".")
		if !ok {
			continue
		}
		_, err := s.MailSetupFor(ctx, d)
		if KindOf(err) == NotFound {
			return false, nil
		}
		return err == nil, err
	}
	return false, nil
}

// MailboxSetup is what a mail program needs for one mailbox.
type MailboxSetup struct {
	Address string             `json:"address"`
	Client  MailClientSettings `json:"client"`
}

// MailboxSetupOf returns the settings for mail programs of a mailbox
// (whoever may see the mailbox; no password, nothing secret).
func (s *Service) MailboxSetupOf(ctx context.Context, a Actor, id string) (MailboxSetup, error) {
	m, err := s.visibleMailbox(ctx, a, id)
	if err != nil {
		return MailboxSetup{}, err
	}
	host, err := s.mailHostOrConflict()
	if err != nil {
		return MailboxSetup{}, err
	}
	md, err := s.store.MailDomain(ctx, m.Domain)
	if err != nil {
		return MailboxSetup{}, storeError(err)
	}
	return MailboxSetup{Address: m.LocalPart + "@" + m.Domain, Client: s.clientSettings(host, md)}, nil
}

// AppleProfileOf is the setup profile for Apple devices of a mailbox
// (whoever may see the mailbox), signed with the mail host's certificate
// when it is one devices trust, so they show it as verified.
func (s *Service) AppleProfileOf(ctx context.Context, a Actor, id string) (address string, profile []byte, err error) {
	set, err := s.MailboxSetupOf(ctx, a, id)
	if err != nil {
		return "", nil, err
	}
	profile, err = mailsetup.SignedProfile(mailsetup.AppleProfile(set.Address, set.Client), s.profileSigner(), s.now())
	if err != nil {
		slog.Warn("setup profile for Apple devices not signed", "err", err)
	}
	return set.Address, profile, nil
}

// profileSigner is the mail host's certificate to sign setup profiles
// with (mailsetup.ProfileSigner), nil when there is none to sign with.
func (s *Service) profileSigner() *tls.Certificate {
	var certs []tls.Certificate
	for _, c := range s.mailCertificates() {
		kp, err := tls.X509KeyPair([]byte(c.CertPEM), []byte(c.KeyPEM))
		if err == nil {
			certs = append(certs, kp)
		}
	}
	return mailsetup.ProfileSigner(certs, s.now())
}

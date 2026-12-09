package control

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/dns"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// E-mail: mail domains with their mailboxes and aliases. The mail service
// gets the whole configuration pushed over its admin socket. An admin of the
// whole server manages every domain; an admin of some domains only those
// (visibleMailDomain, visibleMailbox, visibleAlias), and the others answer
// "not found". Mailbox owners use the mail service's own self-service
// (/account/...) to change their password and app passwords.
//
// The MCP endpoint of a mailbox lives in the mail service and authenticates
// the mailbox itself; no operation here takes a mailbox password from an
// AI program.

// MailService is what OwnMail needs from the mail service's admin socket;
// *config.Client satisfies it.
type MailService interface {
	Load(ctx context.Context, cfg *config.Config) error
	Status(ctx context.Context) (config.Status, error)
	Events(ctx context.Context, after int64) ([]config.Event, error)
	Unblock(ctx context.Context, storageID string) error
	DeleteMailbox(ctx context.Context, storageID string) error
	CheckOutbound(ctx context.Context) (config.OutboundCheck, error)
}

// Limits of e-mail.
const (
	// DefaultQuotaBytes is the quota of a new mailbox.
	DefaultQuotaBytes int64 = 5 << 30
	minQuotaBytes     int64 = 1 << 20
	maxQuotaBytes     int64 = 1 << 40
	maxSendPerHour          = 10_000
	maxSendPerDay           = 100_000

	// mailCheckEvery is how often the background loop looks at the MX
	// record of an inactive domain; mailCheckMin how often a request may.
	mailCheckEvery = 5 * time.Minute
	mailCheckMin   = 5 * time.Second
	// mailTimeout bounds one exchange with the mail service.
	mailTimeout = 30 * time.Second
	// mailStatusTimeout bounds asking for usage while listing mailboxes.
	mailStatusTimeout = 3 * time.Second
	// dkimPurpose binds sealed DKIM keys to their use. Part of the stored
	// format, a name kept from an earlier version so keys sealed there can
	// be taken over as they are: never change it.
	dkimPurpose = "ownpanel dkim key"
)

// mailActor names the mail service in the activity log.
var mailActor = Actor{Name: "mail", Admin: true, Via: ViaSystem}

// ---- permissions ----

// needMailRead: seeing mail domains, mailboxes and aliases.
func needMailRead(a Actor) error { return needAuth(a) }

// needMailWrite: changing them, which only people do.
func needMailWrite(a Actor) error {
	if err := needMailRead(a); err != nil {
		return err
	}
	if a.Via == ViaSystem || a.UserID == "" {
		return coded(Forbidden, "person_only", "e-mail must be managed by a person")
	}
	if a.ReadOnly {
		return errReadOnly
	}
	return nil
}

// visibleMailDomain returns a mail domain the actor may see; others answer
// NotFound like missing ones.
func (s *Service) visibleMailDomain(ctx context.Context, a Actor, domain string) (store.MailDomain, error) {
	if err := needMailRead(a); err != nil {
		return store.MailDomain{}, err
	}
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	notFound := coded(NotFound, "domain_not_enabled", `e-mail is not enabled for "{domain}"`, "domain", d)
	if !a.seesDomain(d) {
		// Answered before the lookup, so nothing tells whether it exists.
		return store.MailDomain{}, notFound
	}
	md, err := s.store.MailDomain(ctx, d)
	if errors.Is(err, store.ErrNotFound) {
		return store.MailDomain{}, notFound
	}
	if err != nil {
		return store.MailDomain{}, storeError(err)
	}
	return md, nil
}

// ---- views ----

// MailDomain is what callers see of a mail domain; never its keys.
type MailDomain struct {
	Domain string `json:"domain"`
	// Active: the MX record pointed to the mail host; only then is mail
	// received for the domain and may its mailboxes send.
	Active      bool       `json:"active"`
	ActivatedAt *time.Time `json:"activated_at"`
	// CheckedAt and Problem tell when the MX record was last looked at
	// while inactive, and why the domain is not active yet.
	CheckedAt *time.Time `json:"checked_at"`
	Problem   string     `json:"problem"`
	Mailboxes int        `json:"mailboxes"`
	Aliases   int        `json:"aliases"`
	// DKIMSelector and DKIMRecord are the public DKIM record to publish
	// at <selector>._domainkey.<domain>.
	DKIMSelector string `json:"dkim_selector"`
	DKIMRecord   string `json:"dkim_record"`
	// MTASTS is the mode of the domain's MTA-STS policy: "testing" or
	// "enforce".
	MTASTS string `json:"mta_sts"`
	// DKIMChange is a new key that waits for its DNS record; null when
	// none does.
	DKIMChange *MailDomainKeyChange `json:"dkim_change"`
	CreatedAt  time.Time            `json:"created_at"`
	// Organisation the domain belongs to; nil when it stands alone.
	Organisation *MailDomainOrganisation `json:"organisation"`
	// MayUseAI: the domain's mailboxes may be used from AI programs (with
	// an app password); an admin may turn it off for the whole domain.
	MayUseAI bool `json:"may_use_ai"`
	// ClientHost is the domain's own name for mail programs; nil when
	// they use the mail host.
	ClientHost *MailDomainClientHost `json:"client_host"`
	// Archive is how the domain keeps a copy of all its mail.
	Archive MailDomainArchive `json:"archive"`
	// AddSignature: the mailbox's signature is added to mail sent from
	// the domain's mailboxes to outside addresses, also from mail programs.
	AddSignature bool `json:"add_signature"`
	// PlusAddressing: mail to "name+tag@" of the domain goes where
	// "name@" goes (on by default; #178).
	PlusAddressing bool `json:"plus_addressing"`
	// Relay is the domain's own relay for outgoing mail (#179); null:
	// the server's relay, or directly. The password is never shown.
	Relay *MailRelay `json:"relay"`
}

func (s *Service) mailDomainView(ctx context.Context, d store.MailDomain) (MailDomain, error) {
	v := MailDomain{
		Domain: d.Domain, Active: d.Active, ActivatedAt: d.ActivatedAt, CheckedAt: d.CheckedAt,
		Problem: d.CheckError, Mailboxes: d.Mailboxes, Aliases: d.Aliases, CreatedAt: d.CreatedAt,
		MayUseAI: !d.NoMCP, ClientHost: s.clientHostView(d), MTASTS: mtaSTSMode(d),
		Archive:        MailDomainArchive{Years: d.ArchiveYears, Hold: d.ArchiveHold},
		AddSignature:   d.AddSignature,
		PlusAddressing: !d.NoPlusAddressing,
		Relay:          relayView(domainRelaySettings(d)),
	}
	if d.Active {
		v.Problem = ""
	}
	keys, err := s.store.DKIMKeys(ctx, d.Domain)
	if err != nil {
		return MailDomain{}, storeError(err)
	}
	for _, k := range keys {
		if k.State == store.DKIMActive {
			v.DKIMSelector, v.DKIMRecord = k.Selector, dkimRecord(k)
		}
	}
	v.DKIMChange = keyChangeView(keys)
	return v, nil
}

// ---- domains ----

// MailDomains lists the mail domains the actor may see, sorted by name.
func (s *Service) MailDomains(ctx context.Context, a Actor) ([]MailDomain, error) {
	if err := needMailRead(a); err != nil {
		return nil, err
	}
	all, err := s.store.MailDomains(ctx)
	if err != nil {
		return nil, storeError(err)
	}
	out := []MailDomain{}
	for _, d := range all {
		if !a.seesDomain(d.Domain) {
			continue
		}
		v, err := s.mailDomainViewFor(ctx, a, d)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// MailDomainOf returns one mail domain.
func (s *Service) MailDomainOf(ctx context.Context, a Actor, domain string) (MailDomain, error) {
	d, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return MailDomain{}, err
	}
	return s.mailDomainViewFor(ctx, a, d)
}

// mailDomainName normalizes a domain for e-mail.
func (s *Service) mailDomainName(domain string) (string, error) {
	d, err := store.NormalizeDomain(domain)
	if err != nil || !config.ValidDomain(d) {
		return "", coded(Invalid, "domain_invalid", `"{domain}" is not a valid domain name; enter one like example.com`, "domain", strings.TrimSpace(domain))
	}
	labels := strings.Split(d, ".")
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", coded(Invalid, "domain_is_ip", "e-mail needs a domain name like example.com, not an IP address")
	}
	if h := s.MailHost(); h != "" && d == h {
		// postmaster@ and abuse@ of the mail host go to the postmaster
		// address; mailboxes there would be confusing.
		return "", coded(Invalid, "domain_is_server_name", "{domain} is the name of the mail server itself and cannot be a mail domain", "domain", d)
	}
	return d, nil
}

// newDKIMKey makes an RSA-2048 key and returns it sealed (PKCS#8 PEM) with
// its public key (base64 DER) for the DNS record.
func (s *Service) newDKIMKey() (store.DKIMKey, error) {
	if s.secrets == nil {
		return store.DKIMKey{}, errorf(Internal, "no secret key configured; DKIM keys cannot be stored")
	}
	k, err := newRSAKey()
	if err != nil {
		return store.DKIMKey{}, newError(Internal, err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return store.DKIMKey{}, newError(Internal, err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		return store.DKIMKey{}, newError(Internal, err)
	}
	priv := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	return store.DKIMKey{
		Selector:   "op" + s.now().UTC().Format("200601"),
		PrivateKey: s.secrets.Seal(priv, dkimPurpose),
		PublicKey:  base64.StdEncoding.EncodeToString(pub),
		State:      store.DKIMActive,
	}, nil
}

// EnableMailDomain turns on e-mail for a domain. The
// domain becomes active (receives mail) once its MX record points to the
// mail host; that is checked right away and then in the background.
func (s *Service) EnableMailDomain(ctx context.Context, a Actor, domain string) (MailDomain, error) {
	if err := needMailWrite(a); err != nil {
		return MailDomain{}, err
	}
	// Which domains an admin of some domains manages is decided by an
	// admin of the whole server, so they neither add nor delete domains.
	if !a.Admin {
		return MailDomain{}, coded(Forbidden, "add_domain_whole_server", "only administrators who manage the whole server can add domains")
	}
	d, err := s.mailDomainName(domain)
	if err != nil {
		return MailDomain{}, err
	}
	key, err := s.newDKIMKey()
	if err != nil {
		return MailDomain{}, err
	}
	md, err := s.store.CreateMailDomain(ctx, d, key, 0)
	if err != nil {
		return MailDomain{}, storeError(err)
	}
	s.record(ctx, a, "mail.domain.enable", d, "DKIM selector "+key.Selector)
	md, err = s.checkMailDomain(ctx, md)
	if err != nil {
		return MailDomain{}, err
	}
	v, err := s.mailDomainView(ctx, md)
	if err != nil {
		return MailDomain{}, err
	}
	if md.Active {
		return v, s.mailSaved(ctx)
	}
	return v, nil
}

// CheckMailDomain looks at the domain's MX record now and activates the
// domain if it points to the mail host.
func (s *Service) CheckMailDomain(ctx context.Context, a Actor, domain string) (MailDomain, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return MailDomain{}, err
	}
	wasActive := md.Active
	// A read-only actor only reads: the domain is shown as it is, never
	// checked and activated by this call.
	if !md.Active && !a.ReadOnly && (md.CheckedAt == nil || s.now().Sub(*md.CheckedAt) >= mailCheckMin || s.now().Before(*md.CheckedAt)) {
		if md, err = s.checkMailDomain(ctx, md); err != nil {
			return MailDomain{}, err
		}
	}
	v, err := s.mailDomainView(ctx, md)
	if err != nil {
		return MailDomain{}, err
	}
	if md.Active && !wasActive {
		return v, s.mailSaved(ctx)
	}
	return v, nil
}

// ActivateMailDomain makes a domain receive mail here without waiting for
// its MX record: for setups the check cannot see (a gateway in front of the
// server, split DNS, tests).
func (s *Service) ActivateMailDomain(ctx context.Context, a Actor, domain string) (MailDomain, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return MailDomain{}, err
	}
	if err := needMailWrite(a); err != nil {
		return MailDomain{}, err
	}
	if !a.administers() {
		return MailDomain{}, coded(Forbidden, "receive_early_whole_server", "only administrators who manage the whole server can turn on receiving before the domain's mail points here")
	}
	if !md.Active {
		now := s.now()
		if err := s.store.RecordMailDomainCheck(ctx, md.Domain, now, true, ""); err != nil {
			return MailDomain{}, storeError(err)
		}
		md.Active, md.ActivatedAt, md.CheckedAt, md.CheckError = true, &now, &now, ""
		s.record(ctx, a, "mail.domain.activate-manually", md.Domain, "")
	}
	v, err := s.mailDomainView(ctx, md)
	if err != nil {
		return MailDomain{}, err
	}
	return v, s.mailSaved(ctx)
}

// DeleteMailDomain removes e-mail for a domain with all its mailboxes and
// aliases; the mail service deletes the stored mail. confirm must repeat
// the domain.
func (s *Service) DeleteMailDomain(ctx context.Context, a Actor, domain, confirm string) error {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return err
	}
	if err := needMailWrite(a); err != nil {
		return err
	}
	if !a.Admin {
		return coded(Forbidden, "delete_domain_whole_server", "only administrators who manage the whole server can delete domains")
	}
	if strings.ToLower(strings.TrimSpace(confirm)) != md.Domain {
		return coded(Invalid, "delete_domain_confirm", "to delete e-mail for {domain} with all its mailboxes and stored mail, repeat the domain name exactly", "domain", md.Domain)
	}
	if _, err := s.store.DeleteMailDomain(ctx, md.Domain); err != nil {
		return storeError(err)
	}
	s.forgetDeliverability(ctx, md.Domain)
	s.record(ctx, a, "mail.domain.delete", md.Domain, fmt.Sprintf("%d mailboxes, %d aliases", md.Mailboxes, md.Aliases))
	return s.mailSaved(ctx)
}

// ---- activation ----

// checkMailDomain looks up an inactive domain's MX record at its
// authoritative nameservers and records the outcome. A domain whose MX
// points to the mail host becomes active.
func (s *Service) checkMailDomain(ctx context.Context, md store.MailDomain) (store.MailDomain, error) {
	if md.Active {
		return md, nil
	}
	active, problem := s.mxPointsHere(ctx, md.Domain)
	if ctx.Err() != nil {
		return md, newError(Internal, ctx.Err())
	}
	now := s.now()
	if err := s.store.RecordMailDomainCheck(context.WithoutCancel(ctx), md.Domain, now, active, problem); err != nil {
		return md, storeError(err)
	}
	md.CheckedAt, md.CheckError = &now, problem
	if active {
		md.Active, md.ActivatedAt, md.CheckError = true, &now, ""
		s.record(ctx, System, "mail.domain.activate", md.Domain, "MX points to "+s.MailHost())
	}
	return md, nil
}

// mxPointsHere tells whether a domain's MX record names the mail host, and
// if not, why.
func (s *Service) mxPointsHere(ctx context.Context, domain string) (bool, string) {
	host := s.MailHost()
	if host == "" {
		return false, "The name of the mail server is not set yet; set it in the settings."
	}
	lctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	mx, err := s.mx.LookupMX(lctx, domain)
	var de *net.DNSError
	switch {
	case errors.As(err, &de) && de.IsNotFound:
		return false, fmt.Sprintf("Mail for the domain does not come here yet. Add the MX record from the list of DNS records at your DNS provider; it points to %s.", host)
	case err != nil:
		return false, "It could not be looked up where mail for the domain goes; it is tried again in a few minutes."
	}
	var found []string
	for _, m := range mx {
		h := strings.ToLower(strings.TrimSuffix(m.Host, "."))
		if h == host {
			return true, ""
		}
		if h == "" {
			return false, "The domain says it receives no e-mail at all. At your DNS provider, replace that MX record with one that points to " + host + "."
		}
		found = append(found, h)
	}
	return false, fmt.Sprintf("Mail for the domain goes to %s, not to %s. At your DNS provider, change the MX record to the value from the list of DNS records.", strings.Join(found, ", "), host)
}

// activateMailDomains checks the inactive domains that were not looked at
// for mailCheckEvery and reports whether one became active.
func (s *Service) activateMailDomains(ctx context.Context) bool {
	all, err := s.store.MailDomains(ctx)
	if err != nil {
		slog.Error("listing mail domains failed", "err", err)
		return false
	}
	activated := false
	now := s.now()
	for _, d := range all {
		if d.Active || (d.CheckedAt != nil && now.Sub(*d.CheckedAt) < mailCheckEvery && !now.Before(*d.CheckedAt)) {
			continue
		}
		if ctx.Err() != nil {
			return activated
		}
		md, err := s.checkMailDomain(ctx, d)
		if err != nil {
			slog.Warn("checking a mail domain failed", "domain", d.Domain, "err", err)
			continue
		}
		activated = activated || md.Active
	}
	return activated
}

// noMX answers every MX lookup with a failure; used when only an address
// resolver was configured (tests), so nothing goes to the network.
type noMX struct{}

func (noMX) LookupMX(context.Context, string) ([]*net.MX, error) {
	return nil, errors.New("no MX resolver configured")
}

var (
	_ dns.MXResolver = noMX{}
	_ MailService    = (*config.Client)(nil)
)

// newRSAKey makes a DKIM key; tests replace it to save time.
var newRSAKey = func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, 2048) }

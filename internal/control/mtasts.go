package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/store"
)

// MTA-STS (RFC 8461, #17): a domain tells sending servers that its mail
// goes only to the mail host, over TLS with a valid certificate. OwnMail
// serves the policy at https://mta-sts.<domain>/.well-known/mta-sts.txt
// (the reverse proxy passes the name on and gets its certificate, as for
// autoconfig) and lists the records: mta-sts.<domain> pointing here and
// _mta-sts.<domain> with the policy's id, which changes whenever the policy
// does. A domain starts in mode "testing" (senders report, but deliver
// anyway); "enforce" makes them refuse delivery that is not encrypted.

const (
	mtaSTSLabel = "mta-sts"
	// MTASTSPath is where senders fetch a domain's policy.
	MTASTSPath = "/.well-known/mta-sts.txt"
	// mtaSTSMaxAge is how long senders may keep the policy, in seconds (a
	// week, as RFC 8461 suggests for a policy in use).
	mtaSTSMaxAge = 604800
)

// MTASTS modes as the API names them.
const (
	MTASTSTesting = store.MTASTSTesting
	MTASTSEnforce = store.MTASTSEnforce
)

// mtaSTSMode is the domain's mode ("" is testing).
func mtaSTSMode(d store.MailDomain) string {
	if d.MTASTSMode == MTASTSEnforce {
		return MTASTSEnforce
	}
	return MTASTSTesting
}

// mtaSTSPolicy is the policy text of a domain whose mail goes to the MX
// hosts hosts: the mail host, and the incoming relays' (#180).
func mtaSTSPolicy(d store.MailDomain, hosts []string) string {
	var b strings.Builder
	b.WriteString("version: STSv1\r\nmode: " + mtaSTSMode(d) + "\r\n")
	for _, h := range hosts {
		b.WriteString("mx: " + h + "\r\n")
	}
	b.WriteString("max_age: " + strconv.Itoa(mtaSTSMaxAge) + "\r\n")
	return b.String()
}

// mtaSTSID names a policy: it changes whenever the policy does, so senders
// fetch it again (1 to 32 letters and digits).
func mtaSTSID(policy string) string {
	sum := sha256.Sum256([]byte(policy))
	return hex.EncodeToString(sum[:])[:20]
}

// mtaSTSRecord is the TXT value at _mta-sts.<domain>.
func mtaSTSRecord(d store.MailDomain, hosts []string) string {
	return "v=STSv1; id=" + mtaSTSID(mtaSTSPolicy(d, hosts))
}

// MTASTSPolicyFor is the policy to serve for a request to name
// (mta-sts.<domain>); ok is false when name is not that of an active mail
// domain. Nothing secret: anyone may fetch it.
func (s *Service) MTASTSPolicyFor(ctx context.Context, name string) (policy string, ok bool, err error) {
	n := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	domain, found := strings.CutPrefix(n, mtaSTSLabel+".")
	if !found {
		return "", false, nil
	}
	host := s.MailHost()
	if host == "" {
		return "", false, nil
	}
	d, err := s.store.MailDomain(ctx, domain)
	if errors.Is(err, store.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, storeError(err)
	}
	if !d.Active {
		return "", false, nil
	}
	return mtaSTSPolicy(d, s.mxHosts(host)), true, nil
}

// SetMailDomainMTASTS sets the mode of the domain's MTA-STS policy and
// returns the domain. "enforce" needs a certificate other servers trust:
// with the server's own certificate (-tls internal) senders that follow the
// policy would refuse every delivery.
func (s *Service) SetMailDomainMTASTS(ctx context.Context, a Actor, domain, mode string) (MailDomain, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return MailDomain{}, err
	}
	if err := needMailWrite(a); err != nil {
		return MailDomain{}, err
	}
	switch mode {
	case MTASTSTesting, MTASTSEnforce:
	default:
		return MailDomain{}, errorf(Invalid, "the mode is %q or %q", MTASTSTesting, MTASTSEnforce)
	}
	if mode == MTASTSEnforce && s.opts.TLSMode == TLSInternal {
		return MailDomain{}, coded(Conflict, "mta_sts_own_certificate", "the mail server has only its own certificate, which other servers do not trust; if they had to deliver encrypted, they would refuse to deliver any mail")
	}
	if mode != mtaSTSMode(md) {
		if err := s.store.SetMailDomainMTASTSMode(ctx, md.Domain, mode); err != nil {
			return MailDomain{}, storeError(err)
		}
		s.record(ctx, a, "mail.domain.mta-sts", md.Domain, mode)
	}
	return s.MailDomainOf(ctx, a, md.Domain)
}

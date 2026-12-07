package control

import "context"

// SetMailDomainAddSignature sets whether the mail service adds the
// signature each mailbox keeps in its own area to the mail its person
// sends to outside addresses (#163). Mail programs that send over SMTP keep
// their own signature; this reaches them all. A message that holds the
// signature already is left as it is.
func (s *Service) SetMailDomainAddSignature(ctx context.Context, a Actor, domain string, on bool) (MailDomain, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return MailDomain{}, err
	}
	if err := needMailWrite(a); err != nil {
		return MailDomain{}, err
	}
	if md.AddSignature == on {
		return s.mailDomainViewFor(ctx, a, md)
	}
	if err := s.store.SetMailDomainAddSignature(ctx, md.Domain, on); err != nil {
		return MailDomain{}, storeError(err)
	}
	detail := "off"
	if on {
		detail = "on"
	}
	s.record(ctx, a, "mail.domain.signature", md.Domain, detail)
	md.AddSignature = on
	v, err := s.mailDomainViewFor(ctx, a, md)
	if err != nil {
		return MailDomain{}, err
	}
	return v, s.mailChanged(ctx, md.Domain)
}

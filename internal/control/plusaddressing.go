package control

import "context"

// SetMailDomainPlusAddressing sets whether mail to "name+tag@" of a domain
// goes where "name@" goes when the whole address is neither a mailbox nor
// a forwarding address (#178). On by default; turned off, such mail is
// refused unless the domain takes all mail (catch-all).
func (s *Service) SetMailDomainPlusAddressing(ctx context.Context, a Actor, domain string, on bool) (MailDomain, error) {
	md, err := s.visibleMailDomain(ctx, a, domain)
	if err != nil {
		return MailDomain{}, err
	}
	if err := needMailWrite(a); err != nil {
		return MailDomain{}, err
	}
	if md.NoPlusAddressing == !on {
		return s.mailDomainViewFor(ctx, a, md)
	}
	if err := s.store.SetMailDomainNoPlusAddressing(ctx, md.Domain, !on); err != nil {
		return MailDomain{}, storeError(err)
	}
	detail := "off"
	if on {
		detail = "on"
	}
	s.record(ctx, a, "mail.domain.plus-addressing", md.Domain, detail)
	md.NoPlusAddressing = !on
	v, err := s.mailDomainViewFor(ctx, a, md)
	if err != nil {
		return MailDomain{}, err
	}
	return v, s.mailChanged(ctx, md.Domain)
}

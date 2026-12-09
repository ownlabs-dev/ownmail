package control

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/dns"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// Mail health: what an admin needs to know before mail from this server is
// accepted elsewhere.
// Every check answers within healthTimeout; a lookup that fails is
// "unknown", never an error of the whole request.

// Health check ids.
const (
	HealthService      = "service"
	HealthMailHostDNS  = "mail_host_dns"
	HealthMailHostSPF  = "mail_host_spf"
	HealthPTR          = "ptr"
	HealthOutboundPort = "outbound_port"
	HealthCertificate  = "certificate"
	HealthListeners    = "listeners"
	HealthPostmaster   = "postmaster"
	HealthBlocklists   = "blocklists"
	HealthListed       = "listed"
	HealthSelfService  = "self_service"
	HealthInbound      = "inbound"
)

// Health check states.
const (
	HealthOK      = "ok"
	HealthWarning = "warning"
	HealthError   = "error"
	HealthUnknown = "unknown"
)

const (
	// healthTimeout bounds the whole health request.
	healthTimeout = 10 * time.Second
	// outboundCacheTTL is how long the outbound port check is reused, so
	// the page cannot make the mail service connect out on every request;
	// a failed attempt to ask the service is reused for outboundErrorTTL.
	outboundCacheTTL = 10 * time.Minute
	outboundErrorTTL = time.Minute
	// certWarnBefore: a certificate expiring sooner is a warning.
	certWarnBefore = 14 * 24 * time.Hour
)

// MailHealthCheck is one check of MailHealth.
type MailHealthCheck struct {
	ID       string   `json:"id"`
	State    string   `json:"state"`
	Found    []string `json:"found"`
	Expected []string `json:"expected"`
	Detail   string   `json:"detail"`
	// DetailWords is Detail as codes with values, for the web to word it.
	DetailWords []Words `json:"detail_words,omitempty"`
	// Cause names a known reason for the state, for a plainer sentence:
	// "cloudflare_proxy" when the mail server name goes through Cloudflare's
	// proxy (it passes only web pages, not mail).
	Cause string `json:"cause,omitempty"`
	// CanApply is always false: OwnMail never changes DNS records (kept so
	// the answer keeps its shape).
	CanApply bool `json:"can_apply"`
}

// MailHealth lists the checks in a fixed order.
type MailHealth struct {
	MailHost string            `json:"mail_host"`
	Checks   []MailHealthCheck `json:"checks"`
}

// mailHealthState caches the outbound check; the zero value is ready.
type mailHealthState struct {
	mu       sync.Mutex
	outbound *config.OutboundCheck
	err      error
	at       time.Time
	// running is held while the mail service is being asked.
	running sync.Mutex
}

func (h *mailHealthState) cached(now time.Time) (*config.OutboundCheck, error, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ttl := outboundCacheTTL
	if h.err != nil {
		ttl = outboundErrorTTL
	}
	if (h.outbound == nil && h.err == nil) || now.Sub(h.at) >= ttl || now.Before(h.at) {
		return nil, nil, false
	}
	return h.outbound, h.err, true
}

func (h *mailHealthState) put(r *config.OutboundCheck, err error, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.outbound, h.err, h.at = r, err, now
}

func check(id, state string, detail text) MailHealthCheck {
	return MailHealthCheck{ID: id, State: state, Found: []string{}, Expected: []string{}, Detail: detail.en, DetailWords: detail.words}
}

// MailHealth runs the deliverability checks.
func (s *Service) MailHealth(ctx context.Context, a Actor) (MailHealth, error) {
	if err := needAdminRead(a); err != nil {
		return MailHealth{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	host := s.MailHost()
	ids := []string{HealthService, HealthMailHostDNS, HealthMailHostSPF, HealthPTR, HealthOutboundPort, HealthCertificate, HealthListeners, HealthPostmaster, HealthBlocklists, HealthListed, HealthSelfService, HealthInbound}
	out := MailHealth{MailHost: host, Checks: make([]MailHealthCheck, len(ids))}

	// The status of the mail service feeds three checks; ask once.
	var st *config.Status
	var stErr error
	if s.mail != nil {
		sctx, scancel := context.WithTimeout(ctx, mailStatusTimeout)
		v, err := s.mail.Status(sctx)
		scancel()
		if err == nil {
			st = &v
		}
		stErr = err
	}

	var wg sync.WaitGroup
	run := func(i int, fn func() MailHealthCheck) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := fn()
			c.ID = ids[i]
			if c.Found == nil {
				c.Found = []string{}
			}
			if c.Expected == nil {
				c.Expected = []string{}
			}
			out.Checks[i] = c
		}()
	}
	run(0, func() MailHealthCheck { return s.healthService(ctx, st, stErr) })
	run(1, func() MailHealthCheck { return s.healthMailHostDNS(ctx, host) })
	run(2, func() MailHealthCheck { return s.healthMailHostSPF(ctx, host) })
	run(3, func() MailHealthCheck { return s.healthPTR(ctx, host) })
	run(4, func() MailHealthCheck { return s.healthOutbound(ctx) })
	run(5, func() MailHealthCheck { return s.healthCertificate(st) })
	run(6, func() MailHealthCheck { return s.healthListeners(st) })
	run(7, func() MailHealthCheck { return s.healthPostmaster(ctx) })
	run(8, func() MailHealthCheck { return s.healthBlocklists(s.store.Settings(ctx)) })
	run(9, func() MailHealthCheck { return s.healthListed(ctx) })
	run(10, func() MailHealthCheck { return s.healthSelfService(host, st) })
	run(11, func() MailHealthCheck { return s.healthInbound(st) })
	wg.Wait()
	return out, nil
}

// MailReadiness runs only the checks that need the hosting provider
// (reverse name and outgoing port 25) for a mail server name that may not
// be saved yet, so the first-run setup can show them while the name is
// being chosen. An empty host means the saved one. The name is not stored.
func (s *Service) MailReadiness(ctx context.Context, a Actor, host string) (MailHealth, error) {
	if err := needAdminRead(a); err != nil {
		return MailHealth{}, err
	}
	if strings.TrimSpace(host) == "" {
		host = s.MailHost()
	} else {
		if _, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(host), "[]")); err == nil {
			return MailHealth{}, coded(Invalid, "server_name_ip", "the mail server needs a name like mail.example.com, not an IP address")
		}
		d, err := store.NormalizeDomain(host)
		if err != nil || !strings.Contains(d, ".") {
			return MailHealth{}, coded(Invalid, "server_name_invalid", `"{name}" is not a valid name; enter one like mail.example.com`, "name", strings.TrimSpace(host))
		}
		host = d
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	out := MailHealth{MailHost: host, Checks: make([]MailHealthCheck, 2)}
	var wg sync.WaitGroup
	for i, fn := range []func() MailHealthCheck{
		func() MailHealthCheck { c := s.healthPTR(ctx, host); c.ID = HealthPTR; return c },
		func() MailHealthCheck { c := s.healthOutbound(ctx); c.ID = HealthOutboundPort; return c },
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := fn()
			if c.Found == nil {
				c.Found = []string{}
			}
			if c.Expected == nil {
				c.Expected = []string{}
			}
			out.Checks[i] = c
		}()
	}
	wg.Wait()
	return out, nil
}

var noService = say("service_down", "The mail service is not running.")

// healthSelfService: mailbox users sign in to their own account (and
// calendars and contacts) at the mail host, served by the mail service's
// web handler.
func (s *Service) healthSelfService(host string, st *config.Status) MailHealthCheck {
	if s.mail == nil {
		return check("", HealthUnknown, noService)
	}
	if s.selfServiceProblem() == selfServiceNoHost {
		return check("", HealthUnknown, say("host_unset", "The name of the mail server is not set yet."))
	}
	if len(s.mailCertificates()) == 0 {
		return check("", HealthWarning, say("self_service_no_certificate", "Mail programs, calendars and contacts can connect to {host} securely once the mail server has a certificate.", "host", host))
	}
	return check("", HealthOK, say("self_service_ok", "Mail programs, calendars and contacts of mailbox users connect to {host}.", "host", host))
}

func (s *Service) healthService(ctx context.Context, st *config.Status, stErr error) MailHealthCheck {
	switch {
	case s.mail == nil:
		return check("", HealthError, noService)
	case st == nil:
		c := check("", HealthError, say("service_unreachable", "The mail service could not be reached. Check that it is running on the server."))
		if errors.Is(stErr, context.DeadlineExceeded) {
			c.setDetail(say("service_timeout", "The mail service did not answer in time."))
		}
		return c
	case !s.mailCertsLoaded():
		return check("", HealthWarning, say("service_loading_certificate", "The mail service runs, but the mail server's certificate is still being loaded; the settings are sent once it is."))
	}
	cfg, err := s.buildMailConfig(ctx)
	if err != nil {
		return check("", HealthUnknown, say("service_config_failed", "The mail service runs, but the settings to send it could not be put together."))
	}
	if cfg.Hash() != st.ConfigHash {
		return check("", HealthWarning, say("service_catching_up", "The mail service runs, but not with the current settings yet; they are sent again shortly."))
	}
	return check("", HealthOK, say("service_ok", "The mail service runs with the current settings."))
}

func (s *Service) healthMailHostDNS(ctx context.Context, host string) MailHealthCheck {
	if host == "" {
		return check("", HealthError, say("host_unset_settings", "The name of the mail server is not set yet; set it in the settings."))
	}
	ips := s.effectiveServerIPs()
	c := check("", HealthUnknown, text{})
	c.Expected = ipStrings(ips)
	lctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	// Without the server's addresses every address found is foreign; that
	// is enough to see Cloudflare's proxy.
	r := dns.CheckDomain(lctx, s.resolver, host, ips)
	if r.State == dns.PointsElsewhere && dns.AnyCloudflareProxy(r.Found) {
		c.Found, c.State, c.Cause = r.Found, HealthError, "cloudflare_proxy"
		c.setDetail(say("host_cloudflare", "{host} goes through Cloudflare's proxy, which passes only web pages, not mail. At Cloudflare, set its A and AAAA records to \"DNS only\" (grey cloud).", "host", host))
		return c
	}
	if len(ips) == 0 {
		c.setDetail(say("check_host_addresses_unset", "The server's public addresses are not set, so it cannot be checked where {host} points. Enter them in the settings.", "host", host))
		return c
	}
	c.Found = r.Found
	switch r.State {
	case dns.PointsHere:
		c.State = HealthOK
		c.setDetail(say("host_ok", "{host} points to this server.", "host", host))
	case dns.PointsElsewhere:
		c.State = HealthError
		c.setDetail(say("host_elsewhere", "{host} points to {addresses}, not (only) to this server. Change its A/AAAA records to the server's addresses.", "host", host, "addresses", strings.Join(r.Found, ", ")))
	case dns.NoRecord:
		c.State = HealthError
		c.setDetail(say("host_no_address", "{host} has no A or AAAA record yet. Create them with the server's addresses.", "host", host))
	default:
		c.setDetail(say("check_host_lookup_failed", "The address of {host} could not be looked up; try again in a moment.", "host", host))
	}
	return c
}

// healthMailHostSPF checks the SPF record of the mail host: bounces (whose
// SPF check uses the HELO name, the mail host) and mail forwarded with an
// SRS address of the mail host are sent under its name.
func (s *Service) healthMailHostSPF(ctx context.Context, host string) MailHealthCheck {
	if host == "" {
		return check("", HealthUnknown, say("host_unset", "The name of the mail server is not set yet."))
	}
	lctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	found, err := s.lookupRecord(lctx, hostSPFSpec, host)
	c := check("", HealthUnknown, text{})
	if err != nil {
		c.setDetail(say("check_host_spf_lookup_failed", "It could not be looked up which servers may send under the name {host}; try again in a moment.", "host", host))
		return c
	}
	j := judge(hostSPFSpec, host, found)
	c.Found = keptValues(hostSPFSpec, found)
	switch j.status {
	case RecordOK:
		c.State = HealthOK
		c.setDetail(say("host_spf_ok", "Receivers can tell that mail from this server under the name {host} is genuine.", "host", host))
		return c
	case RecordConflict:
		// Left to a person; there is no value to suggest.
		c.State = HealthWarning
		c.setDetail(j.note)
		return c
	}
	c.Expected = []string{j.want}
	c.State = HealthWarning
	c.setDetail(say("check_host_spf_missing", "Bounces and forwarded mail are sent under the name {host}, but receivers cannot tell yet that this server may do so and may treat them as spam. Add the record from the list of DNS records of any domain at your DNS provider ({record}).", "host", host, "record", j.want))
	return c
}

func (s *Service) addrResolver() dns.AddrResolver {
	if r, ok := s.resolver.(dns.AddrResolver); ok {
		return r
	}
	return nil
}

func (s *Service) healthPTR(ctx context.Context, host string) MailHealthCheck {
	ips := s.effectiveServerIPs()
	c := check("", HealthUnknown, text{})
	switch {
	case host == "":
		c.setDetail(say("host_unset", "The name of the mail server is not set yet."))
		return c
	case len(ips) == 0:
		c.setDetail(say("addresses_unset", "The server's public addresses are not set; enter them in the settings."))
		return c
	}
	r := s.addrResolver()
	if r == nil {
		c.setDetail(say("ptr_impossible", "Reverse lookups are not possible here."))
		return c
	}
	p := checkPTR(ctx, r, host, ips)
	c.Found, c.Expected = p.found, p.expected
	bad4, bad6, unknown := p.bad4, p.bad6, p.unknown
	switch {
	case len(bad4) > 0:
		c.State = HealthError
		c.setDetail(say("ptr_wrong", "The name that the address {addresses} answers with is not {host}; many receivers refuse mail from such an address. Ask your hosting provider to set it (reverse DNS).", "addresses", strings.Join(bad4, ", "), "host", host))
	case len(bad6) > 0:
		c.State = HealthWarning
		c.setDetail(say("ptr_wrong_ipv6", "The name that the address {addresses} answers with is not {host}, so mail is sent over IPv4 only. Ask your hosting provider to set it (reverse DNS) to send over IPv6 too.", "addresses", strings.Join(bad6, ", "), "host", host))
	case len(unknown) > 0:
		c.setDetail(say("ptr_lookup_failed", "The reverse name of {addresses} could not be looked up; try again in a moment.", "addresses", strings.Join(unknown, ", ")))
	default:
		c.State = HealthOK
		c.setDetail(say("ptr_ok", "Every server address has {host} as its reverse name.", "host", host))
	}
	if len(bad4) > 0 && len(bad6) > 0 {
		c.setDetail(c.detail().also(say("ptr_wrong_also_ipv6", "The same goes for {addresses} (IPv6).", "addresses", strings.Join(bad6, ", "))))
	}
	return c
}

// ptrCheck is what the reverse lookups of the server's addresses found:
// the IPv4 and IPv6 addresses whose reverse name is not the mail host, and
// those whose lookup failed.
type ptrCheck struct {
	bad4, bad6, unknown []string
	found, expected     []string
}

// checkPTR looks up the reverse names of ips (within lookupTimeout).
func checkPTR(ctx context.Context, r dns.AddrResolver, host string, ips []netip.Addr) ptrCheck {
	type result struct {
		names []string
		err   error
	}
	res := make([]result, len(ips))
	lctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for i, ip := range ips {
		wg.Add(1)
		go func() {
			defer wg.Done()
			names, err := r.LookupAddr(lctx, ip.Unmap().String())
			res[i] = result{names, err}
		}()
	}
	wg.Wait()
	var p ptrCheck
	for i, ip := range ips {
		ip = ip.Unmap()
		p.expected = append(p.expected, ip.String()+" → "+host)
		var names []string
		for _, n := range res[i].names {
			names = append(names, strings.ToLower(strings.TrimSuffix(n, ".")))
		}
		err := res[i].err
		var de *net.DNSError
		if err != nil && !(errors.As(err, &de) && de.IsNotFound) {
			p.unknown = append(p.unknown, ip.String())
			p.found = append(p.found, ip.String()+" → (lookup failed)")
			continue
		}
		if len(names) == 0 {
			p.found = append(p.found, ip.String()+" → (none)")
		} else {
			p.found = append(p.found, ip.String()+" → "+strings.Join(names, ", "))
		}
		if slices.Contains(names, host) {
			continue
		}
		if ip.Is4() {
			p.bad4 = append(p.bad4, ip.String())
		} else {
			p.bad6 = append(p.bad6, ip.String())
		}
	}
	return p
}

// outbound returns the outbound port check, from the cache if it is fresh.
// A new check runs in the background with its own timeout, so a slow mail
// service fills the cache even after the request gave up; only one runs at
// a time.
func (s *Service) outbound(ctx context.Context) (*config.OutboundCheck, error, bool) {
	if r, err, ok := s.mailHealth.cached(s.now()); ok {
		return r, err, true
	}
	if !s.mailHealth.running.TryLock() {
		return nil, nil, false
	}
	if r, err, ok := s.mailHealth.cached(s.now()); ok { // filled meanwhile
		s.mailHealth.running.Unlock()
		return r, err, true
	}
	done := make(chan struct{})
	go func() {
		defer s.mailHealth.running.Unlock()
		defer close(done)
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mailTimeout)
		defer cancel()
		r, err := s.mail.CheckOutbound(cctx)
		if err != nil {
			s.mailHealth.put(nil, err, s.now())
			return
		}
		s.mailHealth.put(&r, nil, s.now())
	}()
	select {
	case <-done:
		return s.mailHealth.cached(s.now())
	case <-ctx.Done():
		return nil, nil, false
	}
}

func (s *Service) healthOutbound(ctx context.Context) MailHealthCheck {
	if s.mail == nil {
		return check("", HealthUnknown, noService)
	}
	if r := s.state().relay; r != nil {
		// Port 25 is not used: mail goes through the relay.
		c := check("", HealthOK, say("outbound_relay", "Mail to other servers goes through the relay {relay}, so outgoing port 25 is not needed. Settings can test the connection to it; add the relay's servers to the SPF record of each domain as its provider describes.", "relay", fmt.Sprintf("%s:%d", r.Host, r.Port)))
		c.Found = []string{fmt.Sprintf("%s:%d", r.Host, r.Port)}
		return c
	}
	r, err, ok := s.outbound(ctx)
	switch {
	case !ok:
		return check("", HealthUnknown, say("outbound_checking", "Outgoing port 25 is being checked; look again in a moment."))
	case err != nil:
		return check("", HealthUnknown, say("outbound_ask_failed", "The mail service could not be asked to try outgoing port 25."))
	}
	c := check("", HealthOK, text{})
	if r.Target != "" {
		c.Found = []string{r.Target}
	}
	if r.OK {
		c.setDetail(say("outbound_ok", "Connections to port 25 of other mail servers work."))
		return c
	}
	c.State = HealthError
	if e := strings.TrimSpace(r.Error); e != "" {
		c.setDetail(say("outbound_blocked_error", "Connections to port 25 of other mail servers do not get through, so mail cannot be delivered. Many hosting providers block the port for new accounts; ask yours to unblock it. ({error})", "error", e))
	} else {
		c.setDetail(say("outbound_blocked", "Connections to port 25 of other mail servers do not get through, so mail cannot be delivered. Many hosting providers block the port for new accounts; ask yours to unblock it."))
	}
	return c
}

func (s *Service) healthCertificate(st *config.Status) MailHealthCheck {
	switch {
	case s.mail == nil:
		return check("", HealthUnknown, noService)
	case st == nil:
		return check("", HealthUnknown, say("certificate_ask_failed", "The mail service could not be asked about its certificate."))
	case st.CertificateExpires.IsZero():
		return check("", HealthError, say("certificate_none", "The mail service has no certificate, so mail programs cannot connect securely. It is requested automatically once the mail server's name points here."))
	}
	exp := st.CertificateExpires
	c := check("", HealthOK, text{})
	c.Found = []string{exp.UTC().Format(time.RFC3339)}
	left := exp.Sub(s.now())
	switch {
	case left <= 0:
		c.State = HealthError
		c.setDetail(say("certificate_expired", "The mail server's certificate has expired."))
	case left < certWarnBefore:
		c.State = HealthWarning
		c.setDetail(say("certificate_expiring", "The mail server's certificate expires in {days} days and has not been renewed yet.", "days", strconv.Itoa(int(left.Hours()/24))))
	default:
		c.setDetail(say("certificate_ok", "The mail server's certificate is valid until {date}.", "date", exp.UTC().Format(time.DateOnly)))
	}
	switch s.MailCertSource() {
	case certSourceFiles:
		c.setDetail(c.detail().also(say("certificate_from_files", "It comes from the certificate files.")))
	case certSourceACME:
		c.setDetail(c.detail().also(say("certificate_files_unusable", "The certificate files are missing or not usable, so it was requested from the certificate authority.")))
	}
	return c
}

// healthInbound says how mail from other servers arrives: directly on
// port 25, or through the incoming relays (#180), naming them (Found) and
// the port they hand mail on to, like the relay for outgoing mail does.
func (s *Service) healthInbound(st *config.Status) MailHealthCheck {
	relays := s.state().incomingRelays
	if len(relays) == 0 {
		return check("", HealthOK, say("inbound_direct", "Mail from other servers arrives directly on port 25, which must be reachable from the internet. Where it is blocked, another server can receive the mail and hand it on (Settings, receiving through a relay)."))
	}
	c := check("", HealthOK, text{})
	for _, r := range relays {
		c.Found = append(c.Found, r.Name)
	}
	names := strings.Join(c.Found, ", ")
	port := ""
	if st != nil {
		for _, l := range st.Listeners {
			if l.Name == "smtp-relay" && l.Listening {
				port = l.Address
			}
		}
	}
	if port != "" {
		c.setDetail(say("inbound_relay_port", "Mail from other servers arrives through {relays} and is handed on to {address}; incoming port 25 does not need to be reachable for that. Only the addresses set for the relays may hand on mail there.", "relays", names, "address", port))
	} else {
		c.setDetail(say("inbound_relay", "Mail from other servers arrives through {relays} and is handed on to port 25 of this server. If that port is blocked, start OwnMail with a port for relays (see the documentation).", "relays", names))
	}
	return c
}

func (s *Service) healthListeners(st *config.Status) MailHealthCheck {
	switch {
	case s.mail == nil:
		return check("", HealthUnknown, noService)
	case st == nil:
		return check("", HealthUnknown, say("listeners_ask_failed", "The mail service could not be asked about its ports."))
	case len(st.Listeners) == 0:
		return check("", HealthWarning, say("listeners_none", "The mail service does not listen on any port yet."))
	}
	c := check("", HealthOK, say("listeners_ok", "Every port of the mail service is listening."))
	var bad []string
	for _, l := range st.Listeners {
		label := l.Name + " " + l.Address
		switch {
		case l.Error == config.ListenerDisabled:
			// Turned off on purpose (the port for relays is, unless chosen).
			continue
		case l.Error != "":
			c.Found = append(c.Found, label+": "+l.Error)
			bad = append(bad, fmt.Sprintf("%s (%s): %s", l.Name, l.Address, l.Error))
		case !l.Listening:
			c.Found = append(c.Found, label+": not listening")
			bad = append(bad, fmt.Sprintf("%s (%s) is not listening", l.Name, l.Address))
		default:
			c.Found = append(c.Found, label+": listening")
		}
	}
	if len(bad) > 0 {
		c.State = HealthError
		c.setDetail(say("listeners_broken", "Some ports of the mail service do not work: {ports}. Another program may be using the port.", "ports", strings.Join(bad, "; ")))
	}
	return c
}

// healthPostmasterAddress tells where the postmaster address leads, the
// way the mail service resolves it: a mailbox here, forwarded outside, or
// nowhere (an address in a mail domain here that does not exist).
func (s *Service) healthPostmasterAddress(ctx context.Context, pm string) MailHealthCheck {
	cfg, err := s.buildMailConfig(ctx)
	if err != nil {
		return check("", HealthUnknown, say("domains_unreadable", "The mail domains could not be read."))
	}
	if cfg.Hostname == "" {
		return check("", HealthOK, say("postmaster_sent", "Mail to postmaster@ and abuse@ that has no mailbox to go to is sent to {address}.", "address", pm))
	}
	_, out := directory.New(cfg).Resolve("postmaster@" + cfg.Hostname)
	switch out {
	case directory.Deliver:
		return check("", HealthOK, say("postmaster_delivered", "Mail to postmaster@ and abuse@ that has no mailbox to go to is delivered to {address}.", "address", pm))
	case directory.ForwardOnly:
		return check("", HealthOK, say("postmaster_forwarded", "Mail to postmaster@ and abuse@ that has no mailbox to go to is forwarded to {address}.", "address", pm))
	}
	c := check("", HealthWarning, say("postmaster_missing", "The postmaster address {address} does not exist on this server, so mail to postmaster@ and abuse@ that has no mailbox to go to is refused for now. Create it, or set another postmaster address in the settings.", "address", pm))
	c.Found = []string{pm}
	return c
}

func (s *Service) healthPostmaster(ctx context.Context) MailHealthCheck {
	if pm := s.state().postmasterAddress; pm != "" {
		return s.healthPostmasterAddress(ctx, pm)
	}
	domains, err := s.store.MailDomains(ctx)
	if err != nil {
		return check("", HealthUnknown, say("domains_unreadable", "The mail domains could not be read."))
	}
	aliases, err := s.store.MailAliases(ctx, "")
	if err != nil {
		return check("", HealthUnknown, say("domains_unreadable", "The mail domains could not be read."))
	}
	var uncovered []string
	for _, d := range domains {
		if !d.Active || d.Mailboxes > 0 {
			continue
		}
		if slices.ContainsFunc(aliases, func(a store.MailAlias) bool { return a.Domain == d.Domain && a.LocalPart == "postmaster" }) {
			continue
		}
		uncovered = append(uncovered, d.Domain)
	}
	host := s.MailHost()
	if len(uncovered) > 0 {
		c := check("", HealthWarning, say("postmaster_uncovered", "Mail to postmaster@ and abuse@ of {domains} is refused: these domains have no mailbox and no postmaster address is set. Set one in the settings.", "domains", strings.Join(uncovered, ", ")))
		c.Found = uncovered
		return c
	}
	detail := say("postmaster_mailboxes", "Every active domain has a mailbox for postmaster@ and abuse@.")
	if host != "" {
		detail = detail.also(say("postmaster_host_hint", "Set a postmaster address in the settings to also receive mail to postmaster@{host}.", "host", host))
	}
	return check("", HealthOK, detail)
}

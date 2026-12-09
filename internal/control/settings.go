package control

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/mail"
	"net/netip"
	"slices"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/store"
)

// Settings of the whole server: the mail host, the server's public
// addresses, the e-mail for the certificate authority, the postmaster
// address and the spam checks. The matching startup flags (-hostname,
// -server-ip, -acme-email) win: a value set by flag is shown as locked and
// cannot be changed here.

// Keys of the settings table.
const (
	keyServerIPs  = "server_ips"
	keyACMEEmail  = "acme_email"
	keyMailHost   = "mail_host"
	keyPostmaster = "postmaster_address"
)

// settingsState is what is stored; the flags are kept in Service.
type settingsState struct {
	serverIPs []netip.Addr
	acmeEmail string
	mailHost  string
	// postmasterAddress receives postmaster@ and abuse@ of the mail host
	// and of domains without mailboxes.
	postmasterAddress string
	// Spam checks (mailfilter.go): blocklists nil means the default list;
	// junkScore 0 means the default.
	blocklists  []blocklistEntry
	junkScore   float64
	greylisting bool
	// malwareLists (malwarelists.go) are the chosen lists of known
	// malware, by name.
	malwareLists []string
	// relay (relay.go): nil sends mail directly.
	relay *relaySettings
	// incomingRelays (incomingrelay.go) hand on mail they received for
	// the domains; nil: none.
	incomingRelays []IncomingRelay
	// checkService (deliverability.go) answers test messages; "" means
	// defaultCheckService.
	checkService string
	// reachURL (reach.go) is the checking service that connects to the
	// mail ports from outside; "" means none is set.
	reachURL string
}

// nonPublic are ranges that IsGlobalUnicast accepts but that are never
// reachable from the Internet.
var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), // documentation
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), // documentation
	netip.MustParsePrefix("203.0.113.0/24"),  // documentation
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("100::/64"),      // discard
	netip.MustParsePrefix("2001:db8::/32"), // documentation
	netip.MustParsePrefix("fec0::/10"),     // former site-local
}

func isPublicUnicast(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range nonPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// ParseServerIPs parses the values of -server-ip; each value may hold
// several addresses separated by commas. Unless allowNonPublic is set (for
// local testing), every address must be a public unicast address. The
// result is sorted (IPv4 first) and has no duplicates.
func ParseServerIPs(values []string, allowNonPublic bool) ([]netip.Addr, error) {
	var out []netip.Addr
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			ip, err := netip.ParseAddr(part)
			if err != nil || ip.Zone() != "" {
				return nil, fmt.Errorf("%q is not an IPv4 or IPv6 address", part)
			}
			ip = ip.Unmap()
			if ip.IsUnspecified() || ip.IsMulticast() {
				return nil, fmt.Errorf("%s cannot be the address of a server", ip)
			}
			if !allowNonPublic && !isPublicUnicast(ip) {
				return nil, fmt.Errorf("%s is not a public address; the mail server's name must point at an address that is reachable from the Internet", ip)
			}
			if !slices.Contains(out, ip) {
				out = append(out, ip)
			}
		}
	}
	slices.SortFunc(out, func(a, b netip.Addr) int { return a.Compare(b) })
	return out, nil
}

// DetectAddresses returns the global unicast addresses of the host's
// interfaces that are up. Nothing outside the machine is asked.
func DetectAddresses() ([]netip.Addr, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok {
					out = append(out, ip)
				}
			}
		}
	}
	return out, nil
}

// DetectedIP is an address of this machine offered as a suggestion.
type DetectedIP struct {
	IP     string `json:"ip"`
	Public bool   `json:"public"`
}

// Settings is what admins see of the settings.
type Settings struct {
	MailHost          string `json:"mail_host"`
	MailHostLocked    bool   `json:"mail_host_locked"`
	PostmasterAddress string `json:"postmaster_address"`
	// ServerIPs are the public addresses the mail host should point to;
	// DetectedIPs those of this machine's network interfaces.
	ServerIPs       []string     `json:"server_ips"`
	ServerIPsLocked bool         `json:"server_ips_locked"`
	DetectedIPs     []DetectedIP `json:"detected_ips"`
	ACMEEmail       string       `json:"acme_email"`
	ACMEEmailLocked bool         `json:"acme_email_locked"`
	TLSMode         string       `json:"tls_mode"`
	// MailBlocklists are the blocklist zones in effect (the default list
	// when MailBlocklistsDefault), access keys masked; empty means off.
	MailBlocklists        []string `json:"mail_blocklists"`
	MailBlocklistsDefault bool     `json:"mail_blocklists_default"`
	MailJunkScore         float64  `json:"mail_junk_score"`
	MailGreylisting       bool     `json:"mail_greylisting"`
	// MailMalwareLists are the chosen lists of known malware ("cymru",
	// "spamhaus"); MailMalwareSpamhausKey tells whether the blocklists hold
	// the Spamhaus access key the "spamhaus" list needs.
	MailMalwareLists       []string `json:"mail_malware_lists"`
	MailMalwareSpamhausKey bool     `json:"mail_malware_spamhaus_key"`
	// MailRelay is the relay all mail to other servers goes through; null
	// sends it directly.
	MailRelay *MailRelay `json:"mail_relay"`
	// MailIncomingRelays are the servers trusted to hand on mail they
	// received for the domains (#180); empty: mail arrives directly.
	MailIncomingRelays []IncomingRelay `json:"mail_incoming_relays"`
	// MailCheckService is the address of the checking service that answers
	// test messages of the deliverability check; MailCheckServiceDefault
	// when it is the default one.
	MailCheckService        string `json:"mail_check_service"`
	MailCheckServiceDefault bool   `json:"mail_check_service_default"`
	// ReachCheckURL is the checking service that connects to the mail
	// ports from outside ("" for none); ReachCheckOff when the check is
	// turned off for good (-reach-check=false).
	ReachCheckURL string `json:"reach_check_url"`
	ReachCheckOff bool   `json:"reach_check_off"`
}

// SettingsUpdate changes settings; nil fields stay as they are.
type SettingsUpdate struct {
	MailHost          *string
	PostmasterAddress *string
	ServerIPs         *[]string
	ACMEEmail         *string
	// MailBlocklistsDefault true returns to the default list; false alone
	// keeps the zones in effect as an own list. MailBlocklists sets an own
	// list ([] turns the blocklists off).
	MailBlocklistsDefault *bool
	MailBlocklists        *[]string
	MailJunkScore         *float64
	MailGreylisting       *bool
	// MailMalwareLists sets the lists of known malware ([] turns them off).
	MailMalwareLists *[]string
	// MailRelay sets the relay (Host "" removes it).
	MailRelay *RelayInput
	// MailIncomingRelays replaces the incoming relays ([] removes them).
	MailIncomingRelays *[]IncomingRelay
	// MailCheckService sets the checking service ("" returns to the default).
	MailCheckService *string
	// ReachCheckURL sets the checking service for the ports ("" for none).
	ReachCheckURL *string
}

func (s *Service) loadSettings(ctx context.Context) error {
	m, err := s.store.Settings(ctx)
	if err != nil {
		return err
	}
	st := settingsState{
		acmeEmail:         m[keyACMEEmail],
		mailHost:          m[keyMailHost],
		postmasterAddress: m[keyPostmaster],
		checkService:      m[keyCheckService],
		reachURL:          m[keyReachURL],
	}
	loadFilterSettings(&st, m)
	loadRelaySettings(&st, m)
	loadIncomingRelays(&st, m)
	if v := m[keyServerIPs]; v != "" {
		ips, err := ParseServerIPs([]string{v}, true)
		if err != nil {
			slog.Warn("ignoring stored server addresses", "value", v, "err", err)
		}
		st.serverIPs = ips
	}
	s.settingsMu.Lock()
	s.settings = st
	s.settingsMu.Unlock()
	return nil
}

func (s *Service) state() settingsState {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	st := s.settings
	st.serverIPs = slices.Clone(st.serverIPs)
	st.blocklists = slices.Clone(st.blocklists)
	return st
}

// effectiveServerIPs are -server-ip, else the addresses from the settings,
// else the public addresses of this machine's interfaces.
func (s *Service) effectiveServerIPs() []netip.Addr {
	if len(s.serverIPs) > 0 {
		return slices.Clone(s.serverIPs)
	}
	if ips := s.state().serverIPs; len(ips) > 0 {
		return ips
	}
	var out []netip.Addr
	for _, a := range s.detected() {
		if isPublicUnicast(a) {
			out = append(out, a)
		}
	}
	return out
}

// detected returns this machine's global unicast addresses, sorted.
func (s *Service) detected() []netip.Addr {
	addrs, err := s.interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range addrs {
		a = a.Unmap().WithZone("")
		if a.IsGlobalUnicast() && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b netip.Addr) int { return a.Compare(b) })
	return out
}

// MailHost is the mail server's name: -hostname, else the one from the
// settings; "" if none.
func (s *Service) MailHost() string {
	if s.mailHostFlag != "" {
		return s.mailHostFlag
	}
	return s.state().mailHost
}

func (s *Service) acmeEmail() string {
	if s.opts.ACMEEmail != "" {
		return s.opts.ACMEEmail
	}
	return s.state().acmeEmail
}

func ipStrings(ips []netip.Addr) []string {
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	return out
}

func (s *Service) settingsView() Settings {
	st := s.state()
	v := Settings{
		MailHost:                s.MailHost(),
		MailHostLocked:          s.mailHostFlag != "",
		PostmasterAddress:       st.postmasterAddress,
		ServerIPs:               ipStrings(st.serverIPs),
		ServerIPsLocked:         len(s.serverIPs) > 0,
		DetectedIPs:             []DetectedIP{},
		ACMEEmail:               s.acmeEmail(),
		ACMEEmailLocked:         s.opts.ACMEEmail != "",
		TLSMode:                 s.opts.TLSMode,
		MailJunkScore:           effectiveJunkScore(st.junkScore),
		MailGreylisting:         st.greylisting,
		MailMalwareLists:        append([]string{}, st.malwareLists...),
		MailMalwareSpamhausKey:  hasSpamhausKey(st.blocklists),
		MailRelay:               relayView(st.relay),
		MailIncomingRelays:      incomingRelaysView(st.incomingRelays),
		MailCheckService:        checkService(st),
		MailCheckServiceDefault: st.checkService == "",
		ReachCheckURL:           st.reachURL,
		ReachCheckOff:           s.opts.ReachCheckOff,
	}
	if len(s.serverIPs) > 0 {
		v.ServerIPs = ipStrings(s.serverIPs)
	}
	v.MailBlocklists, v.MailBlocklistsDefault = blocklistView(st.blocklists)
	for _, a := range s.detected() {
		v.DetectedIPs = append(v.DetectedIPs, DetectedIP{IP: a.String(), Public: isPublicUnicast(a)})
	}
	return v
}

// Settings returns the settings.
func (s *Service) Settings(ctx context.Context, a Actor) (Settings, error) {
	if err := needAdminRead(a); err != nil {
		return Settings{}, err
	}
	return s.settingsView(), nil
}

func lockedError(flag string) error {
	return coded(Conflict, "set_at_start", "This value is set when the server is started ({flag}) and cannot be changed here.", "flag", flag)
}

// validMailHost normalizes a mail host: a plain host name with a dot, not
// an address and not a mail domain.
func (s *Service) validMailHost(ctx context.Context, domain string) (string, error) {
	if _, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(domain), "[]")); err == nil {
		return "", coded(Invalid, "server_name_ip", "the mail server needs a name like mail.example.com, not an IP address")
	}
	d, err := store.NormalizeDomain(domain)
	labels := strings.Split(d, ".")
	if err != nil || strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", coded(Invalid, "server_name_invalid", `"{name}" is not a valid name; enter one like mail.example.com`, "name", strings.TrimSpace(domain))
	}
	if _, err := s.store.MailDomain(ctx, d); err == nil {
		return "", coded(Conflict, "server_name_is_domain", "e-mail is enabled for {domain} as a mail domain; the mail server needs a name of its own, like mail.{domain}", "domain", d)
	}
	return d, nil
}

func validACMEEmail(v string) (string, error) {
	v = strings.TrimSpace(v)
	a, err := mail.ParseAddress(v)
	if err != nil || a.Address != v || a.Name != "" || len(v) > 254 || !strings.Contains(v[strings.LastIndex(v, "@")+1:], ".") {
		return "", coded(Invalid, "address_invalid", `"{address}" is not a valid e-mail address`, "address", v)
	}
	return v, nil
}

// UpdateSettings changes the settings and pushes them to the mail service
// at once. If only that push fails, the settings are saved and returned
// together with a NotSynced error.
func (s *Service) UpdateSettings(ctx context.Context, a Actor, u SettingsUpdate) (Settings, error) {
	if err := needAdmin(a); err != nil {
		return Settings{}, err
	}
	s.settingsWrite.Lock()
	defer s.settingsWrite.Unlock()
	cur := s.state()
	next := cur
	values := map[string]string{}
	var changed []string

	if u.MailHost != nil {
		if s.mailHostFlag != "" {
			return Settings{}, lockedError("-hostname")
		}
		d := strings.TrimSpace(*u.MailHost)
		if d != "" {
			var err error
			if d, err = s.validMailHost(ctx, d); err != nil {
				return Settings{}, err
			}
		}
		if d != cur.mailHost {
			next.mailHost, values[keyMailHost] = d, d
			changed = append(changed, "mail server name "+orRemoved(d))
		}
	}
	if u.ServerIPs != nil {
		if len(s.serverIPs) > 0 {
			return Settings{}, lockedError("-server-ip")
		}
		ips, err := ParseServerIPs(*u.ServerIPs, s.opts.TLSMode != TLSACME && s.opts.TLSMode != TLSAuto)
		if err != nil {
			return Settings{}, &Error{Kind: Invalid, Msg: err.Error(), Err: err}
		}
		if !slices.Equal(ips, cur.serverIPs) {
			joined := strings.Join(ipStrings(ips), ",")
			next.serverIPs, values[keyServerIPs] = ips, joined
			changed = append(changed, "public addresses of the server "+orRemoved(strings.ReplaceAll(joined, ",", ", ")))
		}
	}
	if u.ACMEEmail != nil {
		if s.opts.ACMEEmail != "" {
			return Settings{}, lockedError("-acme-email")
		}
		e := strings.TrimSpace(*u.ACMEEmail)
		if e != "" {
			var err error
			if e, err = validACMEEmail(e); err != nil {
				return Settings{}, err
			}
		}
		if e != cur.acmeEmail {
			next.acmeEmail, values[keyACMEEmail] = e, e
			// The address itself stays out of the log.
			if e == "" {
				changed = append(changed, "no e-mail for certificate notices")
			} else {
				changed = append(changed, "e-mail for certificate notices changed")
			}
		}
	}
	if u.PostmasterAddress != nil {
		e := strings.ToLower(strings.TrimSpace(*u.PostmasterAddress))
		if e != "" && !config.ValidAddress(e) {
			return Settings{}, coded(Invalid, "address_invalid", `"{address}" is not a valid e-mail address`, "address", strings.TrimSpace(*u.PostmasterAddress))
		}
		if e != cur.postmasterAddress {
			next.postmasterAddress, values[keyPostmaster] = e, e
			changed = append(changed, "address for postmaster and abuse mail "+orRemoved(e))
		}
	}
	if err := s.updateFilterSettings(u, cur, &next, values, &changed); err != nil {
		return Settings{}, err
	}
	if err := updateMalwareLists(u, cur, &next, values, &changed); err != nil {
		return Settings{}, err
	}
	if err := s.updateRelaySettings(a, u, cur, &next, values, &changed); err != nil {
		return Settings{}, err
	}
	if err := s.updateIncomingRelays(a, u, cur, &next, values, &changed); err != nil {
		return Settings{}, err
	}
	if err := updateCheckService(u, cur, &next, values, &changed); err != nil {
		return Settings{}, err
	}
	if err := updateReachURL(s, u, cur, &next, values, &changed); err != nil {
		return Settings{}, err
	}
	if len(values) == 0 {
		return s.settingsView(), nil
	}
	if err := s.store.PutSettings(ctx, values); err != nil {
		return Settings{}, storeError(err)
	}
	s.settingsMu.Lock()
	s.settings = next
	s.settingsMu.Unlock()
	s.record(ctx, a, "settings.update", "", strings.Join(changed, "; "))
	_, mailHost := values[keyMailHost]
	_, email := values[keyACMEEmail]
	if mailHost || email {
		// Certificates for the new name are looked for before the push;
		// new ones are requested by the background loop.
		s.refreshMailCerts(context.WithoutCancel(ctx), false)
	}
	return s.settingsView(), s.mailSaved(ctx)
}

func orRemoved(v string) string {
	if v == "" {
		return "removed"
	}
	return v
}

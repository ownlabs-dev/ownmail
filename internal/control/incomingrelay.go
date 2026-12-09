package control

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// Receiving through a relay (#180): for servers where incoming port 25 is
// blocked (at home, some hosters) or with a backup MX, another server
// receives mail for the domains and hands it on. Server admins name each
// relay with the networks it connects from; mail from there is judged by
// the client the relay names in its Received field (internal/mail/smtpd),
// and never refused after it was accepted. The relay's MX hosts change the
// DNS records each domain needs (MX, SPF, MTA-STS):
//
//   - relay only (Backup false): the MX records point to the relay, the
//     domain's SPF names the mail host by name (a:<mail host>), as mx no
//     longer covers it;
//   - backup MX: the mail host stays the first MX (10), the relay follows
//     (20).
//
// An incoming relay never sends mail for this server; that is the relay
// for outgoing mail (relay.go, #19).

const keyMailIncomingRelays = "mail_incoming_relays"

// IncomingRelay is a trusted incoming relay as stored, shown and set.
type IncomingRelay struct {
	Name string `json:"name"`
	// Networks it connects from: addresses or prefixes, at most /16 (IPv4)
	// or /32 (IPv6) wide.
	Networks []string `json:"networks"`
	// MXHosts are the names the domains' MX records point to for it; none
	// when it is not an MX (it forwards mail it got another way).
	MXHosts []string `json:"mx_hosts"`
	// Backup: it is a second MX that keeps mail while this server cannot
	// be reached; the mail host stays the first MX.
	Backup bool `json:"backup"`
}

func loadIncomingRelays(st *settingsState, m map[string]string) {
	v := m[keyMailIncomingRelays]
	if v == "" {
		return
	}
	var list []IncomingRelay
	if err := json.Unmarshal([]byte(v), &list); err != nil {
		slog.Warn("ignoring the stored incoming relays", "err", err)
		return
	}
	st.incomingRelays = list
}

// checkIncomingRelays validates and normalizes a list of relays for the
// mail host host.
func checkIncomingRelays(in []IncomingRelay, host string) ([]IncomingRelay, error) {
	if len(in) > config.MaxIncomingRelays {
		return nil, coded(Invalid, "relays_too_many", "at most {max} relays", "max", fmt.Sprint(config.MaxIncomingRelays))
	}
	out := make([]IncomingRelay, 0, len(in))
	var names []string
	for _, r := range in {
		c := config.IncomingRelay{Name: r.Name, Networks: r.Networks}
		if err := config.CheckIncomingRelay(&c); err != nil {
			return nil, errorf(Invalid, "%s", err.Error())
		}
		if slices.Contains(names, strings.ToLower(c.Name)) {
			return nil, coded(Invalid, "relay_name_twice", "two relays are called {name}", "name", c.Name)
		}
		names = append(names, strings.ToLower(c.Name))
		hosts := []string{}
		for _, h := range r.MXHosts {
			h = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(h), "."))
			switch {
			case h == "":
				continue
			case !config.ValidDomain(h):
				return nil, coded(Invalid, "relay_mx_invalid", "{host} is not a valid server name", "host", h)
			case h == host:
				return nil, coded(Invalid, "relay_mx_mail_host", "{host} is this server's own name, not the relay's", "host", h)
			}
			if !slices.Contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
		if len(hosts) > 8 {
			return nil, coded(Invalid, "relay_mx_too_many", "at most {max} server names per relay", "max", "8")
		}
		backup := r.Backup && len(hosts) > 0
		out = append(out, IncomingRelay{Name: c.Name, Networks: c.Networks, MXHosts: hosts, Backup: backup})
	}
	return out, nil
}

// updateIncomingRelays applies u.MailIncomingRelays to next. Only a person
// signed in with a password may: a trusted relay decides which sender
// OwnMail believes, so an access token must never be able to add one.
func (s *Service) updateIncomingRelays(a Actor, u SettingsUpdate, cur settingsState, next *settingsState, values map[string]string, changed *[]string) error {
	if u.MailIncomingRelays == nil {
		return nil
	}
	if err := needPerson(a, "setting incoming relays"); err != nil {
		return err
	}
	host := s.mailHostFlag
	if host == "" {
		host = next.mailHost
	}
	list, err := checkIncomingRelays(*u.MailIncomingRelays, host)
	if err != nil {
		return err
	}
	if incomingRelaysEqual(list, cur.incomingRelays) {
		return nil
	}
	if len(list) == 0 {
		next.incomingRelays, values[keyMailIncomingRelays] = nil, ""
		*changed = append(*changed, "mail from other servers is received directly again, not through a relay")
		return nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		return newError(Internal, err)
	}
	next.incomingRelays, values[keyMailIncomingRelays] = list, string(b)
	var parts []string
	for _, r := range list {
		p := r.Name + " (" + strings.Join(r.Networks, ", ") + ")"
		if len(r.MXHosts) > 0 {
			kind := "MX"
			if r.Backup {
				kind = "backup MX"
			}
			p += " as " + kind + " " + strings.Join(r.MXHosts, ", ")
		}
		parts = append(parts, p)
	}
	*changed = append(*changed, "mail from other servers is received through the relays "+strings.Join(parts, "; "))
	return nil
}

func incomingRelaysEqual(a, b []IncomingRelay) bool {
	return slices.EqualFunc(a, b, func(x, y IncomingRelay) bool {
		return x.Name == y.Name && x.Backup == y.Backup && slices.Equal(x.Networks, y.Networks) && slices.Equal(x.MXHosts, y.MXHosts)
	})
}

// incomingRelaysView is the list as admins see it, never nil.
func incomingRelaysView(list []IncomingRelay) []IncomingRelay {
	out := make([]IncomingRelay, 0, len(list))
	for _, r := range list {
		out = append(out, IncomingRelay{Name: r.Name, Networks: slices.Clone(r.Networks), MXHosts: append([]string{}, r.MXHosts...), Backup: r.Backup})
	}
	return out
}

// incomingRelaysConfig is what the mail service needs to know of them.
func (s *Service) incomingRelaysConfig() []config.IncomingRelay {
	var out []config.IncomingRelay
	for _, r := range s.state().incomingRelays {
		out = append(out, config.IncomingRelay{Name: r.Name, Networks: slices.Clone(r.Networks)})
	}
	return out
}

// mxValue is one MX record a domain needs.
type mxValue struct {
	pref int
	host string
}

func (m mxValue) String() string { return fmt.Sprintf("%d %s.", m.pref, m.host) }

// wantedMX are the MX records every domain needs: the mail host, or the
// relays' MX hosts when one is not only a backup, and backups after them.
func (s *Service) wantedMX(host string) []mxValue {
	var primary, backup []string
	for _, r := range s.state().incomingRelays {
		for _, h := range r.MXHosts {
			switch {
			case r.Backup && !slices.Contains(backup, h):
				backup = append(backup, h)
			case !r.Backup && !slices.Contains(primary, h):
				primary = append(primary, h)
			}
		}
	}
	var out []mxValue
	if len(primary) == 0 {
		out = append(out, mxValue{10, host})
	}
	for _, h := range primary {
		out = append(out, mxValue{10, h})
	}
	for _, h := range backup {
		if !slices.Contains(primary, h) {
			out = append(out, mxValue{20, h})
		}
	}
	return out
}

// mxHosts are the names of wantedMX, for the MTA-STS policy.
func (s *Service) mxHosts(host string) []string {
	var out []string
	for _, m := range s.wantedMX(host) {
		out = append(out, m.host)
	}
	return out
}

// receivesThroughRelay tells whether the mail host is no MX of its own:
// mail arrives only through relays, so SPF must name it by name.
func (s *Service) receivesThroughRelay(host string) bool {
	return !slices.Contains(s.mxHosts(host), host)
}

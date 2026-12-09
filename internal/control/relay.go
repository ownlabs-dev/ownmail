package control

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

// Sending through a relay (#19): for servers whose hoster blocks outgoing
// port 25, all mail to other servers goes through one relay (a smarthost)
// for the whole server. The connection is always encrypted with a checked
// certificate (port 465 from the start, any other port with STARTTLS);
// with a user name, the mail service signs in. The password is sealed with
// secret.key under relayPurpose and only ever leaves the database in the
// configuration pushed over the admin socket.

const (
	keyMailRelay = "mail_relay"
	// relayPurpose binds the sealed relay password to its use. Part of the
	// stored format: never change it.
	relayPurpose = "ownmail relay password"
)

// relaySettings is the stored relay (JSON in the settings table).
type relaySettings struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username,omitempty"`
	Password []byte `json:"password,omitempty"` // sealed
}

// MailRelay is what admins see of the relay; the password never.
type MailRelay struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	PasswordSet bool   `json:"password_set"`
}

// RelayInput sets the relay. An empty Host removes it. Password nil keeps
// the saved one, but only while host and user name stay the same: a
// password is never sent to another place than it was saved for.
type RelayInput struct {
	Host     string  `json:"host"`
	Port     int     `json:"port"`
	Username string  `json:"username"`
	Password *string `json:"password"`
}

// RelayChecker is the part of the mail service's admin socket that tests a
// relay; *config.Client satisfies it.
type RelayChecker interface {
	CheckRelay(ctx context.Context, r config.Relay) (config.RelayCheck, error)
}

func loadRelaySettings(st *settingsState, m map[string]string) {
	v := m[keyMailRelay]
	if v == "" {
		return
	}
	var r relaySettings
	if err := json.Unmarshal([]byte(v), &r); err != nil || r.Host == "" {
		slog.Warn("ignoring the stored relay", "err", err)
		return
	}
	st.relay = &r
}

func relayView(r *relaySettings) *MailRelay {
	if r == nil {
		return nil
	}
	return &MailRelay{Host: r.Host, Port: r.Port, Username: r.Username, PasswordSet: len(r.Password) > 0}
}

// relayFrom turns in into a relay to use, with the password: the one given,
// or the saved one of cur when host and user name are the same.
func (s *Service) relayFrom(in RelayInput, cur *relaySettings) (config.Relay, error) {
	r := config.Relay{Host: in.Host, Port: in.Port, Username: strings.TrimSpace(in.Username)}
	if r.Port == 0 {
		r.Port = config.RelayImplicitTLSPort
	}
	if err := config.CheckRelay(&r); err != nil {
		return config.Relay{}, errorf(Invalid, "%s", err.Error())
	}
	switch {
	case in.Password != nil:
		r.Password = *in.Password
	case cur != nil && cur.Host == r.Host && cur.Username == r.Username && len(cur.Password) > 0:
		if s.secrets == nil {
			return config.Relay{}, errorf(Internal, "no secret key configured; the relay password cannot be read")
		}
		p, err := s.secrets.Open(cur.Password, relayPurpose)
		if err != nil {
			return config.Relay{}, errorf(Internal, "the saved relay password cannot be read (has the server's secret key changed?); enter it again")
		}
		r.Password = string(p)
	case r.Username != "":
		return config.Relay{}, coded(Invalid, "relay_password_again", "enter the relay's password (it is kept only for the same relay and user name)")
	}
	if r.Username != "" && r.Password == "" {
		return config.Relay{}, coded(Invalid, "relay_password_needed", "enter the relay's password")
	}
	if err := config.CheckRelay(&r); err != nil {
		return config.Relay{}, errorf(Invalid, "%s", err.Error())
	}
	return r, nil
}

// updateRelaySettings applies the relay part of u to next. Only a person
// signed in with a password may: a relay sees every message sent out, so
// an access token must never be able to point mail at one.
func (s *Service) updateRelaySettings(a Actor, u SettingsUpdate, cur settingsState, next *settingsState, values map[string]string, changed *[]string) error {
	if u.MailRelay == nil {
		return nil
	}
	if err := needPerson(a, "setting the relay"); err != nil {
		return err
	}
	if strings.TrimSpace(u.MailRelay.Host) == "" {
		if cur.relay != nil {
			next.relay, values[keyMailRelay] = nil, ""
			*changed = append(*changed, "mail is sent directly again, not through a relay")
		}
		return nil
	}
	r, err := s.relayFrom(*u.MailRelay, cur.relay)
	if err != nil {
		return err
	}
	stored, b, err := s.sealRelay(r)
	if err != nil {
		return err
	}
	next.relay, values[keyMailRelay] = stored, b
	what := fmt.Sprintf("mail to other servers goes through the relay %s:%d", r.Host, r.Port)
	if r.Username != "" {
		what += " as " + r.Username
	}
	*changed = append(*changed, what)
	return nil
}

// mailRelay is the relay to push, nil without one.
func (s *Service) mailRelay() (*config.Relay, error) {
	return s.openRelay(s.state().relay)
}

// sealRelay is r to store: the settings with the password sealed under
// relayPurpose, and as JSON.
func (s *Service) sealRelay(r config.Relay) (*relaySettings, string, error) {
	if s.secrets == nil {
		return nil, "", errorf(Internal, "no secret key configured; the relay password cannot be stored")
	}
	stored := &relaySettings{Host: r.Host, Port: r.Port, Username: r.Username}
	if r.Password != "" {
		stored.Password = s.secrets.Seal([]byte(r.Password), relayPurpose)
	}
	b, err := json.Marshal(stored)
	if err != nil {
		return nil, "", newError(Internal, err)
	}
	return stored, string(b), nil
}

// openRelay is the stored relay st to push, with its password; nil for
// none.
func (s *Service) openRelay(st *relaySettings) (*config.Relay, error) {
	if st == nil {
		return nil, nil
	}
	r := config.Relay{Host: st.Host, Port: st.Port, Username: st.Username}
	if len(st.Password) > 0 {
		if s.secrets == nil {
			return nil, fmt.Errorf("no secret key configured; the relay password cannot be read")
		}
		p, err := s.secrets.Open(st.Password, relayPurpose)
		if err != nil {
			return nil, fmt.Errorf("the relay password cannot be read (has the server's secret key changed?)")
		}
		r.Password = string(p)
	}
	return &r, nil
}

// TestMailRelay connects to the relay in (with the saved password when
// none is given and host and user name are the saved ones) and signs in,
// as sending would. Nothing is sent or saved.
func (s *Service) TestMailRelay(ctx context.Context, a Actor, in RelayInput) (config.RelayCheck, error) {
	if err := needAdmin(a); err != nil {
		return config.RelayCheck{}, err
	}
	if err := needPerson(a, "testing a relay"); err != nil {
		return config.RelayCheck{}, err
	}
	r, err := s.relayFrom(in, s.state().relay)
	if err != nil {
		return config.RelayCheck{}, err
	}
	return s.checkRelay(ctx, r)
}

// checkRelay has the mail service connect to r and sign in.
func (s *Service) checkRelay(ctx context.Context, r config.Relay) (config.RelayCheck, error) {
	rc, ok := s.mail.(RelayChecker)
	if !ok {
		return config.RelayCheck{}, coded(Unavailable, "mail_service_down", "the mail service is not running")
	}
	cctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	res, err := rc.CheckRelay(cctx, r)
	if err != nil {
		return config.RelayCheck{}, errorf(Unavailable, "the mail service could not test the relay: %v", err)
	}
	return res, nil
}

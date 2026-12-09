package control

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/probe"
)

// Reachable from outside (#182): whether the mail ports can be reached
// from the Internet, which the server cannot see from the inside. A
// checking service on another machine (`ownmail probe`, internal/probe)
// connects to them when an admin asks.
//
// Nothing is sent until an admin presses the button, and only when a
// checking service is set (reach_check_url; there is no default yet). The
// request carries the mail server's name and a random token, nothing
// else. While the check runs, ReachTokenHandler serves the token at
// /.well-known/ownmail-probe/<token>, which the checking service fetches
// first: it proves that whoever asks controls the name. -reach-check=false
// turns the check off for good.
//
// The last result is kept in the settings table (keyReachLast), so it
// shows after a restart and to read-only access tokens, which may read it
// but not run a check.
//
// TODO(#180): with an incoming relay, port 25 at the mail host need not
// be open; then say so instead of reporting a closed port 25 as a problem.

const (
	keyReachURL  = "reach_check_url"
	keyReachLast = "reach_check_last"
	// reachTimeout bounds a whole check, the checking service's work
	// included.
	reachTimeout = 90 * time.Second
	// reachAgainAfter is how soon a check can be started again.
	reachAgainAfter = 30 * time.Second
	// maxReachAnswer bounds the checking service's answer.
	maxReachAnswer = 64 << 10
	maxReachURL    = 500
)

// Errors of a finished check, besides the checking service's own codes
// (probe.ErrToken, probe.ErrTooMany, ...).
const (
	ReachUnreachable = "unreachable"
	ReachBadAnswer   = "bad_answer"
)

// ReachCheck is the check from outside: whether it can run and its last
// result.
type ReachCheck struct {
	// Available is false when the check is turned off for good
	// (-reach-check=false).
	Available bool `json:"available"`
	// Configured: a checking service is set.
	Configured bool `json:"configured"`
	// Service is the checking service's host name (not the whole URL).
	Service string `json:"service,omitempty"`
	Running bool   `json:"running"`
	// Result is the last finished check; nil before the first.
	Result *ReachResult `json:"result"`
}

// ReachResult is one finished check.
type ReachResult struct {
	Host     string    `json:"host"`
	Finished time.Time `json:"finished"`
	// Error is set when the check could not be made: a code of the
	// checking service (probe.ErrToken, ...), ReachUnreachable or
	// ReachBadAnswer.
	Error  string            `json:"error,omitempty"`
	Checks []probe.PortCheck `json:"checks"`
}

// reachState is the running check; the zero value is ready.
type reachState struct {
	mu      sync.Mutex
	token   string
	started time.Time
	// client asks the checking service; nil means newReachClient.
	client *http.Client
	// done is closed when the running check ends (tests wait on it).
	done chan struct{}
}

func newReachClient() *http.Client {
	return &http.Client{
		Timeout: reachTimeout,
		// The checking service answers itself; a redirect is not followed.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// reachURL checks the address of a checking service: HTTPS, or plain HTTP
// on this machine only (tests, a checking service next to OwnMail); no
// user, query or fragment. It returns it without a final "/".
func reachURL(v string) (string, bool) {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > maxReachURL {
		return "", false
	}
	u, err := url.Parse(v)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.Hostname() == "" {
		return "", false
	}
	switch u.Scheme {
	case "https":
	case "http":
		ip, err := netip.ParseAddr(u.Hostname())
		if u.Hostname() != "localhost" && (err != nil || !ip.IsLoopback()) {
			return "", false
		}
	default:
		return "", false
	}
	return strings.TrimSuffix(u.String(), "/"), true
}

func updateReachURL(s *Service, u SettingsUpdate, cur settingsState, next *settingsState, values map[string]string, changed *[]string) error {
	if u.ReachCheckURL == nil {
		return nil
	}
	v := strings.TrimSpace(*u.ReachCheckURL)
	if v != "" {
		if s.opts.ReachCheckOff {
			return coded(Conflict, "reach_check_off", "checking from outside is turned off on this server")
		}
		var ok bool
		if v, ok = reachURL(v); !ok {
			return coded(Invalid, "reach_url_invalid", `"{url}" is not the address of a checking service; enter one starting with https://`, "url", strings.TrimSpace(*u.ReachCheckURL))
		}
	}
	if v == cur.reachURL {
		return nil
	}
	next.reachURL, values[keyReachURL] = v, v
	if v == "" {
		*changed = append(*changed, "no service checks the ports from outside")
	} else {
		*changed = append(*changed, "the ports are checked from outside by "+reachServiceName(v))
	}
	return nil
}

// reachServiceName is the host of the checking service's address.
func reachServiceName(v string) string {
	if u, err := url.Parse(v); err == nil {
		return u.Hostname()
	}
	return ""
}

// ReachCheck returns whether the check can run and its last result.
// Readable by admins who manage the whole server, also with a read-only
// access token.
func (s *Service) ReachCheck(ctx context.Context, a Actor) (ReachCheck, error) {
	if err := needAdminRead(a); err != nil {
		return ReachCheck{}, err
	}
	return s.reachView(ctx)
}

func (s *Service) reachView(ctx context.Context) (ReachCheck, error) {
	v := ReachCheck{Available: !s.opts.ReachCheckOff}
	if svc := s.state().reachURL; v.Available && svc != "" {
		v.Configured, v.Service = true, reachServiceName(svc)
	}
	s.reach.mu.Lock()
	v.Running = s.reach.token != ""
	s.reach.mu.Unlock()
	m, err := s.store.Settings(ctx)
	if err != nil {
		return ReachCheck{}, storeError(err)
	}
	if raw := m[keyReachLast]; raw != "" {
		var r ReachResult
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			slog.Warn("ignoring the stored check from outside", "err", err)
		} else {
			if r.Checks == nil {
				r.Checks = []probe.PortCheck{}
			}
			v.Result = &r
		}
	}
	return v, nil
}

// StartReachCheck asks the checking service to connect to the mail
// server's ports. Only admins who manage the whole server, signed in with
// a password: an access token may read the result but not send the
// server's name to a third party. The check runs in the background;
// ReachCheck shows when it is done.
func (s *Service) StartReachCheck(ctx context.Context, a Actor) (ReachCheck, error) {
	if err := needAdmin(a); err != nil {
		return ReachCheck{}, err
	}
	if err := needPerson(a, "checking from outside"); err != nil {
		return ReachCheck{}, err
	}
	if s.opts.ReachCheckOff {
		return ReachCheck{}, coded(Conflict, "reach_check_off", "checking from outside is turned off on this server")
	}
	svc := s.state().reachURL
	if svc == "" {
		return ReachCheck{}, coded(Conflict, "reach_check_not_set_up", "no checking service is set; set one in the settings")
	}
	host := s.MailHost()
	if host == "" {
		return ReachCheck{}, coded(Conflict, "server_name_unset", "the mail server's name is not set yet")
	}
	b := make([]byte, probe.TokenLen/2)
	rand.Read(b)
	token := hex.EncodeToString(b)
	now := s.now()
	s.reach.mu.Lock()
	if s.reach.token != "" || !s.reach.started.IsZero() && now.Sub(s.reach.started) < reachAgainAfter && !now.Before(s.reach.started) {
		s.reach.mu.Unlock()
		return ReachCheck{}, coded(Conflict, "reach_check_recent", "the ports were checked a moment ago; wait a little before checking again")
	}
	s.reach.token, s.reach.started = token, now
	done := make(chan struct{})
	s.reach.done = done
	client := s.reach.client
	s.reach.mu.Unlock()
	if client == nil {
		client = newReachClient()
	}
	s.record(ctx, a, "mail.reach.check", host, "ports checked from outside by "+reachServiceName(svc))

	go func() {
		defer close(done)
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reachTimeout)
		defer cancel()
		r := askProbe(cctx, client, svc, host, token)
		s.reach.mu.Lock()
		s.reach.token = ""
		s.reach.mu.Unlock()
		r.Host, r.Finished = host, s.now().UTC()
		v, err := json.Marshal(r)
		if err == nil {
			err = s.store.PutSettings(context.WithoutCancel(ctx), map[string]string{keyReachLast: string(v)})
		}
		if err != nil {
			slog.Warn("could not keep the result of the check from outside", "err", err)
		}
	}()
	return s.reachView(ctx)
}

// askProbe posts the request to the checking service and checks its
// answer: only known states, ports of probe.Ports and both families.
func askProbe(ctx context.Context, client *http.Client, svc, host, token string) ReachResult {
	body, _ := json.Marshal(probe.Request{Host: host, Token: token})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, svc+probe.Path, bytes.NewReader(body))
	if err != nil {
		return ReachResult{Error: ReachUnreachable, Checks: []probe.PortCheck{}}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return ReachResult{Error: ReachUnreachable, Checks: []probe.PortCheck{}}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReachAnswer+1))
	if err != nil || len(raw) > maxReachAnswer {
		return ReachResult{Error: ReachBadAnswer, Checks: []probe.PortCheck{}}
	}
	if resp.StatusCode != http.StatusOK {
		var e probe.ErrorAnswer
		if json.Unmarshal(raw, &e) == nil {
			switch e.Error {
			case probe.ErrToken, probe.ErrTooMany, probe.ErrBusy, probe.ErrNoAddress, probe.ErrInvalid:
				return ReachResult{Error: e.Error, Checks: []probe.PortCheck{}}
			}
		}
		return ReachResult{Error: ReachUnreachable, Checks: []probe.PortCheck{}}
	}
	var res probe.Result
	if err := json.Unmarshal(raw, &res); err != nil || res.Host != host {
		return ReachResult{Error: ReachBadAnswer, Checks: []probe.PortCheck{}}
	}
	checks, ok := validChecks(res.Checks)
	if !ok {
		return ReachResult{Error: ReachBadAnswer, Checks: []probe.PortCheck{}}
	}
	return ReachResult{Checks: checks}
}

// validChecks keeps an answer only when every entry is one OwnMail knows,
// once per port and family.
func validChecks(list []probe.PortCheck) ([]probe.PortCheck, bool) {
	if len(list) == 0 || len(list) > 2*len(probe.Ports) {
		return nil, false
	}
	seen := map[[2]any]bool{}
	for _, c := range list {
		key := [2]any{c.Port, c.Family}
		if seen[key] || !slices.Contains(probe.Ports, c.Port) || c.Family != probe.IPv4 && c.Family != probe.IPv6 ||
			!probe.KnownState(c.State) || !probe.KnownProblem(c.Problem) ||
			c.Certificate != "" && c.Certificate != probe.CertFits && c.Certificate != probe.CertWrong {
			return nil, false
		}
		seen[key] = true
	}
	return list, true
}

// ReachTokenHandler serves the token of the running check at
// /.well-known/ownmail-probe/<token> and hands every other request to
// next. Without a running check, or for another token, the path is not
// found.
func (s *Service) ReachTokenHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, probe.TokenPath)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		s.reach.mu.Lock()
		token := s.reach.token
		s.reach.mu.Unlock()
		if (r.Method != http.MethodGet && r.Method != http.MethodHead) || token == "" || !probe.ValidToken(rest) ||
			subtle.ConstantTimeCompare([]byte(rest), []byte(token)) != 1 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, token)
	})
}

package probe

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// maxRequest bounds the request body: a host name and a token.
	maxRequest = 1024
	// tokenTimeout bounds fetching the token.
	tokenTimeout = 10 * time.Second
	// maxTokenAnswer is how much of the token answer is read.
	maxTokenAnswer = 256
	// dialTimeout bounds one connection attempt; a port that does not
	// answer in this time is Filtered.
	dialTimeout = 6 * time.Second
	// portTimeout bounds everything said on one port.
	portTimeout = 12 * time.Second
	// Window is the time the limits count in.
	Window = time.Hour
)

// Options configure a Server.
type Options struct {
	// Name is what the probe calls itself when greeting a mail server
	// (EHLO); "" means "ownmail-probe.invalid".
	Name string
	// PerHost and PerRequester are how many checks a host and a
	// requesting address may ask for within Window; 0 means 6 and 20.
	PerHost, PerRequester int
	// MaxRunning is how many checks run at once; 0 means 4.
	MaxRunning int
	// TrustedProxies are reverse proxies whose X-Forwarded-For names the
	// requesting address.
	TrustedProxies []netip.Prefix
	Logger         *slog.Logger
}

// Server answers check requests.
type Server struct {
	opts       Options
	hosts      *limiter
	requesters *limiter
	running    chan struct{}
	now        func() time.Time
	log        *slog.Logger
	test       testHooks
}

// testHooks are only ever set by tests of this package and by end-to-end
// test builds (e2e.go, build tag e2etest); release builds keep the zero
// value.
type testHooks struct {
	// lookup replaces the DNS lookup of the host.
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	// ports maps a port of Ports to the one actually dialed.
	ports map[int]int
	// allowPrivate lets the probe connect to loopback and private
	// addresses.
	allowPrivate bool
	// plainToken fetches the token over plain HTTP.
	plainToken bool
	// roots replaces the system's certificate authorities.
	roots *x509.CertPool
	// dial replaces connecting (tests: a port that never answers).
	dial func(ctx context.Context, addr string) (net.Conn, error)
	// dialTimeout and portTimeout replace the constants above.
	dialTimeout, portTimeout time.Duration
}

// New returns a Server.
func New(o Options) *Server {
	if o.Name == "" {
		o.Name = "ownmail-probe.invalid"
	}
	if o.PerHost <= 0 {
		o.PerHost = 6
	}
	if o.PerRequester <= 0 {
		o.PerRequester = 20
	}
	if o.MaxRunning <= 0 {
		o.MaxRunning = 4
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	s := &Server{
		opts:       o,
		hosts:      newLimiter(o.PerHost, Window),
		requesters: newLimiter(o.PerRequester, Window),
		running:    make(chan struct{}, o.MaxRunning),
		now:        time.Now,
		log:        o.Logger,
		test:       testHooks{dialTimeout: dialTimeout, portTimeout: portTimeout},
	}
	e2eHooks(&s.test, s.log)
	return s
}

// Handler serves Path.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+Path, s.check)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "OwnMail reachability check. Mail servers running OwnMail ask here whether their mail ports can be reached from outside.\n")
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, ErrorAnswer{Error: code})
}

func (s *Server) check(w http.ResponseWriter, r *http.Request) {
	var req Request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.More() {
		refuse(w, http.StatusBadRequest, ErrInvalid)
		return
	}
	host, ok := NormalizeHost(req.Host)
	if !ok || !ValidToken(req.Token) {
		refuse(w, http.StatusBadRequest, ErrInvalid)
		return
	}
	// Counted before anything is fetched, so refused requests count too.
	now := s.now()
	if !s.requesters.allow(requesterKey(s.clientIP(r)), now) || !s.hosts.allow(host, now) {
		refuse(w, http.StatusTooManyRequests, ErrTooMany)
		return
	}
	select {
	case s.running <- struct{}{}:
		defer func() { <-s.running }()
	default:
		refuse(w, http.StatusServiceUnavailable, ErrBusy)
		return
	}
	res, code := s.run(r.Context(), host, req.Token)
	switch code {
	case "":
		s.log.Info("checked", "host", host)
		writeJSON(w, http.StatusOK, res)
	case ErrToken:
		refuse(w, http.StatusForbidden, code)
	case ErrNoAddress:
		refuse(w, http.StatusUnprocessableEntity, code)
	default:
		refuse(w, http.StatusBadGateway, code)
	}
}

// run checks host once the token was fetched; code is an error code when
// it was not.
func (s *Server) run(ctx context.Context, host, token string) (Result, string) {
	addrs, err := s.lookup(ctx, host)
	if err != nil {
		return Result{}, ErrNoAddress
	}
	var allowed []netip.Addr
	for _, a := range addrs {
		a = a.Unmap()
		if s.allowedAddr(a) {
			allowed = append(allowed, a)
		}
	}
	if len(allowed) == 0 {
		return Result{}, ErrNoAddress
	}
	if !s.fetchToken(ctx, host, token, allowed) {
		return Result{}, ErrToken
	}
	var v4, v6 netip.Addr
	for _, a := range allowed {
		if a.Is4() && !v4.IsValid() {
			v4 = a
		}
		if a.Is6() && !v6.IsValid() {
			v6 = a
		}
	}
	res := Result{Host: host, Checks: make([]PortCheck, 2*len(Ports))}
	var wg sync.WaitGroup
	for f, fam := range []struct {
		name string
		addr netip.Addr
	}{{IPv4, v4}, {IPv6, v6}} {
		for i, port := range Ports {
			slot := &res.Checks[f*len(Ports)+i]
			if !fam.addr.IsValid() {
				*slot = PortCheck{Port: port, Family: fam.name, State: NoAddress}
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				c := s.checkPort(ctx, host, fam.addr, port)
				c.Port, c.Family = port, fam.name
				*slot = c
			}()
		}
	}
	wg.Wait()
	return res, ""
}

func (s *Server) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if s.test.lookup != nil {
		return s.test.lookup(ctx, host)
	}
	lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return net.DefaultResolver.LookupNetIP(lctx, "ip", host)
}

func (s *Server) allowedAddr(a netip.Addr) bool {
	return PublicAddress(a) || s.test.allowPrivate && (a.IsLoopback() || a.IsPrivate())
}

// dial connects to addr within dialTimeout.
func (s *Server) dial(ctx context.Context, addr string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, s.test.dialTimeout)
	defer cancel()
	if s.test.dial != nil {
		return s.test.dial(ctx, addr)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// port is the port actually dialed for p.
func (s *Server) port(p int) int {
	if q, ok := s.test.ports[p]; ok {
		return q
	}
	return p
}

// fetchToken: https://<host>/.well-known/ownmail-probe/<token> answers
// with the token. The connection goes only to the addresses looked up
// before (so a name cannot be pointed elsewhere in between), redirects are
// not followed and the certificate must fit the name.
func (s *Server) fetchToken(ctx context.Context, host, token string, addrs []netip.Addr) bool {
	port := s.port(443)
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var last error
			for _, a := range addrs {
				c, err := s.dial(ctx, netip.AddrPortFrom(a, uint16(port)).String())
				if err == nil {
					return c, nil
				}
				last = err
			}
			return nil, last
		},
		TLSHandshakeTimeout:    s.test.dialTimeout,
		ResponseHeaderTimeout:  tokenTimeout,
		MaxResponseHeaderBytes: 8 << 10,
		DisableKeepAlives:      true,
	}
	tr.TLSClientConfig = tokenTLSConfig(host, s.test.roots)
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport:     tr,
		Timeout:       tokenTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	scheme := "https"
	if s.test.plainToken {
		scheme = "http"
	}
	u := scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port)) + TokenPath + token
	if port == 443 && scheme == "https" {
		u = "https://" + host + TokenPath + token
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "OwnMail-reachability-check")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenAnswer))
	return err == nil && strings.TrimSpace(string(b)) == token
}

// clientIP is the requesting address: the peer, or what trusted proxies
// say it is.
func (s *Server) clientIP(r *http.Request) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	peer := ap.Addr().Unmap()
	if !s.trusted(peer) {
		return peer
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil || ip.Zone() != "" {
			break
		}
		if ip = ip.Unmap(); !s.trusted(ip) {
			return ip
		}
	}
	return peer
}

func (s *Server) trusted(ip netip.Addr) bool {
	for _, p := range s.opts.TrustedProxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// requesterKey groups addresses the way they are usually handed out: one
// IPv4 address, or one IPv6 /64.
func requesterKey(ip netip.Addr) string {
	if !ip.IsValid() {
		return "unknown"
	}
	if ip.Is6() {
		p, _ := ip.Prefix(64)
		return p.String()
	}
	return ip.String()
}

// limiter allows max events per key within window. It keeps at most
// maxKeys keys; when full of keys still counting, it refuses new ones.
type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	seen   map[string][]time.Time
}

const maxKeys = 10000

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, seen: map[string][]time.Time{}}
}

func (l *limiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	recent := l.recent(l.seen[key], now)
	if len(recent) >= l.max {
		l.seen[key] = recent
		return false
	}
	if _, ok := l.seen[key]; !ok && len(l.seen) >= maxKeys {
		for k, v := range l.seen {
			if len(l.recent(v, now)) == 0 {
				delete(l.seen, k)
			}
		}
		if len(l.seen) >= maxKeys {
			return false
		}
	}
	l.seen[key] = append(recent, now)
	return true
}

func (l *limiter) recent(list []time.Time, now time.Time) []time.Time {
	out := list[:0:0]
	for _, t := range list {
		if now.Sub(t) < l.window && !now.Before(t) {
			out = append(out, t)
		}
	}
	return out
}

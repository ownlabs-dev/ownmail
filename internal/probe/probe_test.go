package probe

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testHost  = "mail.example.com"
	testToken = "0123456789abcdef0123456789abcdef"
)

// pki is a certificate authority with a certificate for testHost (right)
// and one for another name (wrong).
type pki struct {
	roots        *x509.CertPool
	right, wrong tls.Certificate
}

func newPKI(names ...string) pki {
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		panic(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	p := pki{roots: x509.NewCertPool()}
	p.roots.AddCert(ca)
	var out []tls.Certificate
	for i, n := range names {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 2)), Subject: pkix.Name{CommonName: n}, DNSNames: []string{n},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
		if err != nil {
			panic(err)
		}
		out = append(out, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key})
	}
	p.right, p.wrong = out[0], out[1]
	return p
}

// testPKI is trusted by the probe in the tests; otherPKI is not.
var (
	testPKI  = sync.OnceValue(func() pki { return newPKI(testHost, "other.example.com") })
	otherPKI = sync.OnceValue(func() pki { return newPKI(testHost, "other.example.com") })
)

// listen runs serve for every connection to a new local port.
func listen(t *testing.T, serve func(net.Conn)) (int, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var n atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(5 * time.Second))
				serve(c)
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, &n
}

// closedPort is a local port nothing listens on.
func closedPort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return p
}

func readLine(r *bufio.Reader) string {
	l, _ := r.ReadString('\n')
	return strings.TrimRight(l, "\r\n")
}

// smtpServer greets as name and offers STARTTLS with cert when starttls.
func smtpServer(name string, starttls bool, cert tls.Certificate) func(net.Conn) {
	return func(c net.Conn) {
		r := bufio.NewReader(c)
		io.WriteString(c, "220 "+name+" ESMTP ready\r\n")
		for {
			l := strings.ToUpper(readLine(r))
			switch {
			case strings.HasPrefix(l, "EHLO"):
				if starttls {
					io.WriteString(c, "250-"+name+"\r\n250-PIPELINING\r\n250 STARTTLS\r\n")
				} else {
					io.WriteString(c, "250-"+name+"\r\n250 PIPELINING\r\n")
				}
			case l == "STARTTLS":
				io.WriteString(c, "220 go ahead\r\n")
				tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
				if tc.Handshake() == nil {
					readLine(bufio.NewReader(tc))
				}
				return
			default:
				return
			}
		}
	}
}

func tlsServer(cert tls.Certificate, greeting string) func(net.Conn) {
	return func(c net.Conn) {
		tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
		if tc.Handshake() != nil {
			return
		}
		if greeting != "" {
			io.WriteString(tc, greeting+"\r\n")
		}
		readLine(bufio.NewReader(tc))
	}
}

func sieveServer(cert tls.Certificate) func(net.Conn) {
	return func(c net.Conn) {
		io.WriteString(c, "\"IMPLEMENTATION\" \"OwnMail\"\r\n\"SASL\" \"\"\r\n\"STARTTLS\"\r\n\"VERSION\" \"1.0\"\r\nOK \"ready\"\r\n")
		r := bufio.NewReader(c)
		if strings.ToUpper(readLine(r)) != "STARTTLS" {
			return
		}
		io.WriteString(c, "OK \"Begin TLS negotiation now\"\r\n")
		tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
		if tc.Handshake() == nil {
			readLine(bufio.NewReader(tc))
		}
	}
}

type setup struct {
	srv     *Server
	handler http.Handler
	// served is the token the web server answers with ("" for none).
	served atomic.Value
	// mailConns counts connections to the mail ports.
	mailConns []*atomic.Int32
}

// newSetup is a mail server on this machine with its ports at the given
// listeners (0 for a closed port), its web server answering the token.
func newSetup(t *testing.T, ports map[int]func(net.Conn), opts Options) *setup {
	t.Helper()
	ca := testPKI()
	st := &setup{}
	st.served.Store(testToken)
	web := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, _ := st.served.Load().(string)
		if tok == "" || r.URL.Path != TokenPath+tok {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, tok)
	}))
	web.TLS = &tls.Config{Certificates: []tls.Certificate{ca.right}}
	web.StartTLS()
	t.Cleanup(web.Close)
	webPort, _ := strconv.Atoi(web.URL[strings.LastIndex(web.URL, ":")+1:])

	// Ports without a listener are closed ones, never the real ports of
	// this machine.
	mapped := map[int]int{443: webPort}
	for _, p := range Ports {
		if _, ok := ports[p]; !ok && p != 443 {
			mapped[p] = closedPort(t)
		}
	}
	for p, serve := range ports {
		if serve == nil {
			mapped[p] = closedPort(t)
			continue
		}
		port, n := listen(t, serve)
		mapped[p] = port
		st.mailConns = append(st.mailConns, n)
	}
	if opts.Logger == nil {
		opts.Logger = discard()
	}
	st.srv = New(opts)
	st.srv.test.lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	st.srv.test.ports = mapped
	st.srv.test.allowPrivate = true
	st.srv.test.roots = ca.roots
	st.srv.test.dialTimeout = 2 * time.Second
	st.srv.test.portTimeout = 4 * time.Second
	st.handler = st.srv.Handler()
	return st
}

func (st *setup) ask(t *testing.T, body string) (int, Result, ErrorAnswer) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(body))
	req.RemoteAddr = "203.0.113.7:4444"
	rec := httptest.NewRecorder()
	st.handler.ServeHTTP(rec, req)
	var res Result
	var e ErrorAnswer
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
	} else {
		json.Unmarshal(rec.Body.Bytes(), &e)
	}
	return rec.Code, res, e
}

func request(host, token string) string {
	b, _ := json.Marshal(Request{Host: host, Token: token})
	return string(b)
}

func find(res Result, port int, family string) PortCheck {
	for _, c := range res.Checks {
		if c.Port == port && c.Family == family {
			return c
		}
	}
	return PortCheck{}
}

func TestCheckReportsEachPort(t *testing.T) {
	ca := testPKI()
	st := newSetup(t, map[int]func(net.Conn){
		25:   smtpServer(testHost, true, ca.right),
		465:  tlsServer(ca.wrong, "220 "+testHost+" ESMTP"),
		587:  smtpServer(testHost, false, ca.right),
		993:  nil, // closed
		4190: sieveServer(ca.right),
	}, Options{})

	code, res, e := st.ask(t, request("Mail.Example.com.", testToken))
	if code != http.StatusOK {
		t.Fatalf("status %d (%s)", code, e.Error)
	}
	if res.Host != testHost {
		t.Errorf("host %q", res.Host)
	}
	want := map[int]PortCheck{
		25:   {State: Open, Certificate: CertFits},
		465:  {State: Mismatch, Problem: ProblemCertificate, Certificate: CertWrong},
		587:  {State: Mismatch, Problem: ProblemNoStartTLS},
		993:  {State: Closed},
		4190: {State: Open, Certificate: CertFits},
		443:  {State: Open, Certificate: CertFits},
	}
	for port, w := range want {
		got := find(res, port, IPv4)
		w.Port, w.Family = port, IPv4
		if got != w {
			t.Errorf("port %d: got %+v, want %+v", port, got, w)
		}
		if v6 := find(res, port, IPv6); v6.State != NoAddress {
			t.Errorf("port %d over IPv6: %+v, want no address", port, v6)
		}
	}
	if len(res.Checks) != 2*len(Ports) {
		t.Errorf("%d checks, want %d", len(res.Checks), 2*len(Ports))
	}
	// Fixed order: IPv4 first, ports as listed.
	if res.Checks[0].Port != 25 || res.Checks[0].Family != IPv4 || res.Checks[len(Ports)].Family != IPv6 {
		t.Errorf("order: %+v", res.Checks)
	}
}

func TestCheckWrongGreetingAndOtherProgram(t *testing.T) {
	st := newSetup(t, map[int]func(net.Conn){
		25: smtpServer("other.example.net", true, testPKI().right),
		587: func(c net.Conn) {
			io.WriteString(c, "SSH-2.0-OpenSSH_9.6\r\n")
			readLine(bufio.NewReader(c))
		},
		993: func(c net.Conn) {
			// Plain text where TLS is expected.
			io.WriteString(c, "* OK IMAP ready\r\n")
			readLine(bufio.NewReader(c))
		},
	}, Options{})
	code, res, e := st.ask(t, request(testHost, testToken))
	if code != http.StatusOK {
		t.Fatalf("status %d (%s)", code, e.Error)
	}
	if c := find(res, 25, IPv4); c.State != Mismatch || c.Problem != ProblemName || c.Certificate != CertFits {
		t.Errorf("greeting with another name: %+v", c)
	}
	if c := find(res, 587, IPv4); c.State != Mismatch || c.Problem != ProblemOther {
		t.Errorf("another program: %+v", c)
	}
	if c := find(res, 993, IPv4); c.State != Mismatch || c.Problem != ProblemTLS {
		t.Errorf("no TLS: %+v", c)
	}
	// Nothing the servers said is in the answer.
	b, _ := json.Marshal(res)
	for _, s := range []string{"SSH", "OpenSSH", "other.example.net", "IMAP", "ready"} {
		if strings.Contains(string(b), s) {
			t.Errorf("the answer carries %q: %s", s, b)
		}
	}
}

func TestFilteredPort(t *testing.T) {
	st := newSetup(t, nil, Options{})
	webPort := st.srv.test.ports[443]
	st.srv.test.dialTimeout = 200 * time.Millisecond
	st.srv.test.dial = func(ctx context.Context, addr string) (net.Conn, error) {
		if strings.HasSuffix(addr, ":"+strconv.Itoa(webPort)) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		}
		// Dropped: no answer until the time is up.
		<-ctx.Done()
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: ctx.Err()}
	}
	code, res, e := st.ask(t, request(testHost, testToken))
	if code != http.StatusOK {
		t.Fatalf("status %d (%s)", code, e.Error)
	}
	if c := find(res, 25, IPv4); c.State != Filtered {
		t.Errorf("port 25: %+v, want filtered", c)
	}
}

func TestOnlyTheListedPorts(t *testing.T) {
	st := newSetup(t, nil, Options{})
	inner := st.srv.test.ports
	byDialed := map[int]int{}
	for p, q := range inner {
		byDialed[q] = p
	}
	var mu sync.Mutex
	var dialed []int
	st.srv.test.dial = func(ctx context.Context, addr string) (net.Conn, error) {
		ap := netip.MustParseAddrPort(addr)
		mu.Lock()
		dialed = append(dialed, byDialed[int(ap.Port())])
		mu.Unlock()
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}
	// A request cannot name a port.
	if code, _, e := st.ask(t, `{"host":"mail.example.com","token":"`+testToken+`","port":22}`); code != http.StatusBadRequest || e.Error != ErrInvalid {
		t.Errorf("a request with a port: %d %q", code, e.Error)
	}
	if code, _, e := st.ask(t, request(testHost, testToken)); code != http.StatusOK {
		t.Fatalf("status %d (%s)", code, e.Error)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(dialed) == 0 {
		t.Fatal("nothing dialed")
	}
	for _, p := range dialed {
		if !slices.Contains(Ports, p) {
			t.Errorf("dialed port %d, not in %v", p, Ports)
		}
	}
}

func TestTokenRefused(t *testing.T) {
	var conns atomic.Int32
	count := func(c net.Conn) { conns.Add(1); smtpServer(testHost, true, testPKI().right)(c) }
	for _, tc := range []struct {
		name  string
		serve string
	}{
		{"not served", ""},
		{"another token", "ffffffffffffffffffffffffffffffff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newSetup(t, map[int]func(net.Conn){25: count, 587: count}, Options{})
			st.served.Store(tc.serve)
			code, _, e := st.ask(t, request(testHost, testToken))
			if code != http.StatusForbidden || e.Error != ErrToken {
				t.Errorf("got %d %q, want 403 %q", code, e.Error, ErrToken)
			}
			if n := conns.Load(); n != 0 {
				t.Errorf("%d connections to mail ports before the token was fetched", n)
			}
		})
	}
}

func TestTokenNeedsFittingCertificate(t *testing.T) {
	st := newSetup(t, nil, Options{})
	// Another CA: the web server's certificate is not trusted.
	st.srv.test.roots = otherPKI().roots
	if code, _, e := st.ask(t, request(testHost, testToken)); code != http.StatusForbidden || e.Error != ErrToken {
		t.Errorf("got %d %q", code, e.Error)
	}
}

func TestTokenNoRedirect(t *testing.T) {
	st := newSetup(t, nil, Options{})
	web := httptest.NewUnstartedServer(http.RedirectHandler("https://elsewhere.example.org/", http.StatusFound))
	web.TLS = &tls.Config{Certificates: []tls.Certificate{testPKI().right}}
	web.StartTLS()
	defer web.Close()
	st.srv.test.ports[443], _ = strconv.Atoi(web.URL[strings.LastIndex(web.URL, ":")+1:])
	if code, _, e := st.ask(t, request(testHost, testToken)); code != http.StatusForbidden || e.Error != ErrToken {
		t.Errorf("got %d %q", code, e.Error)
	}
}

func TestPrivateAddressesRefused(t *testing.T) {
	st := newSetup(t, nil, Options{PerHost: 100})
	st.srv.test.allowPrivate = false
	for _, a := range []string{"127.0.0.1", "10.1.2.3", "192.168.1.1", "::1", "fe80::1", "100.64.0.1", "fd00::1"} {
		st.srv.test.lookup = func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr(a)}, nil
		}
		if code, _, e := st.ask(t, request(testHost, testToken)); code != http.StatusUnprocessableEntity || e.Error != ErrNoAddress {
			t.Errorf("%s: got %d %q", a, code, e.Error)
		}
	}
}

func TestInvalidRequests(t *testing.T) {
	st := newSetup(t, nil, Options{})
	for _, body := range []string{
		``,
		`not json`,
		request("192.0.2.1", testToken),
		request("[::1]", testToken),
		request("localhost", testToken),
		request("mail.example.com:25", testToken),
		request("mail_example.com", testToken),
		request("mail.123", testToken),
		request("-mail.example.com", testToken),
		request(strings.Repeat("a", 64)+".example.com", testToken),
		request(testHost, "short"),
		request(testHost, strings.ToUpper(testToken)),
		request(testHost, testToken) + request(testHost, testToken),
		`{"host":"mail.example.com","token":"` + testToken + `","x":"` + strings.Repeat("a", 2000) + `"}`,
	} {
		if code, _, e := st.ask(t, body); code != http.StatusBadRequest || e.Error != ErrInvalid {
			t.Errorf("%.60q: got %d %q", body, code, e.Error)
		}
	}
	rec := httptest.NewRecorder()
	st.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, Path, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}

func TestRateLimits(t *testing.T) {
	t.Run("per host", func(t *testing.T) {
		st := newSetup(t, nil, Options{PerHost: 2, PerRequester: 100})
		st.served.Store("")
		for i := range 2 {
			if code, _, _ := st.ask(t, request(testHost, testToken)); code != http.StatusForbidden {
				t.Fatalf("request %d: %d", i, code)
			}
		}
		if code, _, e := st.ask(t, request(testHost, testToken)); code != http.StatusTooManyRequests || e.Error != ErrTooMany {
			t.Errorf("third request: %d %q", code, e.Error)
		}
		// Another host is still allowed.
		if code, _, _ := st.ask(t, request("mail.example.org", testToken)); code == http.StatusTooManyRequests {
			t.Error("another host refused")
		}
		// After the window, again.
		st.srv.now = func() time.Time { return time.Now().Add(Window + time.Minute) }
		if code, _, _ := st.ask(t, request(testHost, testToken)); code == http.StatusTooManyRequests {
			t.Error("refused after the window")
		}
	})
	t.Run("per requester", func(t *testing.T) {
		st := newSetup(t, nil, Options{PerHost: 100, PerRequester: 1})
		st.served.Store("")
		st.ask(t, request(testHost, testToken))
		if code, _, _ := st.ask(t, request("mail.example.org", testToken)); code != http.StatusTooManyRequests {
			t.Errorf("second request from the same address: %d", code)
		}
	})
	t.Run("busy", func(t *testing.T) {
		st := newSetup(t, nil, Options{MaxRunning: 1})
		st.srv.running <- struct{}{}
		if code, _, e := st.ask(t, request(testHost, testToken)); code != http.StatusServiceUnavailable || e.Error != ErrBusy {
			t.Errorf("got %d %q", code, e.Error)
		}
	})
}

func TestClientIPBehindProxy(t *testing.T) {
	s := New(Options{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}, Logger: discard()})
	r := httptest.NewRequest(http.MethodPost, Path, nil)
	r.RemoteAddr = "10.0.0.2:1234"
	r.Header.Set("X-Forwarded-For", "198.51.100.9, 203.0.113.5")
	if got := s.clientIP(r); got.String() != "203.0.113.5" {
		t.Errorf("behind a trusted proxy: %s", got)
	}
	r.RemoteAddr = "203.0.113.1:1234"
	if got := s.clientIP(r); got.String() != "203.0.113.1" {
		t.Errorf("not trusted: %s", got)
	}
	if k := requesterKey(netip.MustParseAddr("2001:db8:1:2:3:4:5:6")); k != "2001:db8:1:2::/64" {
		t.Errorf("IPv6 key %s", k)
	}
}

func TestLimiterKeepsFewKeys(t *testing.T) {
	l := newLimiter(1, time.Hour)
	now := time.Now()
	for i := range maxKeys {
		l.allow(strconv.Itoa(i), now)
	}
	if l.allow("one more", now) {
		t.Error("a new key was let in while the map is full of counting keys")
	}
	if !l.allow("later", now.Add(2*time.Hour)) {
		t.Error("old keys were not dropped")
	}
}

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

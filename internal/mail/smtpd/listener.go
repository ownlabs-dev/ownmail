package smtpd

import (
	"crypto/tls"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// limitListener accepts connections and refuses (with a 421 line) those
// over the limit per client or in total, before any SMTP code runs. A
// client is one IPv4 address or one IPv6 /64 (the usual size of one
// customer's network; counting each address would let one network take
// every slot).
type limitListener struct {
	net.Listener
	perIP atomic.Int64
	total int
	idle  time.Duration
	// first is how long after connecting reads start to fail, unless the
	// protocol code moves that with SetLifetime; max is how long a
	// connection may last at all, which nothing moves. 0 means no limit.
	first, max atomic.Int64

	// refusal is written to refused connections; "" closes them silently
	// (for ports with implicit TLS, where plain text means nothing).
	refusal string

	// trusted tells whether a connection comes from an incoming relay
	// (#180): it is not counted per client, as one relay hands on the mail
	// of many senders. nil: none is. relayOnly refuses every other
	// connection with relayRefusal (the port for relays).
	trusted   func(net.Addr) bool
	relayOnly bool

	mu    sync.Mutex
	count int
	byIP  map[string]int
}

func newLimitListener(l net.Listener, perIP, total int, idle time.Duration) *limitListener {
	ll := &limitListener{Listener: l, total: total, idle: idle, byIP: map[string]int{},
		refusal: "421 4.7.0 Too many connections, try again later\r\n"}
	ll.perIP.Store(int64(perIP))
	return ll
}

// LimitListener limits connections per IP address and in total for the
// other listeners of the mail service (IMAP, submission).
type LimitListener struct{ *limitListener }

// NewLimitListener wraps l. Connections over the limits get refusal (may
// be "") and are closed before any protocol code runs. idle > 0 applies an
// idle timeout to every read.
func NewLimitListener(l net.Listener, perIP, total int, idle time.Duration, refusal string) LimitListener {
	ll := newLimitListener(l, perIP, total, idle)
	ll.refusal = refusal
	return LimitListener{ll}
}

// SetLifetimes bounds new connections: reads fail first after connecting
// unless the protocol code moves that with SetLifetime (after sign-in,
// say), and max after connecting in any case. 0 means no limit.
func (l LimitListener) SetLifetimes(first, max time.Duration) { l.setLifetimes(first, max) }

func (l *limitListener) setLifetimes(first, max time.Duration) {
	l.first.Store(int64(first))
	l.max.Store(int64(max))
}

// SetPerIP changes the limit per client (IPv4 address, IPv6 /64) for new
// connections.
func (l LimitListener) SetPerIP(n int) { l.perIP.Store(int64(n)) }

// Accept returns the next connection within the limits. Refused
// connections are answered and closed here.
func (l *limitListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		relay := l.trusted != nil && l.trusted(c.RemoteAddr())
		if l.relayOnly && !relay {
			go refuse(c, relayRefusal)
			continue
		}
		ip := clientKey(c.RemoteAddr())
		if relay {
			ip = "" // not counted per client
		}
		l.mu.Lock()
		ok := l.count < l.total && (ip == "" || int64(l.byIP[ip]) < l.perIP.Load())
		if ok {
			l.count++
			if ip != "" {
				l.byIP[ip]++
			}
		}
		l.mu.Unlock()
		if !ok {
			go refuse(c, l.refusal)
			continue
		}
		lc := &limitConn{Conn: c, l: l, ip: ip, idle: l.idle}
		now := time.Now()
		if d := time.Duration(l.first.Load()); d > 0 {
			lc.end = now.Add(d)
		}
		if d := time.Duration(l.max.Load()); d > 0 {
			lc.hardEnd = now.Add(d)
		}
		return lc, nil
	}
}

func (l *limitListener) release(ip string) {
	l.mu.Lock()
	l.count--
	if ip != "" {
		if l.byIP[ip]--; l.byIP[ip] <= 0 {
			delete(l.byIP, ip)
		}
	}
	l.mu.Unlock()
}

// relayRefusal answers connections to the port for relays from anyone
// else.
const relayRefusal = "554 5.7.1 This port accepts mail only from the relays of this server\r\n"

// refuse writes one line and closes, without waiting long for a client that
// does not read.
func refuse(c net.Conn, line string) {
	if line == "" {
		c.Close()
		return
	}
	c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	c.Write([]byte(line))
	c.Close()
}

// clientKey is what the limit per client counts: the IPv4 address, or the
// /64 of an IPv6 address.
func clientKey(a net.Addr) string {
	h := hostOf(a)
	ip, err := netip.ParseAddr(h)
	if err != nil {
		return h
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return ip.String()
	}
	return netip.PrefixFrom(ip, 64).Masked().String()
}

func hostOf(a net.Addr) string {
	if t, ok := a.(*net.TCPAddr); ok {
		return t.IP.String()
	}
	h, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return h
}

// limitConn frees its slot on Close and applies an idle timeout to every
// read: a client may take long in total (a large message on a slow line)
// but may not stall. go-smtp's own ReadTimeout is absolute per command and
// would cut off a slow DATA transfer, so it stays unset.
//
// Two ends bound how long the connection may last, whatever is read: end,
// which the protocol code moves with SetLifetime (sign-in, the start of a
// transaction), and hardEnd, which nothing moves. Neither reads nor read
// deadlines set by the protocol code extend them, so a client sending a
// byte now and then cannot hold its slot for ever.
type limitConn struct {
	net.Conn
	l    *limitListener
	ip   string
	idle time.Duration
	once sync.Once

	mu      sync.Mutex
	asked   time.Time // read deadline set by the protocol code
	end     time.Time // zero: none
	hardEnd time.Time // zero: none
}

// deadline is the earliest of the protocol code's read deadline, the idle
// timeout and the end of the lifetime.
func (c *limitConn) deadline() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.asked
	if c.idle > 0 {
		d = earlier(d, time.Now().Add(c.idle))
	}
	d = earlier(d, c.end)
	return earlier(d, c.hardEnd)
}

// earlier returns the earlier of two deadlines; the zero time means none.
func earlier(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

func (c *limitConn) Read(b []byte) (int, error) {
	c.Conn.SetReadDeadline(c.deadline())
	return c.Conn.Read(b)
}

func (c *limitConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.asked = t
	c.mu.Unlock()
	return c.Conn.SetReadDeadline(c.deadline())
}

func (c *limitConn) SetDeadline(t time.Time) error {
	if err := c.Conn.SetWriteDeadline(t); err != nil {
		return err
	}
	return c.SetReadDeadline(t)
}

func (c *limitConn) setLifetime(d time.Duration) {
	c.mu.Lock()
	c.end = time.Time{}
	if d > 0 {
		c.end = time.Now().Add(d)
	}
	c.mu.Unlock()
	c.Conn.SetReadDeadline(c.deadline())
}

// SetLifetime makes reads on c fail d from now; 0 removes that limit (the
// listener's maximum still holds). c is a connection from a LimitListener (or from the SMTP
// servers), also inside TLS; other connections are left alone and false
// is returned.
func SetLifetime(c net.Conn, d time.Duration) bool {
	for {
		switch t := c.(type) {
		case *limitConn:
			t.setLifetime(d)
			return true
		case *tls.Conn:
			c = t.NetConn()
		default:
			return false
		}
	}
}

func (c *limitConn) Close() error {
	c.once.Do(func() { c.l.release(c.ip) })
	return c.Conn.Close()
}

// chanListener hands connections from the accept loop to one go-smtp
// server generation.
type chanListener struct {
	addr   net.Addr
	ch     chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newChanListener(addr net.Addr) *chanListener {
	return &chanListener{addr: addr, ch: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

// deliver hands c to the server; false if the listener was closed.
func (l *chanListener) deliver(c net.Conn) bool {
	select {
	case l.ch <- c:
		return true
	case <-l.closed:
		return false
	}
}

func (l *chanListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *chanListener) Addr() net.Addr { return l.addr }

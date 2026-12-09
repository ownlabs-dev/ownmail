// Package queue delivers outgoing mail: messages are kept durably in the
// storage (rows in mail.db, files under queue/), delivered per recipient
// domain to its MX hosts by preference on port 25, retried on temporary
// failures (5 min, 15 min, 30 min, 1 h, 2 h, then every 4 h, for at most
// 5 days) and bounced to the sender's mailbox with a delivery status
// notification on permanent failure or when giving up. A message with the
// null sender is never bounced.
//
// STARTTLS is used whenever the receiving server offers it; its
// certificate is not checked (opportunistic TLS, RFC 7435). When the TLS
// handshake itself fails, the same host is tried once more without TLS.
//
// Outgoing connections use IPv4 unless Options.IPv6 is set: a server's
// IPv6 address often has no reverse DNS entry naming the mail host, and
// receivers refuse such mail. The panel decides later whether IPv6 is
// safe to use.
//
// Only public addresses are connected to: an MX pointing at loopback, a
// private or link-local network or another special range would let anyone
// who can send mail make the server open port 25 inside its own network.
// Mail to a domain whose mail servers all have such addresses fails for
// good. Options.AllowPrivate lifts this for tests.
package queue

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/netcheck"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Resolver looks up mail servers and addresses; *net.Resolver is one.
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// Defaults for Options.
var (
	DefaultSchedule = []time.Duration{5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour}
)

const (
	DefaultGiveUp  = 5 * 24 * time.Hour
	DefaultWorkers = 8
	DefaultTimeout = 5 * time.Minute
	// connLimit bounds one connection to a receiving server in total.
	connLimit = 30 * time.Minute
	// dueBatch is how many messages one dispatch round looks at.
	dueBatch = 200
	// claimLease is how long a delivery attempt holds its recipients;
	// should it never finish (crash), they are due again after it.
	claimLease = connLimit
)

// Options configure a Queue.
type Options struct {
	Store *storage.Store
	// Directory returns the current configuration view (host name for
	// EHLO and bounces, mailboxes that receive bounces).
	Directory func() *directory.Directory
	// Resolver: nil means net.DefaultResolver.
	Resolver Resolver
	// Dial connects to a receiving server; nil means a net.Dialer with a
	// 30 s timeout. network is "tcp4" or "tcp6".
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// Port of receiving servers; "" means "25".
	Port string
	// IPv6 allows connections over IPv6 (tried before IPv4 then).
	IPv6 bool
	// AllowPrivate lets the queue connect to loopback, private and other
	// non-public addresses (tests and test networks only).
	AllowPrivate bool
	// Workers bounds concurrent deliveries; 0 means DefaultWorkers.
	Workers int
	// Schedule is the delay after the 1st, 2nd, ... failed attempt; the
	// last entry repeats. Nil means DefaultSchedule.
	Schedule []time.Duration
	// GiveUp is how long a message is tried; 0 means DefaultGiveUp.
	GiveUp time.Duration
	// Timeout per SMTP command; 0 means DefaultTimeout.
	Timeout time.Duration
	// Now is the clock (tests); nil means time.Now.
	Now func() time.Time
	// Event records an event for the panel; nil drops them.
	Event func(config.Event)
	// RelayRootCAs are the certificate authorities a relay's certificate
	// is checked against; nil means the system's (tests set their own).
	RelayRootCAs *x509.CertPool
	// ReturnTo maps the envelope sender of a message without a local
	// mailbox (forwarded mail with an SRS sender) to the original sender a
	// bounce is sent to over the internet; nil, or false, sends none.
	ReturnTo func(sender string) (string, bool)
	Logger   *slog.Logger

	// implicitTLSPort is the relay port that starts with TLS; 0 means
	// config.RelayImplicitTLSPort (tests cannot listen there).
	implicitTLSPort int
}

// Queue is the outbound queue. Call Start to deliver in the background.
type Queue struct {
	opts Options
	log  *slog.Logger

	kick chan struct{}
	sem  chan struct{}

	mu       sync.Mutex
	inflight map[groupKey]bool
	// busy counts running deliveries per recipient domain, down holds
	// until when a domain's servers are taken to be unreachable
	// (domains.go).
	busy map[string]int
	down map[string]time.Time
	// running counts running deliveries per message; failures collects
	// their failed recipients until the last one ends and sends a single
	// bounce for all of them.
	running  map[string]int
	failures map[string][]Failure
	stopping bool
	started  bool
	wg       sync.WaitGroup // workers
	loopDone chan struct{}
	stop     chan struct{}

	// workCtx ends deliveries that do not finish within the shutdown
	// grace time; they are retried after the next start.
	workCtx    context.Context
	cancelWork context.CancelFunc
}

type groupKey struct {
	id     string
	domain string
}

// New returns a queue.
func New(opts Options) *Queue {
	if opts.Resolver == nil {
		opts.Resolver = net.DefaultResolver
	}
	if opts.Dial == nil {
		d := &net.Dialer{Timeout: 30 * time.Second}
		opts.Dial = d.DialContext
	}
	if opts.Port == "" {
		opts.Port = "25"
	}
	if opts.Workers <= 0 {
		opts.Workers = DefaultWorkers
	}
	if len(opts.Schedule) == 0 {
		opts.Schedule = DefaultSchedule
	}
	if opts.GiveUp <= 0 {
		opts.GiveUp = DefaultGiveUp
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Queue{
		opts: opts, log: opts.Logger,
		kick:     make(chan struct{}, 1),
		sem:      make(chan struct{}, opts.Workers),
		inflight: map[groupKey]bool{},
		busy:     map[string]int{},
		down:     map[string]time.Time{},
		running:  map[string]int{},
		failures: map[string][]Failure{},
		stop:     make(chan struct{}),
		loopDone: make(chan struct{}),
		workCtx:  ctx, cancelWork: cancel,
	}
}

func (q *Queue) now() time.Time { return q.opts.Now() }

// Enqueue stores a message for delivery to external recipients. sender is
// the envelope sender ("" for the null sender), storageID the local
// mailbox that receives bounces ("" for none). It returns once the message
// is durable.
func (q *Queue) Enqueue(ctx context.Context, r io.Reader, sender, storageID string, rcpts []string) error {
	m := storage.QueuedMessage{Sender: config.EnvelopeAddress(sender), StorageID: storageID, Created: q.now()}
	for _, a := range rcpts {
		// An internationalized domain goes out as its A-label (RFC 6531
		// 3.2): MX lookup, RCPT and grouping by domain use it.
		a = config.EnvelopeAddress(a)
		_, d, ok := config.SplitAddress(a)
		if !ok {
			return fmt.Errorf("invalid recipient %q", a)
		}
		m.Rcpts = append(m.Rcpts, storage.QueuedRcpt{Address: a, Domain: strings.ToLower(d)})
	}
	id, err := q.opts.Store.Enqueue(ctx, r, m)
	if err != nil {
		return err
	}
	q.log.Info("mail queue: queued", "queue_id", id, "domains", rcptDomains(m.Rcpts), "recipients", len(m.Rcpts))
	q.Kick()
	return nil
}

// Len is the number of messages waiting.
func (q *Queue) Len(ctx context.Context) (int, error) { return q.opts.Store.QueueLength(ctx) }

// Oldest is when the oldest message still waiting was queued; zero when
// nothing waits.
func (q *Queue) Oldest(ctx context.Context) (time.Time, error) { return q.opts.Store.QueueOldest(ctx) }

// Kick makes the queue look for due messages now.
func (q *Queue) Kick() {
	select {
	case q.kick <- struct{}{}:
	default:
	}
}

// Start delivers in the background until Shutdown.
func (q *Queue) Start() {
	q.mu.Lock()
	if q.started || q.stopping {
		q.mu.Unlock()
		return
	}
	q.started = true
	q.mu.Unlock()
	go q.loop()
}

// pollEvery bounds the wait between looks at the queue, so a changed
// clock or a missed kick never delays mail for long.
const pollEvery = time.Minute

func (q *Queue) loop() {
	defer close(q.loopDone)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		q.dispatch()
		wait := pollEvery
		if next, ok, err := q.opts.Store.QueueNext(context.Background()); err != nil {
			q.log.Error("mail queue: next", "err", err)
		} else if ok {
			wait = min(max(next.Sub(q.now()), time.Second), pollEvery)
		}
		timer.Reset(wait)
		select {
		case <-q.stop:
			return
		case <-q.kick:
		case <-timer.C:
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}
}

// dispatch starts a worker for every due (message, domain) that is not
// being delivered, as long as workers are free and the domain has fewer
// than domainParallel deliveries running. The groups of one message are
// taken in one go, so their failures end up in one bounce (finish). It
// returns how many it started.
func (q *Queue) dispatch() int {
	msgs, err := q.opts.Store.QueueDue(context.Background(), q.now(), dueBatch)
	if err != nil {
		q.log.Error("mail queue: due", "err", err)
		return 0
	}
	started := 0
	for _, m := range msgs {
		groups := map[string][]storage.QueuedRcpt{}
		var order []string
		for _, r := range m.Rcpts {
			if _, ok := groups[r.Domain]; !ok {
				order = append(order, r.Domain)
			}
			groups[r.Domain] = append(groups[r.Domain], r)
		}
		var start []string
		full := false
		q.mu.Lock()
		for _, d := range order {
			key := groupKey{m.ID, d}
			if q.stopping || q.inflight[key] || q.busy[d] >= domainParallel {
				continue
			}
			select {
			case q.sem <- struct{}{}:
			default:
				full = true
			}
			if full {
				break
			}
			q.inflight[key] = true
			q.busy[d]++
			q.running[m.ID]++
			q.wg.Add(1)
			start = append(start, d)
		}
		q.mu.Unlock()
		for _, d := range start {
			started++
			go q.work(groupKey{m.ID, d}, m, groups[d])
		}
		if full {
			return started // all workers busy; a finishing one kicks
		}
	}
	return started
}

// Flush delivers everything that is due now and waits for it (tests and
// tools; do not combine with Start).
func (q *Queue) Flush() {
	for q.dispatch() > 0 {
		q.wg.Wait()
	}
	q.wg.Wait()
}

// Shutdown stops taking up new deliveries and waits for running ones until
// ctx ends; those still running then are cancelled and retried after the
// next start.
func (q *Queue) Shutdown(ctx context.Context) error {
	q.mu.Lock()
	if q.stopping {
		q.mu.Unlock()
		return nil
	}
	q.stopping = true
	started := q.started
	q.mu.Unlock()
	close(q.stop)
	if started {
		<-q.loopDone
	}
	done := make(chan struct{})
	go func() { q.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		q.cancelWork()
		<-done
	}
	q.cancelWork()
	return nil
}

// outcome of one recipient in one attempt.
type outcome int

const (
	delivered outcome = iota
	temporary
	permanent
	// deferred: not tried, the domain's servers could not be reached a
	// moment ago (domains.go); due again at until.
	deferred
)

type result struct {
	outcome outcome
	// status is the enhanced status code (e.g. "5.1.1"); diag the reply
	// of the receiving server or what went wrong, for bounces and logs.
	status string
	diag   string
	until  time.Time
}

func (q *Queue) work(key groupKey, m storage.QueuedMessage, rcpts []storage.QueuedRcpt) {
	var failed []Failure
	defer func() {
		q.finish(key, m, failed)
		<-q.sem
		q.wg.Done()
		q.Kick()
	}()
	failed = q.attempt(key, m, rcpts)
}

// attempt delivers m to rcpts at key.domain once, saves the outcome and
// returns the recipients that failed for good.
func (q *Queue) attempt(key groupKey, m storage.QueuedMessage, rcpts []storage.QueuedRcpt) []Failure {
	ctx := q.workCtx
	// Claim the recipients first: the list may be stale (another attempt
	// finished after it was read), and a recipient must never be
	// delivered by two attempts.
	ids := make([]string, len(rcpts))
	for i, r := range rcpts {
		ids[i] = r.ID
	}
	claimed, err := q.opts.Store.QueueClaim(context.Background(), ids, q.now(), q.now().Add(claimLease))
	if err != nil {
		q.log.Error("mail queue: claim", "queue_id", m.ID, "domain", key.domain, "err", err)
		return nil
	}
	rcpts = slices.DeleteFunc(rcpts, func(r storage.QueuedRcpt) bool { return !slices.Contains(claimed, r.ID) })
	if len(rcpts) == 0 {
		return nil
	}
	results := q.deliverDomain(ctx, m, key.domain, rcpts)
	// Shutting down: a recipient the attempt did not finish for is given
	// back as it was, so it is tried again right after the next start.
	// Delivered and permanently refused ones are saved as such: they must
	// not be delivered again.
	stopped := ctx.Err() != nil
	now := q.now()
	deadline := m.Created.Add(q.opts.GiveUp)
	var failed []Failure
	ok, postponed := 0, 0
	var lastDiag string
	var nextTry time.Time
	for i := range rcpts {
		r := &rcpts[i]
		res := results[i]
		if stopped && res.outcome == temporary {
			continue // the row as claimed from: due again
		}
		if res.outcome == deferred {
			// Not an attempt: attempts and the last error stay.
			if !now.Before(deadline) {
				diag := r.LastError
				if diag == "" {
					diag = res.diag
				}
				r.State = storage.RcptFailed
				failed = append(failed, Failure{Recipient: r.Address, Status: "4.4.7",
					Diagnostic: "gave up after " + humanDur(q.opts.GiveUp) + ": " + diag})
				continue
			}
			r.NextTry = res.until
			if r.NextTry.After(deadline) {
				r.NextTry = deadline
			}
			continue
		}
		r.Attempts++
		r.LastError = truncate(res.diag, 500)
		switch res.outcome {
		case delivered:
			r.State = storage.RcptDelivered
			ok++
		case permanent:
			r.State = storage.RcptFailed
			failed = append(failed, Failure{Recipient: r.Address, Status: res.status, Diagnostic: res.diag})
		case temporary:
			if !now.Before(deadline) {
				r.State = storage.RcptFailed
				failed = append(failed, Failure{Recipient: r.Address, Status: "4.4.7",
					Diagnostic: "gave up after " + humanDur(q.opts.GiveUp) + ": " + res.diag})
				continue
			}
			next := now.Add(q.delay(r.Attempts))
			if next.After(deadline) {
				next = deadline
			}
			r.NextTry = next
			postponed++
			lastDiag, nextTry = res.diag, next
		}
	}
	if postponed > 0 {
		q.log.Info("mail queue: deferred", "queue_id", m.ID, "domain", key.domain, "recipients", postponed,
			"next_try", nextTry.UTC().Format(time.RFC3339), "err", truncate(lastDiag, 200))
	}
	q.opts.Store.CountTraffic(storage.TrafficSent, ok)
	if ok > 0 {
		q.log.Info("mail queue: delivered", "queue_id", m.ID, "domain", key.domain, "recipients", ok)
	}
	// Save the outcome before bouncing: a crash in between may lose a
	// bounce, but can never send the same one again and again.
	if err := q.opts.Store.QueueUpdate(context.Background(), rcpts); err != nil {
		q.log.Error("mail queue: update", "queue_id", m.ID, "domain", key.domain, "err", err)
		return nil
	}
	return failed
}

// finish ends the delivery key of m. The last running delivery of m sends
// one bounce for the failures of all of them (those of this round: the
// groups of a message start together) and removes m when it is done.
// The outcome is saved before (attempt), so a crash in between may lose a
// bounce, but never sends one twice.
func (q *Queue) finish(key groupKey, m storage.QueuedMessage, failed []Failure) {
	q.mu.Lock()
	delete(q.inflight, key)
	if q.busy[key.domain] <= 1 {
		delete(q.busy, key.domain)
	} else {
		q.busy[key.domain]--
	}
	all := append(q.failures[key.id], failed...)
	last := q.running[key.id] <= 1
	if last {
		delete(q.running, key.id)
		delete(q.failures, key.id)
	} else {
		q.running[key.id]--
		if len(all) > 0 {
			q.failures[key.id] = all
		}
	}
	q.mu.Unlock()
	if !last {
		return
	}
	if len(all) > 0 {
		q.bounce(context.Background(), m, all)
	}
	if _, err := q.opts.Store.QueueRemoveIfDone(context.Background(), m.ID); err != nil {
		q.log.Error("mail queue: remove", "queue_id", m.ID, "err", err)
	}
}

func (q *Queue) delay(attempts int) time.Duration {
	i := min(attempts-1, len(q.opts.Schedule)-1)
	return q.opts.Schedule[max(i, 0)]
}

// deliverDomain tries the MX hosts of domain in order and returns one
// result per recipient.
func (q *Queue) deliverDomain(ctx context.Context, m storage.QueuedMessage, domain string, rcpts []storage.QueuedRcpt) []result {
	all := func(r result) []result {
		out := make([]result, len(rcpts))
		for i := range out {
			out[i] = r
		}
		return out
	}
	if relay := relayFor(q.opts.Directory(), m); relay != nil {
		return q.deliverRelay(ctx, *relay, m, rcpts)
	}
	if until, down := q.domainDown(domain); down {
		return all(result{outcome: deferred, until: until, status: "4.4.1",
			diag: "no mail server of " + domain + " could be reached"})
	}
	hosts, res := q.mxHosts(ctx, domain)
	if res != nil {
		return all(*res)
	}
	last := result{outcome: temporary, status: "4.4.4", diag: "no mail server of " + domain + " could be reached"}
	private := 0
	tried, unreachable := 0, 0
	for _, host := range hosts {
		ips, err := q.addresses(ctx, host)
		if errors.Is(err, errNotPublic) {
			private++
			continue
		}
		if err != nil {
			last = result{outcome: temporary, status: "4.4.3", diag: err.Error()}
			continue
		}
		for _, ip := range ips {
			if ctx.Err() != nil {
				return all(result{outcome: temporary, status: "4.3.2", diag: "shutting down"})
			}
			results, err := q.tryAddr(ctx, host, ip, m, rcpts)
			if err == nil {
				q.setDomainDown(domain, false)
				return results
			}
			tried++
			if _, ok := errors.AsType[*errDial](err); ok {
				unreachable++
			}
			// The host refused or failed before the transaction: the next
			// one may do better. Only if the last one refused for good is
			// the message bounced.
			last = classify(err)
			q.log.Info("mail queue: host failed", "queue_id", m.ID, "domain", domain, "host", host, "addr", ip.String(), "err", truncate(last.diag, 200))
		}
	}
	if private == len(hosts) {
		return all(result{outcome: permanent, status: "5.4.4",
			diag: "the mail servers of " + domain + " have only private or local addresses"})
	}
	if tried > 0 && unreachable == tried && ctx.Err() == nil {
		q.setDomainDown(domain, true)
		q.log.Info("mail queue: mail servers unreachable, holding mail for a while", "domain", domain, "for", domainDownFor.String())
	}
	return all(last)
}

// mxHosts returns the hosts to try for domain in order, or a result for
// every recipient when there are none.
func (q *Queue) mxHosts(ctx context.Context, domain string) ([]string, *result) {
	lctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	mxs, err := q.opts.Resolver.LookupMX(lctx, domain)
	var de *net.DNSError
	switch {
	case err != nil && !(errors.As(err, &de) && de.IsNotFound):
		return nil, &result{outcome: temporary, status: "4.4.3", diag: "looking up the mail servers of " + domain + " failed"}
	case err != nil || len(mxs) == 0:
		// No MX: the domain itself is the mail server (implicit MX), if it
		// has an address.
		_, aerr := q.opts.Resolver.LookupIPAddr(lctx, domain)
		if aerr != nil {
			if errors.As(aerr, &de) && de.IsNotFound {
				return nil, &result{outcome: permanent, status: "5.1.2", diag: "the domain " + domain + " has no mail server"}
			}
			return nil, &result{outcome: temporary, status: "4.4.3", diag: "looking up " + domain + " failed"}
		}
		return []string{domain}, nil
	}
	if len(mxs) == 1 && (mxs[0].Host == "." || mxs[0].Host == "") {
		return nil, &result{outcome: permanent, status: "5.1.10", diag: "the domain " + domain + " does not accept mail (null MX)"}
	}
	sort.SliceStable(mxs, func(i, j int) bool { return mxs[i].Pref < mxs[j].Pref })
	var hosts []string
	for _, mx := range mxs {
		h := strings.TrimSuffix(mx.Host, ".")
		if h != "" {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 {
		return nil, &result{outcome: permanent, status: "5.1.10", diag: "the domain " + domain + " does not accept mail (null MX)"}
	}
	return hosts, nil
}

// public tells whether the queue may connect to ip (see netcheck.Public).
var public = netcheck.Public

// errNotPublic: a host has addresses, but none the queue may connect to.
var errNotPublic = errors.New("only private or local addresses")

// addresses returns the addresses of host to connect to: IPv4 only, or
// IPv6 first and then IPv4 when IPv6 is allowed. Non-public addresses are
// left out (unless AllowPrivate); errNotPublic when none is left.
func (q *Queue) addresses(ctx context.Context, host string) ([]net.IP, error) {
	var addrs []net.IPAddr
	if ip := net.ParseIP(host); ip != nil {
		addrs = []net.IPAddr{{IP: ip}}
	} else {
		lctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		var err error
		addrs, err = q.opts.Resolver.LookupIPAddr(lctx, host)
		if err != nil {
			return nil, fmt.Errorf("looking up the address of %s failed", host)
		}
	}
	if !q.opts.AllowPrivate {
		n := len(addrs)
		addrs = slices.DeleteFunc(slices.Clone(addrs), func(a net.IPAddr) bool { return !public(a.IP) })
		if n > 0 && len(addrs) == 0 {
			q.log.Warn("mail queue: mail server has only private or local addresses", "host", host)
			return nil, errNotPublic
		}
	}
	var v4, v6 []net.IP
	for _, a := range addrs {
		if a.IP.To4() != nil {
			v4 = append(v4, a.IP)
		} else if q.opts.IPv6 {
			v6 = append(v6, a.IP)
		}
	}
	out := append(v6, v4...)
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no IPv4 address (sending over IPv6 is off)", host)
	}
	if len(out) > 5 {
		out = out[:5]
	}
	return out, nil
}

func humanDur(d time.Duration) string {
	if d >= 24*time.Hour && d%(24*time.Hour) == 0 {
		return fmt.Sprintf("%d days", d/(24*time.Hour))
	}
	return d.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

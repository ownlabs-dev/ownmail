package queue

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownmail/internal/mail/auth"
	"github.com/ownlabs-dev/ownmail/internal/mail/config"
	"github.com/ownlabs-dev/ownmail/internal/mail/directory"
	"github.com/ownlabs-dev/ownmail/internal/mail/storage"
)

// Sending through a relay (config.Relay): every message for other servers
// goes to the relay instead of the recipients' MX hosts. The connection is
// always encrypted with a checked certificate (no fallback to plain text,
// unlike opportunistic TLS to MX hosts), and the service signs in when a
// user name is set. A relay that cannot be reached, refuses the sign-in or
// fails before the transaction is a temporary failure: the message is
// tried again, as with an unreachable MX, until GiveUp. What the relay
// answers to MAIL, RCPT and DATA counts like an MX's answer.

// relayFor is the relay m goes through, nil for direct delivery: the
// relay of the domain m comes from (#179), else the server's. Which domain
// that is, the directory decides as for the admin queue (the mailbox's,
// else the envelope sender's when it is ours); forwarded mail with a
// rewritten sender (SRS) and mail with the null sender (bounces, reports,
// out-of-office replies) are not the domain's own mail and use the
// server's relay.
func relayFor(dir *directory.Directory, m storage.QueuedMessage) *config.Relay {
	if local, _, ok := config.SplitAddress(m.Sender); ok && !auth.IsSRS(local) {
		if name := dir.SenderDomain(m.StorageID, m.Sender); name != "" {
			if d, ok := dir.Domain(name); ok && d.Relay != nil {
				return d.Relay
			}
		}
	}
	return dir.Config().Relay
}

// relayCheckTimeout bounds CheckRelay.
const relayCheckTimeout = 15 * time.Second

// errRelay is a failure to get a working session with the relay.
type errRelay struct{ err error }

func (e *errRelay) Error() string { return e.err.Error() }
func (e *errRelay) Unwrap() error { return e.err }

// deliverRelay hands m for rcpts to the relay.
func (q *Queue) deliverRelay(ctx context.Context, r config.Relay, m storage.QueuedMessage, rcpts []storage.QueuedRcpt) []result {
	ctx, cancel := context.WithTimeout(ctx, connLimit)
	defer cancel()
	fail := func(err error) []result {
		res := result{outcome: temporary, status: "4.4.0", diag: truncate("the relay "+r.Host+": "+err.Error(), 300)}
		out := make([]result, len(rcpts))
		for i := range out {
			out[i] = res
		}
		return out
	}
	c, err := q.connectRelay(ctx, r)
	if err != nil {
		q.log.Warn("mail queue: relay failed", "queue_id", m.ID, "relay", r.Host, "err", truncate(err.Error(), 200))
		return fail(err)
	}
	defer c.Close()
	results, err := q.transact(c, m, rcpts)
	if err != nil {
		return fail(err)
	}
	return results
}

// connectRelay opens an encrypted, signed-in session with the relay.
func (q *Queue) connectRelay(ctx context.Context, r config.Relay) (*smtp.Client, error) {
	conn, err := q.opts.Dial(ctx, "tcp", net.JoinHostPort(r.Host, strconv.Itoa(r.Port)))
	if err != nil {
		return nil, &errRelay{err}
	}
	context.AfterFunc(ctx, func() { conn.Close() })
	tc := &tls.Config{ServerName: r.Host, RootCAs: q.opts.RelayRootCAs, MinVersion: tls.VersionTLS12}
	hostname := q.opts.Directory().Hostname()
	var raw net.Conn
	if r.Port == q.implicitTLSPort() {
		t := tls.Client(conn, tc)
		if err := t.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, &errRelay{fmt.Errorf("TLS: %w", err)}
		}
		raw = t
	} else {
		// STARTTLS by hand, greeting with our name (the library would say
		// "localhost" first), as connect does for MX hosts.
		conn.SetDeadline(time.Now().Add(q.opts.Timeout))
		br := bufio.NewReader(conn)
		tp := textproto.NewReader(br)
		fail := func(err error) (*smtp.Client, error) {
			conn.Close()
			return nil, &errRelay{err}
		}
		if _, _, err := tp.ReadResponse(220); err != nil {
			return fail(protoErr(err))
		}
		if _, err := fmt.Fprintf(conn, "EHLO %s\r\n", hostname); err != nil {
			return fail(err)
		}
		_, msg, err := tp.ReadResponse(250)
		if err != nil {
			return fail(protoErr(err))
		}
		offered := false
		for _, l := range strings.Split(msg, "\n")[1:] {
			if f := strings.Fields(l); len(f) > 0 && strings.EqualFold(f[0], "STARTTLS") {
				offered = true
			}
		}
		if !offered {
			return fail(errors.New("it does not offer an encrypted connection (STARTTLS); use port 465 or another port that does"))
		}
		if _, err := io.WriteString(conn, "STARTTLS\r\n"); err != nil {
			return fail(err)
		}
		if _, _, err := tp.ReadResponse(220); err != nil {
			return fail(fmt.Errorf("TLS: %w", protoErr(err)))
		}
		if br.Buffered() > 0 {
			return fail(errors.New("it sent data before the TLS handshake"))
		}
		t := tls.Client(conn, tc)
		if err := t.HandshakeContext(ctx); err != nil {
			return fail(fmt.Errorf("TLS: %w", err))
		}
		conn.SetDeadline(time.Time{})
		// The library expects a greeting; it gets one, then says EHLO
		// again, as RFC 3207 requires after STARTTLS.
		raw = &greetedConn{Conn: t, r: io.MultiReader(strings.NewReader("220 "+r.Host+"\r\n"), t)}
	}
	c := smtp.NewClient(raw)
	c.CommandTimeout = q.opts.Timeout
	c.SubmissionTimeout = 2 * q.opts.Timeout
	ok := false
	defer func() {
		if !ok {
			c.Close()
		}
	}()
	if err := c.Hello(hostname); err != nil {
		return nil, &errRelay{err}
	}
	if r.Username != "" {
		if has, _ := c.Extension("AUTH"); !has {
			return nil, &errRelay{errors.New("it does not offer signing in")}
		}
		if err := c.Auth(sasl.NewPlainClient("", r.Username, r.Password)); err != nil {
			var se *smtp.SMTPError
			if errors.As(err, &se) {
				return nil, &errRelay{fmt.Errorf("it refused the sign-in (%s)", strings.Join(strings.Fields(se.Message), " "))}
			}
			return nil, &errRelay{fmt.Errorf("signing in: %w", err)}
		}
	}
	ok = true
	return c, nil
}

// implicitTLSPort is the relay port that starts with TLS.
func (q *Queue) implicitTLSPort() int {
	if q.opts.implicitTLSPort != 0 {
		return q.opts.implicitTLSPort
	}
	return config.RelayImplicitTLSPort
}

// CheckRelay connects to r and signs in, as delivery would, and says
// what failed (nil: it works). Nothing is sent.
func (q *Queue) CheckRelay(ctx context.Context, r config.Relay) error {
	// Well within the time the panel waits for the answer, so a relay
	// that does not answer comes back as that, not as a lost request.
	ctx, cancel := context.WithTimeout(ctx, relayCheckTimeout)
	defer cancel()
	c, err := q.connectRelay(ctx, r)
	if err != nil {
		if ctx.Err() != nil {
			return &errRelay{fmt.Errorf("no mail server answered at %s:%d within %s", r.Host, r.Port, relayCheckTimeout)}
		}
		return err
	}
	c.Quit()
	return nil
}

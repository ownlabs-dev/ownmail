package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

const (
	// maxLine bounds one line the server sends; maxLines one answer.
	maxLine  = 1024
	maxLines = 50
)

var errLineTooLong = errors.New("line too long")

// checkPort connects to one port of addr and says what it found.
func (s *Server) checkPort(ctx context.Context, host string, addr netip.Addr, port int) PortCheck {
	ctx, cancel := context.WithTimeout(ctx, s.test.portTimeout)
	defer cancel()
	conn, err := s.dial(ctx, netip.AddrPortFrom(addr, uint16(s.port(port))).String())
	if err != nil {
		return PortCheck{State: dialState(err)}
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	t := &talk{conn: conn, r: bufio.NewReaderSize(conn, maxLine)}
	switch port {
	case 25, 587:
		return s.smtpStartTLS(t, host)
	case 465:
		return s.directTLS(t, host, "220")
	case 993:
		return s.directTLS(t, host, "* OK")
	case 4190:
		return s.sieveStartTLS(t, host)
	case 443:
		return s.directTLS(t, host, "")
	}
	return PortCheck{State: Mismatch, Problem: ProblemOther}
}

// dialState is the state of a port whose connection failed.
func dialState(err error) string {
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return Closed
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EADDRNOTAVAIL), errors.Is(err, syscall.EAFNOSUPPORT):
		// This machine has no route for the family.
		return Untested
	}
	return Filtered
}

// talk reads lines with a bounded length and writes commands.
type talk struct {
	conn net.Conn
	r    *bufio.Reader
}

func (t *talk) line() (string, error) {
	b, err := t.r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return "", errLineTooLong
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

func (t *talk) send(cmd string) error {
	_, err := t.conn.Write([]byte(cmd + "\r\n"))
	return err
}

// smtpReply reads a whole reply; ok is false when it is not one, or its
// code is not want.
func (t *talk) smtpReply(want string) (lines []string, ok bool) {
	for range maxLines {
		l, err := t.line()
		if err != nil || len(l) < 3 || l[:3] != want || len(l) > 3 && l[3] != ' ' && l[3] != '-' {
			return lines, false
		}
		lines = append(lines, l)
		if len(l) == 3 || l[3] == ' ' {
			return lines, true
		}
	}
	return lines, false
}

// smtpStartTLS: the server greets with the host's name, offers STARTTLS,
// and its certificate fits.
func (s *Server) smtpStartTLS(t *talk, host string) PortCheck {
	greeting, ok := t.smtpReply("220")
	if !ok {
		return PortCheck{State: Mismatch, Problem: ProblemOther}
	}
	nameFits := greetingName(greeting[0]) == host
	if t.send("EHLO "+s.opts.Name) != nil {
		return PortCheck{State: Mismatch, Problem: ProblemOther}
	}
	ehlo, ok := t.smtpReply("250")
	if !ok {
		return PortCheck{State: Mismatch, Problem: ProblemOther}
	}
	offered := false
	for _, l := range ehlo[1:] {
		if len(l) > 4 && strings.EqualFold(strings.Fields(l[4:] + " x")[0], "STARTTLS") {
			offered = true
		}
	}
	if !offered {
		return PortCheck{State: Mismatch, Problem: ProblemNoStartTLS}
	}
	if t.send("STARTTLS") != nil {
		return PortCheck{State: Mismatch, Problem: ProblemNoStartTLS}
	}
	if _, ok := t.smtpReply("220"); !ok {
		return PortCheck{State: Mismatch, Problem: ProblemNoStartTLS}
	}
	c := s.handshake(t.conn, host)
	if c.State == Open && !nameFits {
		c.State, c.Problem = Mismatch, ProblemName
	}
	return c
}

// greetingName is the name in a 220 greeting ("220 mail.example.com
// ESMTP"), lower case.
func greetingName(l string) string {
	f := strings.Fields(l[min(4, len(l)):])
	if len(f) == 0 {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(f[0]), ".")
}

// directTLS: TLS from the first byte, the certificate fits, and (when
// prefix is set) the service greets as expected.
func (s *Server) directTLS(t *talk, host, prefix string) PortCheck {
	tc := tls.Client(t.conn, tlsConfig(host, s.test.roots))
	c := s.verify(tc, host)
	if c.State != Open || prefix == "" {
		if c.State == Open {
			tc.Close()
		}
		return c
	}
	l, err := (&talk{conn: tc, r: bufio.NewReaderSize(tc, maxLine)}).line()
	if err != nil || !strings.HasPrefix(l, prefix) {
		return PortCheck{State: Mismatch, Problem: ProblemOther, Certificate: c.Certificate}
	}
	return c
}

// sieveStartTLS: the server lists STARTTLS among its capabilities and its
// certificate fits.
func (s *Server) sieveStartTLS(t *talk, host string) PortCheck {
	offered := false
	for i := 0; ; i++ {
		l, err := t.line()
		if err != nil || i >= maxLines {
			return PortCheck{State: Mismatch, Problem: ProblemOther}
		}
		if strings.HasPrefix(l, "OK") {
			break
		}
		if !strings.HasPrefix(l, `"`) {
			return PortCheck{State: Mismatch, Problem: ProblemOther}
		}
		if strings.EqualFold(strings.TrimSpace(l), `"STARTTLS"`) {
			offered = true
		}
	}
	if !offered {
		return PortCheck{State: Mismatch, Problem: ProblemNoStartTLS}
	}
	if t.send("STARTTLS") != nil {
		return PortCheck{State: Mismatch, Problem: ProblemNoStartTLS}
	}
	if l, err := t.line(); err != nil || !strings.HasPrefix(l, "OK") {
		return PortCheck{State: Mismatch, Problem: ProblemNoStartTLS}
	}
	return s.handshake(t.conn, host)
}

// handshake switches conn to TLS and checks the certificate.
func (s *Server) handshake(conn net.Conn, host string) PortCheck {
	return s.verify(tls.Client(conn, tlsConfig(host, s.test.roots)), host)
}

// verify runs the handshake and checks the certificate apart from it, so
// a certificate that does not fit is told from encryption that does not
// work at all.
func (s *Server) verify(tc *tls.Conn, host string) PortCheck {
	if err := tc.Handshake(); err != nil {
		return PortCheck{State: Mismatch, Problem: ProblemTLS}
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return PortCheck{State: Mismatch, Problem: ProblemCertificate, Certificate: CertWrong}
	}
	inter := x509.NewCertPool()
	for _, c := range certs[1:] {
		inter.AddCert(c)
	}
	_, err := certs[0].Verify(x509.VerifyOptions{DNSName: host, Roots: s.test.roots, Intermediates: inter, CurrentTime: time.Now()})
	if err != nil {
		return PortCheck{State: Mismatch, Problem: ProblemCertificate, Certificate: CertWrong}
	}
	return PortCheck{State: Open, Certificate: CertFits}
}

// tlsConfig is the client side of a check. The certificate is verified
// by verify (after the handshake, to tell its problems apart); for the
// token fetch, which needs it verified during the handshake, see
// tokenTLSConfig.
func tlsConfig(host string, roots *x509.CertPool) *tls.Config {
	return &tls.Config{
		ServerName: host,
		RootCAs:    roots,
		MinVersion: tls.VersionTLS12,
		// Verified right after the handshake, in verify.
		InsecureSkipVerify: true, //nolint:gosec
	}
}

// tokenTLSConfig verifies the certificate during the handshake.
func tokenTLSConfig(host string, roots *x509.CertPool) *tls.Config {
	return &tls.Config{ServerName: host, RootCAs: roots, MinVersion: tls.VersionTLS12}
}

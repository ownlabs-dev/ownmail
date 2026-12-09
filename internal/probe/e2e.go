//go:build e2etest

package probe

import (
	"context"
	"crypto/x509"
	"log/slog"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// End-to-end test builds only (go build -tags e2etest): a probe on the
// same machine as the mail server it checks. Release builds never have
// this; there the probe connects only to public addresses, on the ports
// of Ports, and fetches the token over HTTPS on port 443.
//
//	OWNMAIL_E2E_PROBE_RESOLVE  host=address,...   instead of DNS
//	OWNMAIL_E2E_PROBE_PORTS    25=2525,443=8443   ports actually dialed
//	OWNMAIL_E2E_PROBE_PRIVATE  1                  loopback and private addresses too
//	OWNMAIL_E2E_PROBE_PLAIN    1                  the token over plain HTTP
//	OWNMAIL_E2E_PROBE_ROOTS    file.pem           certificate authorities to trust
func e2eHooks(h *testHooks, log *slog.Logger) {
	if v := os.Getenv("OWNMAIL_E2E_PROBE_RESOLVE"); v != "" {
		names := map[string]netip.Addr{}
		for _, part := range strings.Split(v, ",") {
			name, addr, _ := strings.Cut(strings.TrimSpace(part), "=")
			if a, err := netip.ParseAddr(addr); err == nil {
				names[strings.ToLower(name)] = a
			}
		}
		h.lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
			if a, ok := names[host]; ok {
				return []netip.Addr{a}, nil
			}
			return nil, os.ErrNotExist
		}
	}
	if v := os.Getenv("OWNMAIL_E2E_PROBE_PORTS"); v != "" {
		h.ports = map[int]int{}
		for _, part := range strings.Split(v, ",") {
			from, to, _ := strings.Cut(strings.TrimSpace(part), "=")
			f, err1 := strconv.Atoi(from)
			t, err2 := strconv.Atoi(to)
			if err1 == nil && err2 == nil {
				h.ports[f] = t
			}
		}
	}
	h.allowPrivate = os.Getenv("OWNMAIL_E2E_PROBE_PRIVATE") == "1"
	h.plainToken = os.Getenv("OWNMAIL_E2E_PROBE_PLAIN") == "1"
	if f := os.Getenv("OWNMAIL_E2E_PROBE_ROOTS"); f != "" {
		if b, err := os.ReadFile(f); err == nil {
			h.roots = x509.NewCertPool()
			h.roots.AppendCertsFromPEM(b)
		}
	}
	log.Warn("end-to-end test build: the probe may connect to this machine and other ports")
}

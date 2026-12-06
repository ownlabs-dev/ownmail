package control

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownmail/internal/mail/config"
)

func TestMergeHostSPF(t *testing.T) {
	for _, c := range []struct{ in, want, conflict string }{
		{"v=spf1 -all", "v=spf1 a -all", ""},
		{"v=spf1 ip4:192.0.2.1 mx ~all", "v=spf1 a ip4:192.0.2.1 mx ~all", ""},
		{"v=spf1 a -all", "v=spf1 a -all", ""},
		{"v=spf1 -a -all", "", "the mail server itself"},
		{"v=spf1 a ?all", "", "?all"},
	} {
		m := mergeSPF(c.in, "a")
		if c.conflict != "" {
			if !strings.Contains(m.conflict.en, c.conflict) {
				t.Errorf("%q: want conflict %q, got %+v", c.in, c.conflict, m)
			}
			continue
		}
		if m.conflict.en != "" || m.value != c.want || m.ok != (c.in == c.want) {
			t.Errorf("%q: %+v, want %q", c.in, m, c.want)
		}
	}
	// mx in a mail host's record counts as a lookup, not as a.
	if m := mergeSPF("v=spf1 mx -all", "a"); m.ok || m.value != "v=spf1 a mx -all" {
		t.Fatalf("%+v", m)
	}
}

func TestMailSetupFor(t *testing.T) {
	w := newMailWorld(t)
	ctx := context.Background()
	// bobzone.org has no MX record: not active.
	if md, err := w.svc.EnableMailDomain(ctx, bob, "bobzone.org"); err != nil || md.Active {
		t.Fatalf("%+v %v", md, err)
	}
	set, err := w.svc.MailSetupFor(ctx, "BobSite.Example.com.")
	if err != nil || set.Domain != "bobsite.example.com" || set.Client.Server != testMailHost || set.Client.IMAPPort != 993 ||
		set.Client.SMTPPort != 465 || set.Client.SMTPStartTLS != 587 {
		t.Fatalf("%+v %v", set, err)
	}
	// Inactive, unknown, the mail host itself, nonsense: all the same.
	for _, d := range []string{"bobzone.org", "unknown.example", testMailHost, "", "a b", "x"} {
		_, err := w.svc.MailSetupFor(ctx, d)
		wantKind(t, err, NotFound)
		if err.Error() != errNoMailSetup.Error() {
			t.Fatalf("%q: %v", d, err)
		}
	}
}

func TestProxyCertificateAllowed(t *testing.T) {
	w := newMailWorld(t)
	ctx := context.Background()
	if _, err := w.svc.EnableMailDomain(ctx, bob, "bobzone.org"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"autoconfig.bobsite.example.com":    true,
		"AutoDiscover.BobSite.Example.com.": true,
		"autoconfig.bobzone.org":            false, // not active
		"autoconfig.unknown.example":        false,
		"bobsite.example.com":               false,
		"mail.bobsite.example.com":          false,
		"autoconfig." + testMailHost:        false,
		testMailHost:                        false,
		"autoconfig.":                       false,
		"":                                  false,
		"x.autoconfig.bobsite.example.com":  false,
	} {
		got, err := w.svc.ProxyCertificateAllowed(ctx, name)
		if err != nil || got != want {
			t.Errorf("%q: %v %v, want %v", name, got, err, want)
		}
	}
}

func TestMailboxSetupOf(t *testing.T) {
	w := newMailWorld(t)
	ctx := context.Background()
	for _, a := range []Actor{bob, admin} {
		s, err := w.svc.MailboxSetupOf(ctx, a, w.bobBox)
		if err != nil || s.Address != "info@bobsite.example.com" || s.Client.Server != testMailHost {
			t.Fatalf("%s: %+v %v", a.Name, s, err)
		}
	}
	_, err := w.svc.MailboxSetupOf(ctx, bob, "missing")
	wantKind(t, err, NotFound)
	_, err = w.svc.MailboxSetupOf(ctx, nobody, w.bobBox)
	wantKind(t, err, Unauthenticated)
}

// caSignedCert is a certificate for host issued by a throwaway CA (as a
// public CA's would be), with its chain.
func caSignedCert(t *testing.T, host string, now time.Time) config.Certificate {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign}
	caDER, _ := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, caKey.Public(), caKey)
	ca, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, key.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalPKCS8PrivateKey(key)
	return config.Certificate{
		CertPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})) +
			string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})),
		KeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
	}
}

func TestAppleProfileOfSigned(t *testing.T) {
	w := newMailWorld(t)
	ctx := context.Background()

	// Without a certificate (or a self-signed one) the profile is the
	// plain property list.
	addr, p, err := w.svc.AppleProfileOf(ctx, bob, w.bobBox)
	if err != nil || addr != "info@bobsite.example.com" || !bytes.HasPrefix(p, []byte("<?xml")) {
		t.Fatalf("unsigned: %q %v %.20q", addr, err, p)
	}

	// With a certificate from a CA it is signed: DER, the property list
	// inside.
	w.svc.certs = &mailCerts{host: testMailHost, certs: []config.Certificate{caSignedCert(t, testMailHost, w.now)}}
	_, p, err = w.svc.AppleProfileOf(ctx, bob, w.bobBox)
	if err != nil || len(p) == 0 || p[0] != 0x30 || !bytes.Contains(p, []byte("info@bobsite.example.com")) {
		t.Fatalf("signed: %v %.20q", err, p)
	}

	// Permissions are those of the settings.
	_, _, err = w.svc.AppleProfileOf(ctx, nobody, w.bobBox)
	wantKind(t, err, Unauthenticated)
}

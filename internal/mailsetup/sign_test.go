package mailsetup

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"math/big"
	"testing"
	"time"
)

// testChain is a CA and a leaf for mail.example.org signed by it; the leaf
// has key.
func testChain(t *testing.T, key crypto.Signer, now time.Time) (tls.Certificate, *x509.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, caKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(4242), Subject: pkix.Name{CommonName: "mail.example.org"},
		DNSNames:  []string{"mail.example.org"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(12 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, ca, key.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(leafDER)
	return tls.Certificate{Certificate: [][]byte{leafDER, caDER}, PrivateKey: key, Leaf: leaf}, ca
}

type attribute struct {
	Type   asn1.ObjectIdentifier
	Values asn1.RawValue `asn1:"set"`
}

type signerInfo struct {
	Version         int
	IssuerAndSerial struct {
		Issuer asn1.RawValue
		Serial *big.Int
	}
	DigestAlgorithm    pkix.AlgorithmIdentifier
	SignedAttrs        asn1.RawValue `asn1:"tag:0"`
	SignatureAlgorithm pkix.AlgorithmIdentifier
	Signature          []byte
}

type signedData struct {
	Version          int
	DigestAlgorithms []pkix.AlgorithmIdentifier `asn1:"set"`
	Content          struct {
		Type    asn1.ObjectIdentifier
		Content []byte `asn1:"explicit,tag:0"`
	}
	Certificates asn1.RawValue `asn1:"tag:0"`
	SignerInfos  []signerInfo  `asn1:"set"`
}

type contentInfo struct {
	Type    asn1.ObjectIdentifier
	Content signedData `asn1:"explicit,tag:0"`
}

// verify parses a signed profile, checks its signature against the leaf's
// key and returns the content and the certificates in it.
func verify(t *testing.T, signed []byte, leaf *x509.Certificate) ([]byte, []*x509.Certificate) {
	t.Helper()
	var ci contentInfo
	if rest, err := asn1.Unmarshal(signed, &ci); err != nil || len(rest) > 0 {
		t.Fatalf("parse: %v (%d bytes left)", err, len(rest))
	}
	if !ci.Type.Equal(oidSignedData) || !ci.Content.Content.Type.Equal(oidData) {
		t.Fatalf("types %v %v", ci.Type, ci.Content.Content.Type)
	}
	certs, err := x509.ParseCertificates(ci.Content.Certificates.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(ci.Content.SignerInfos) != 1 {
		t.Fatalf("%d signers", len(ci.Content.SignerInfos))
	}
	si := ci.Content.SignerInfos[0]
	if si.IssuerAndSerial.Serial.Cmp(leaf.SerialNumber) != 0 || !bytes.Equal(si.IssuerAndSerial.Issuer.FullBytes, leaf.RawIssuer) {
		t.Fatal("signer is not the leaf")
	}
	// The attributes as signed: [0] replaced by SET.
	attrs := append([]byte(nil), si.SignedAttrs.FullBytes...)
	attrs[0] = 0x31
	rest := si.SignedAttrs.Bytes
	var digest []byte
	for len(rest) > 0 {
		var a attribute
		var err error
		if rest, err = asn1.Unmarshal(rest, &a); err != nil {
			t.Fatal(err)
		}
		if a.Type.Equal(oidMessageDigest) {
			if _, err := asn1.Unmarshal(a.Values.Bytes, &digest); err != nil {
				t.Fatal(err)
			}
		}
	}
	content := ci.Content.Content.Content
	if want := sha256.Sum256(content); !bytes.Equal(digest, want[:]) {
		t.Fatal("message digest does not match the content")
	}
	h := sha256.Sum256(attrs)
	switch pub := leaf.PublicKey.(type) {
	case *rsa.PublicKey:
		if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, h[:], si.Signature); err != nil {
			t.Fatal(err)
		}
	case *ecdsa.PublicKey:
		if !ecdsa.VerifyASN1(pub, h[:], si.Signature) {
			t.Fatal("ECDSA signature does not verify")
		}
	}
	return content, certs
}

func TestSignProfile(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	profile := AppleProfile("anna@example.org", Settings("mail.example.org").WithDAV())
	for name, key := range map[string]crypto.Signer{"rsa": rsaKey, "ecdsa": ecKey} {
		t.Run(name, func(t *testing.T) {
			cert, _ := testChain(t, key, now)
			signed, err := SignProfile(profile, &cert, now)
			if err != nil {
				t.Fatal(err)
			}
			content, certs := verify(t, signed, cert.Leaf)
			if !bytes.Equal(content, profile) {
				t.Fatal("content is not the profile")
			}
			if len(certs) != 2 || !certs[0].Equal(cert.Leaf) {
				t.Fatalf("certificates: %d", len(certs))
			}
		})
	}
}

func TestProfileSigner(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	rsaCert, _ := testChain(t, rsaKey, now)
	ecCert, _ := testChain(t, ecKey, now)

	if got := ProfileSigner([]tls.Certificate{ecCert, rsaCert}, now); got == nil || got.PrivateKey != rsaKey {
		t.Fatal("RSA is not preferred")
	}
	if got := ProfileSigner([]tls.Certificate{ecCert}, now); got == nil || got.PrivateKey != ecKey {
		t.Fatal("ECDSA alone is not used")
	}
	if got := ProfileSigner([]tls.Certificate{rsaCert}, now.Add(48*time.Hour)); got != nil {
		t.Fatal("an expired certificate signs")
	}
	if ProfileSigner(nil, now) != nil {
		t.Fatal("no certificate signs")
	}

	// A self-signed certificate (-tls internal) does not sign: devices
	// would not trust it anyway.
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "mail.example.org"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, ecKey.Public(), ecKey)
	if ProfileSigner([]tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: ecKey}}, now) != nil {
		t.Fatal("a self-signed certificate signs")
	}

	// Without a signer the profile stays as it is.
	p := []byte("<plist/>")
	if out, err := SignedProfile(p, nil, now); err != nil || !bytes.Equal(out, p) {
		t.Fatal("unsigned profile changed")
	}
}

func TestTLVLongLengths(t *testing.T) {
	for _, n := range []int{0, 127, 128, 255, 256, 65535, 65536, 1 << 20} {
		var v asn1.RawValue
		if _, err := asn1.Unmarshal(tlv(0x04, make([]byte, n)), &v); err != nil || len(v.Bytes) != n {
			t.Fatalf("length %d: %v", n, err)
		}
	}
}

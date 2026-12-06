package mailsetup

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"slices"
	"time"
)

// A signed profile is the profile wrapped in a CMS SignedData (RFC 5652,
// DER) by the mail host's certificate. Apple devices show a profile signed
// by a certificate they trust (one from a public CA) as verified, with the
// mail host's name; an unsigned one as not verified. The standard library
// has no CMS, so the structure is written here: content embedded, one
// signer identified by issuer and serial number, SHA-256, the attributes
// content type, signing time and message digest, and the certificate chain.

var (
	oidData          = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidSignedData    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidContentType   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 3}
	oidMessageDigest = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}
	oidSigningTime   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 5}
	oidSHA256        = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidRSA           = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	oidECDSASHA256   = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}
)

// ProfileSigner picks the certificate to sign profiles with from the mail
// host's certificates: one that is valid at now, not self-signed (a device
// cannot trust it, so signing would change nothing) and has an RSA or
// ECDSA key, RSA first (the kind every Apple device has always accepted).
// nil when there is none; the profile is then delivered unsigned.
func ProfileSigner(certs []tls.Certificate, now time.Time) *tls.Certificate {
	var ecdsaCert *tls.Certificate
	for i := range certs {
		c := &certs[i]
		leaf := c.Leaf
		if leaf == nil {
			if len(c.Certificate) == 0 {
				continue
			}
			var err error
			if leaf, err = x509.ParseCertificate(c.Certificate[0]); err != nil {
				continue
			}
		}
		if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) || selfSigned(leaf) {
			continue
		}
		switch c.PrivateKey.(type) {
		case *rsa.PrivateKey:
			return c
		case *ecdsa.PrivateKey:
			if ecdsaCert == nil {
				ecdsaCert = c
			}
		}
	}
	return ecdsaCert
}

func selfSigned(c *x509.Certificate) bool {
	return bytes.Equal(c.RawIssuer, c.RawSubject) && c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil
}

// SignProfile wraps profile in a CMS SignedData signed with cert (its
// chain as given, leaf first) at now.
func SignProfile(profile []byte, cert *tls.Certificate, now time.Time) ([]byte, error) {
	if cert == nil || len(cert.Certificate) == 0 {
		return nil, errors.New("no certificate")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, err
	}
	signer, ok := cert.PrivateKey.(crypto.Signer)
	if !ok {
		return nil, errors.New("private key cannot sign")
	}
	var sigAlg []byte
	switch signer.(type) {
	case *rsa.PrivateKey:
		sigAlg = seq(mustDER(oidRSA), []byte{0x05, 0x00})
	case *ecdsa.PrivateKey:
		sigAlg = seq(mustDER(oidECDSASHA256))
	default:
		return nil, errors.New("unsupported key type")
	}
	digestAlg := seq(mustDER(oidSHA256), []byte{0x05, 0x00})

	digest := sha256.Sum256(profile)
	signingTime, err := asn1.Marshal(now.UTC().Truncate(time.Second))
	if err != nil {
		return nil, err
	}
	attrs := [][]byte{
		seq(mustDER(oidContentType), set(mustDER(oidData))),
		seq(mustDER(oidSigningTime), set(signingTime)),
		seq(mustDER(oidMessageDigest), set(tlv(0x04, digest[:]))),
	}
	// DER sorts the elements of a SET OF by their encoding.
	slices.SortFunc(attrs, bytes.Compare)
	attrsBody := bytes.Join(attrs, nil)
	// The signature covers the attributes encoded as a SET (RFC 5652
	// 5.4); in the SignerInfo they are tagged [0] IMPLICIT.
	attrsHash := sha256.Sum256(set(attrsBody))
	sig, err := signer.Sign(rand.Reader, attrsHash[:], crypto.SHA256)
	if err != nil {
		return nil, err
	}

	serial, err := asn1.Marshal(leaf.SerialNumber)
	if err != nil {
		return nil, err
	}
	signerInfo := seq(
		mustDER(1),
		seq(leaf.RawIssuer, serial),
		digestAlg,
		tlv(0xa0, attrsBody),
		sigAlg,
		tlv(0x04, sig),
	)
	signedData := seq(
		mustDER(1),
		set(digestAlg),
		seq(mustDER(oidData), tlv(0xa0, tlv(0x04, profile))),
		tlv(0xa0, bytes.Join(cert.Certificate, nil)),
		set(signerInfo),
	)
	return seq(mustDER(oidSignedData), tlv(0xa0, signedData)), nil
}

func mustDER(v any) []byte {
	b, err := asn1.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func seq(parts ...[]byte) []byte { return tlv(0x30, bytes.Join(parts, nil)) }
func set(parts ...[]byte) []byte { return tlv(0x31, bytes.Join(parts, nil)) }

// tlv encodes one DER element with a definite length.
func tlv(tag byte, body []byte) []byte {
	n := len(body)
	out := []byte{tag}
	switch {
	case n < 0x80:
		out = append(out, byte(n))
	default:
		var l []byte
		for ; n > 0; n >>= 8 {
			l = append([]byte{byte(n)}, l...)
		}
		out = append(out, 0x80|byte(len(l)))
		out = append(out, l...)
	}
	return append(out, body...)
}

// SignedProfile signs profile with signer when there is one and returns
// the profile unsigned otherwise, or when signing fails (err tells why;
// the profile works either way, only the device's "verified" is lost).
func SignedProfile(profile []byte, signer *tls.Certificate, now time.Time) ([]byte, error) {
	if signer == nil {
		return profile, nil
	}
	signed, err := SignProfile(profile, signer, now)
	if err != nil {
		return profile, err
	}
	return signed, nil
}

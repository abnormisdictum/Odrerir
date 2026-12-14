// Package certs creates the certificates used by a self-contained install.
//
// Internal links (server to PostgreSQL) use a pinned certificate with an
// ML-DSA-65 key, so both the key exchange and the authentication are
// post-quantum. Browsers do not accept ML-DSA certificates yet, so the
// public HTTPS certificate is ECDSA P-384.
package certs

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"time"
)

// Pair is a PEM-encoded certificate and private key.
type Pair struct{ CertPEM, KeyPEM []byte }

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	return n
}

func encode(der []byte, key crypto.Signer) (Pair, error) {
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return Pair{}, err
	}
	return Pair{
		CertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		KeyPEM:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}),
	}, nil
}

func splitHosts(hosts []string) (dns []string, ips []net.IP) {
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			ips = append(ips, ip)
		} else {
			dns = append(dns, h)
		}
	}
	return
}

func leafTemplate(cn string, hosts []string, years int) *x509.Certificate {
	dns, ips := splitHosts(hosts)
	return &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: cn, Organization: []string{"Odrerir"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(years, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dns,
		IPAddresses:  ips,
	}
}

// InternalPinned creates the certificate for an internal service
// (PostgreSQL). Its key is ML-DSA-65, and clients pin this exact
// certificate, so the TLS handshake is authenticated with ML-DSA-65 alone.
//
// The certificate itself is signed by a throw-away ECDSA key that is
// discarded at once. That signature carries no trust (the pin does); it is
// there because Go 1.27 clients do not yet list ML-DSA for certificate
// signatures (golang.org/issue/82536) and OpenSSL refuses a certificate
// signed with an algorithm the client did not list.
func InternalPinned(hosts []string) (Pair, error) {
	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return Pair{}, err
	}
	issuerKey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return Pair{}, err
	}
	issuer := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: "Odrerir pinned certificate (issuer key discarded)"},
	}
	tmpl := leafTemplate(hosts[0], hosts, 10)
	tmpl.BasicConstraintsValid = true
	der, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, key.Public(), issuerKey)
	if err != nil {
		return Pair{}, err
	}
	return encode(der, key)
}

// PublicSelfSigned creates a self-signed ECDSA P-384 certificate for the
// web interface, for installs that have no real certificate yet.
func PublicSelfSigned(hosts []string) (Pair, error) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return Pair{}, err
	}
	tmpl := leafTemplate(hosts[0], hosts, 1)
	tmpl.BasicConstraintsValid = true
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return Pair{}, err
	}
	return encode(der, key)
}

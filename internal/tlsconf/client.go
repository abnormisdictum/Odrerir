package tlsconf

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
)

// Client returns a TLS 1.3-only, post-quantum-only client configuration.
//
// trustFile holds either a CA certificate (for a managed database whose
// certificate is signed by a CA) or the server's own certificate, which
// is then pinned: the server must present exactly that certificate and
// prove it holds its key. Pinning is how internal links stay fully
// post-quantum (see certs.InternalPinned).
func Client(trustFile, serverName string) (*tls.Config, error) {
	data, err := os.ReadFile(trustFile)
	if err != nil {
		return nil, err
	}
	return ClientPEM(data, serverName)
}

// ClientPEM is Client with the certificate given as PEM text. Empty text
// means: trust the usual public certificate authorities.
func ClientPEM(data []byte, serverName string) (*tls.Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return &tls.Config{MinVersion: tls.VersionTLS13, CurvePreferences: Groups(true), ServerName: serverName}, nil
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("tlsconf: no PEM certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	cfg := &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: Groups(true),
		ServerName:       serverName,
	}
	if cert.IsCA {
		cfg.RootCAs = x509.NewCertPool()
		cfg.RootCAs.AddCert(cert)
		return cfg, nil
	}
	// Pinned: the standard chain check is replaced by an exact match.
	cfg.InsecureSkipVerify = true
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 || !bytes.Equal(cs.PeerCertificates[0].Raw, cert.Raw) {
			return errors.New("tlsconf: server certificate does not match the pinned certificate")
		}
		return nil
	}
	return cfg, nil
}

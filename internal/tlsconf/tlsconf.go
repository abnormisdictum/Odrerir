// Package tlsconf builds the TLS settings used for every connection.
package tlsconf

import "crypto/tls"

// Groups returns the key exchanges to offer. X25519MLKEM768 is a hybrid:
// it stays secure while either ML-KEM-768 or X25519 holds. When pqOnly is
// false, plain X25519 is also allowed, for browsers without ML-KEM.
func Groups(pqOnly bool) []tls.CurveID {
	if pqOnly {
		return []tls.CurveID{tls.X25519MLKEM768}
	}
	return []tls.CurveID{tls.X25519MLKEM768, tls.X25519}
}

// Server returns a TLS 1.3-only server configuration. TLS 1.3 offers only
// AEAD ciphers; Go prefers AES-256-GCM and ChaCha20-Poly1305 by hardware.
func Server(pqOnly bool) *tls.Config {
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: Groups(pqOnly),
		NextProtos:       []string{"h2", "http/1.1"},
	}
}

package certs

import (
	"crypto/mldsa"
	"crypto/tls"
	"testing"
)

func TestInternalPinned(t *testing.T) {
	leaf, err := InternalPinned([]string{"postgres"})
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(leaf.CertPEM, leaf.KeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pair.Leaf.PublicKey.(*mldsa.PublicKey); !ok {
		t.Fatalf("key is %T", pair.Leaf.PublicKey)
	}
	if pair.Leaf.VerifyHostname("postgres") != nil {
		t.Fatal("host name missing")
	}
}

func TestPublicSelfSigned(t *testing.T) {
	p, err := PublicSelfSigned([]string{"localhost", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tls.X509KeyPair(p.CertPEM, p.KeyPEM); err != nil {
		t.Fatal(err)
	}
}

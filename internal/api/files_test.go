package api

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/mlkem"
	"testing"
)

func TestIsChunkPath(t *testing.T) {
	for p, want := range map[string]bool{
		"/api/v1/me/files/abc/chunks/0": true,
		"/api/v1/me/files/abc/finish":   false,
		"/api/v1/me/files":              false,
		"/api/v1/orgs/x/chunks/1":       false,
	} {
		if isChunkPath(p) != want {
			t.Errorf("isChunkPath(%q) = %v", p, !want)
		}
	}
}

func goodKeys(t *testing.T) keysInput {
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		t.Fatal(err)
	}
	sk, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	edPub, _, _ := ed25519.GenerateKey(nil)
	return keysInput{
		KEMPublic:     append(dk.EncapsulationKey().Bytes(), make([]byte, 32)...),
		MLDSAPublic:   sk.PublicKey().Bytes(),
		Ed25519Public: edPub,
		PrivateBundle: []byte("sealed"),
	}
}

func TestValidKeys(t *testing.T) {
	if !validKeys(goodKeys(t)) {
		t.Fatal("well-formed keys refused")
	}
	bad := map[string]func(*keysInput){
		"short KEM key":     func(k *keysInput) { k.KEMPublic = k.KEMPublic[:100] },
		"short ML-DSA key":  func(k *keysInput) { k.MLDSAPublic = k.MLDSAPublic[:100] },
		"short Ed25519 key": func(k *keysInput) { k.Ed25519Public = k.Ed25519Public[:31] },
		"no bundle":         func(k *keysInput) { k.PrivateBundle = nil },
		"huge bundle":       func(k *keysInput) { k.PrivateBundle = make([]byte, 4097) },
	}
	for name, spoil := range bad {
		k := goodKeys(t)
		spoil(&k)
		if validKeys(k) {
			t.Errorf("%s accepted", name)
		}
	}
}

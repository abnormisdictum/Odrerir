// Package xwing is the X-Wing hybrid key encapsulation (ML-KEM-768 with
// X25519, draft-connolly-cfrg-xwing-kem), the same scheme the browser uses
// (noble's ml_kem768_x25519). A shared secret is safe as long as either
// ML-KEM-768 or X25519 holds.
//
// Seal and Open wrap a small key (a track key) to an X-Wing public key, in
// the format the browser uses: the X-Wing ciphertext followed by the key
// sealed with AES-256-GCM under the shared secret.
package xwing

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha3"
	"errors"
)

// Sizes, in bytes.
const (
	SeedSize       = 32
	PublicKeySize  = mlkem.EncapsulationKeySize768 + 32 // 1216
	CiphertextSize = mlkem.CiphertextSize768 + 32       // 1120
)

// label is X-Wing's domain separator, the ASCII string \.//^\ .
var label = []byte(`\.//^\`)

var errFormat = errors.New("xwing: malformed key or ciphertext")

// NewSeed returns a fresh random private key seed.
func NewSeed() []byte {
	s := make([]byte, SeedSize)
	rand.Read(s)
	return s
}

// expand turns a seed into the ML-KEM-768 and X25519 private keys.
func expand(seed []byte) (*mlkem.DecapsulationKey768, *ecdh.PrivateKey, error) {
	if len(seed) != SeedSize {
		return nil, nil, errFormat
	}
	buf := sha3.SumSHAKE256(seed, 96)
	dk, err := mlkem.NewDecapsulationKey768(buf[:64])
	if err != nil {
		return nil, nil, err
	}
	x, err := ecdh.X25519().NewPrivateKey(buf[64:])
	return dk, x, err
}

// PublicKey returns the public key of a seed.
func PublicKey(seed []byte) ([]byte, error) {
	dk, x, err := expand(seed)
	if err != nil {
		return nil, err
	}
	return append(dk.EncapsulationKey().Bytes(), x.PublicKey().Bytes()...), nil
}

func combine(ssM, ssX, ctX, pkX []byte) []byte {
	h := sha3.New256()
	for _, p := range [][]byte{ssM, ssX, ctX, pkX, label} {
		h.Write(p)
	}
	return h.Sum(nil)
}

// Encapsulate makes a fresh shared secret for a public key, and the
// ciphertext from which only the private key's holder can recover it.
func Encapsulate(pk []byte) (shared, ct []byte, err error) {
	if len(pk) != PublicKeySize {
		return nil, nil, errFormat
	}
	ek, err := mlkem.NewEncapsulationKey768(pk[:mlkem.EncapsulationKeySize768])
	if err != nil {
		return nil, nil, errFormat
	}
	pkX := pk[mlkem.EncapsulationKeySize768:]
	peer, err := ecdh.X25519().NewPublicKey(pkX)
	if err != nil {
		return nil, nil, errFormat
	}
	ssM, ctM := ek.Encapsulate()
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	ssX, err := eph.ECDH(peer)
	if err != nil {
		return nil, nil, errFormat
	}
	ctX := eph.PublicKey().Bytes()
	return combine(ssM, ssX, ctX, pkX), append(ctM, ctX...), nil
}

// Decapsulate recovers the shared secret of a ciphertext.
func Decapsulate(seed, ct []byte) ([]byte, error) {
	if len(ct) != CiphertextSize {
		return nil, errFormat
	}
	dk, x, err := expand(seed)
	if err != nil {
		return nil, err
	}
	ssM, err := dk.Decapsulate(ct[:mlkem.CiphertextSize768])
	if err != nil {
		return nil, errFormat
	}
	ctX := ct[mlkem.CiphertextSize768:]
	peer, err := ecdh.X25519().NewPublicKey(ctX)
	if err != nil {
		return nil, errFormat
	}
	ssX, err := x.ECDH(peer)
	if err != nil {
		return nil, errFormat
	}
	return combine(ssM, ssX, ctX, x.PublicKey().Bytes()), nil
}

// aead is AES-256-GCM under a shared secret. Each secret is fresh and used
// once, so the nonce can be fixed (all zeros), as in the browser.
func aead(shared []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(shared)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// Seal wraps key to a public key, bound to aad.
func Seal(pk, key, aad []byte) ([]byte, error) {
	shared, ct, err := Encapsulate(pk)
	if err != nil {
		return nil, err
	}
	g, err := aead(shared)
	if err != nil {
		return nil, err
	}
	return g.Seal(ct, make([]byte, g.NonceSize()), key, aad), nil
}

// Open unwraps a key sealed to the seed's public key with the same aad.
func Open(seed, sealed, aad []byte) ([]byte, error) {
	if len(sealed) < CiphertextSize+16 {
		return nil, errFormat
	}
	shared, err := Decapsulate(seed, sealed[:CiphertextSize])
	if err != nil {
		return nil, err
	}
	g, err := aead(shared)
	if err != nil {
		return nil, err
	}
	key, err := g.Open(nil, make([]byte, g.NonceSize()), sealed[CiphertextSize:], aad)
	if err != nil {
		return nil, errors.New("xwing: the key does not open (wrong key or changed data)")
	}
	return key, nil
}

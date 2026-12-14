// Package token makes random bearer tokens and the hashes stored for them.
package token

import (
	"crypto/rand"
	"crypto/sha3"
	"encoding/base64"
)

// New returns a random 256-bit token, URL-safe base64 encoded.
func New() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Hash returns the SHA3-256 digest stored in place of a token, so a
// database leak does not reveal usable tokens.
func Hash(t string) []byte {
	h := sha3.Sum256([]byte(t))
	return h[:]
}

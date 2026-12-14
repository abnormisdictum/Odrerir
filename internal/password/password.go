// Package password hashes and verifies passwords with Argon2id (RFC 9106).
// There is no post-quantum standard for password hashing; Argon2id is
// memory-hard and Grover's algorithm gives at most a square-root speed-up.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Parameters (RFC 9106 second recommended option, with p=2).
const (
	memoryKiB = 64 * 1024
	timeCost  = 3
	threads   = 2
	saltLen   = 16
	keyLen    = 32

	MinLength = 12
	MaxLength = 256
)

// limiter bounds how many hashes run at once, so a flood of logins
// cannot exhaust memory (each hash uses 64 MiB).
var limiter = make(chan struct{}, 4)

// ErrPolicy is returned when a new password is too short or too long.
var ErrPolicy = fmt.Errorf("password must be %d to %d characters", MinLength, MaxLength)

// CheckPolicy validates a new password's length only (NIST SP 800-63B).
func CheckPolicy(pw string) error {
	n := utf8.RuneCountInString(pw)
	if n < MinLength || n > MaxLength {
		return ErrPolicy
	}
	return nil
}

func derive(pw string, salt []byte, m uint32, t uint32, p uint8) []byte {
	limiter <- struct{}{}
	defer func() { <-limiter }()
	return argon2.IDKey([]byte(pw), salt, t, m, p, keyLen)
}

// Hash returns an encoded Argon2id hash in the PHC string format.
func Hash(pw string) string {
	salt := make([]byte, saltLen)
	rand.Read(salt)
	key := derive(pw, salt, memoryKiB, timeCost, threads)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, memoryKiB, timeCost, threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// Verify reports whether pw matches the encoded hash, in constant time.
func Verify(pw, encoded string) (bool, error) {
	if len(pw) > MaxLength*4 {
		return false, nil
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("password: unknown hash format")
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, err
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) != keyLen {
		return false, errors.New("password: bad hash")
	}
	got := derive(pw, salt, m, t, p)
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummy is verified against when an account does not exist, so a login
// for an unknown email takes as long as one for a known email.
var dummy = Hash("odrerir-timing-equaliser")

// VerifyDummy spends the same time as Verify and always fails.
func VerifyDummy(pw string) { Verify(pw, dummy) }

// Package totp implements time-based one-time passwords (RFC 6238).
//
// Codes use HMAC-SHA1, the only algorithm every common authenticator app
// accepts. HMAC does not depend on SHA-1's collision resistance, and the
// secret is 256 bits so that a quantum search still faces 128-bit work.
package totp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"time"
)

const (
	period  = 30
	digits  = 6
	skew    = 1 // accept one step either side for clock drift
	secretN = 32
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewSecret returns a random secret.
func NewSecret() []byte {
	s := make([]byte, secretN)
	rand.Read(s)
	return s
}

// Encode returns the secret in the base32 form authenticator apps expect.
func Encode(secret []byte) string { return b32.EncodeToString(secret) }

// URI returns the otpauth:// URI shown as a QR code during enrolment.
func URI(secret []byte, issuer, account string) string {
	v := url.Values{}
	v.Set("secret", Encode(secret))
	v.Set("issuer", issuer)
	v.Set("algorithm", "SHA1")
	v.Set("digits", fmt.Sprint(digits))
	v.Set("period", fmt.Sprint(period))
	return "otpauth://totp/" + url.PathEscape(issuer+":"+account) + "?" + v.Encode()
}

// Step returns the time step for t.
func Step(t time.Time) int64 { return t.Unix() / period }

// Code returns the code for a time step.
func Code(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", digits, v%1000000)
}

// Verify checks code against the steps around now and returns the matched
// step. Steps at or before lastStep are refused, so a code works only once.
func Verify(secret []byte, code string, now time.Time, lastStep int64) (int64, bool) {
	if len(code) != digits {
		return 0, false
	}
	cur := Step(now)
	for s := cur - skew; s <= cur+skew; s++ {
		if s <= lastStep {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(Code(secret, s)), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}

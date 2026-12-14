// Package backup writes and reads settings backups as YAML files.
// Secrets (private keys, storage keys, SSO client secrets) are only put in
// a backup when the person gives a passphrase, and then only encrypted.
package backup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"

	"golang.org/x/crypto/argon2"
)

// MinPassphrase is the shortest passphrase accepted.
const MinPassphrase = 12

// Sealed is encrypted data with what is needed to decrypt it, given the
// passphrase. The key is derived with Argon2id; the cipher is AES-256-GCM.
type Sealed struct {
	KDF     string `yaml:"kdf"`
	Memory  uint32 `yaml:"memory_kib"`
	Time    uint32 `yaml:"iterations"`
	Threads uint8  `yaml:"threads"`
	Salt    []byte `yaml:"-"`
	Nonce   []byte `yaml:"-"`
	Data    []byte `yaml:"-"`
	// Base64 text of the three above, as written in the file.
	SaltB64  string `yaml:"salt"`
	NonceB64 string `yaml:"nonce"`
	DataB64  string `yaml:"data"`
}

// ErrPassphrase means the passphrase is wrong or the data was changed.
var ErrPassphrase = errors.New("backup: wrong passphrase or damaged file")

func gcm(pass string, s *Sealed) (cipher.AEAD, error) {
	if s.KDF != "argon2id" || s.Memory < 19*1024 || s.Memory > 1<<20 || s.Time < 1 || s.Time > 10 || s.Threads < 1 || s.Threads > 16 || len(s.Salt) < 16 {
		return nil, errors.New("backup: unsupported key settings")
	}
	key := argon2.IDKey([]byte(pass), s.Salt, s.Time, s.Memory, s.Threads, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Seal encrypts plaintext with a key derived from pass.
func Seal(pass string, plaintext []byte) (*Sealed, error) {
	if len(pass) < MinPassphrase {
		return nil, errors.New("backup: passphrase too short")
	}
	s := &Sealed{KDF: "argon2id", Memory: 64 * 1024, Time: 3, Threads: 2, Salt: make([]byte, 16), Nonce: make([]byte, 12)}
	rand.Read(s.Salt)
	rand.Read(s.Nonce)
	g, err := gcm(pass, s)
	if err != nil {
		return nil, err
	}
	s.Data = g.Seal(nil, s.Nonce, plaintext, []byte("odrerir-backup"))
	b := base64.StdEncoding
	s.SaltB64, s.NonceB64, s.DataB64 = b.EncodeToString(s.Salt), b.EncodeToString(s.Nonce), b.EncodeToString(s.Data)
	return s, nil
}

// Open decrypts what Seal made.
func Open(pass string, s *Sealed) ([]byte, error) {
	b := base64.StdEncoding
	var err1, err2, err3 error
	s.Salt, err1 = b.DecodeString(s.SaltB64)
	s.Nonce, err2 = b.DecodeString(s.NonceB64)
	s.Data, err3 = b.DecodeString(s.DataB64)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, ErrPassphrase
	}
	g, err := gcm(pass, s)
	if err != nil {
		return nil, err
	}
	if len(s.Nonce) != g.NonceSize() {
		return nil, ErrPassphrase
	}
	out, err := g.Open(nil, s.Nonce, s.Data, []byte("odrerir-backup"))
	if err != nil {
		return nil, ErrPassphrase
	}
	return out, nil
}

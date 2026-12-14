package xwing

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
)

// The vector was made in the browser's library (noble ml_kem768_x25519
// and Web Crypto AES-GCM), so these tests prove both sides agree.
func load(t *testing.T) func(string) []byte {
	data, err := os.ReadFile("testdata/browser-vector.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]string
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	return func(k string) []byte {
		b, err := base64.StdEncoding.DecodeString(raw[k])
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
}

func TestBrowserVector(t *testing.T) {
	get := load(t)
	seed := get("seed")
	pk, err := PublicKey(seed)
	if err != nil || !bytes.Equal(pk, get("public_key")) {
		t.Fatalf("public key differs from the browser's: %v", err)
	}
	ss, err := Decapsulate(seed, get("cipher_text"))
	if err != nil || !bytes.Equal(ss, get("shared_secret")) {
		t.Fatalf("shared secret differs from the browser's: %v", err)
	}
	key, err := Open(seed, get("sealed"), []byte("odrerir-service-v1|org|file"))
	if err != nil || !bytes.Equal(key, get("key")) {
		t.Fatalf("browser-sealed key did not open: %v", err)
	}
}

func TestSealOpen(t *testing.T) {
	seed := NewSeed()
	pk, err := PublicKey(seed)
	if err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{7}, 32)
	sealed, err := Seal(pk, key, []byte("a"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Open(seed, sealed, []byte("a")); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("round trip: %v", err)
	}
	if _, err := Open(seed, sealed, []byte("b")); err == nil {
		t.Fatal("opened with other associated data")
	}
	if _, err := Open(NewSeed(), sealed, []byte("a")); err == nil {
		t.Fatal("opened with another key")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err := Open(seed, sealed, []byte("a")); err == nil {
		t.Fatal("opened a changed key")
	}
	if _, err := Seal(pk[:10], key, nil); err == nil {
		t.Fatal("sealed to a malformed key")
	}
}

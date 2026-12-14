// Package manifest checks the signed description of an uploaded file.
//
// The browser splits a file into fixed-size chunks, encrypts each one with
// a random file key K (AES-256-GCM), wraps K to the owner's public key
// (ML-KEM-768 + X25519) and signs a manifest with the owner's ML-DSA-65
// and Ed25519 keys. The server cannot read the file; it checks that the
// manifest names this file, owner and organization, that it lists exactly
// the chunks that were stored, and that both signatures are valid.
package manifest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/json"
	"errors"
)

// ChunkSize is the size of every plaintext chunk except the last.
const ChunkSize = 64 << 10

// MaxChunk is the largest stored chunk: a full chunk plus the GCM tag.
const MaxChunk = ChunkSize + 16

// SignatureContext separates manifest signatures from any other use of the
// same ML-DSA key.
const SignatureContext = "odrerir-manifest-v1"

// Manifest is the part of the signed document the server checks. The
// browser adds more (the wrapped key, the encrypted name and type) that the
// server stores without reading.
type Manifest struct {
	Version    int    `json:"v"`
	FileID     string `json:"file_id"`
	OrgID      string `json:"org_id"`
	OwnerID    string `json:"owner_id"`
	Cipher     string `json:"cipher"`
	ChunkSize  int    `json:"chunk_size"`
	ChunkCount int    `json:"chunk_count"`
	ChunksHash []byte `json:"chunks_hash"` // SHA-256 over the chunks' SHA-256 hashes, in order
	// Owner is K wrapped to the owner's public key; Meta is the file's name
	// and type, encrypted with K. Both must be present.
	Owner json.RawMessage `json:"owner_key"`
	Meta  []byte          `json:"meta"`
}

// Keys are the owner's public signing keys.
type Keys struct {
	MLDSA   []byte
	Ed25519 []byte
}

// Expect is what the manifest must say.
type Expect struct {
	FileID, OrgID, OwnerID string
	Hashes                 [][]byte // stored chunk hashes, by index
}

// ChunksHash is the hash that sums up the chunk hashes, in order.
func ChunksHash(hashes [][]byte) []byte {
	h := sha256.New()
	for _, x := range hashes {
		h.Write(x)
	}
	return h.Sum(nil)
}

// Check parses and checks a signed manifest.
func Check(data, sigMLDSA, sigEd25519 []byte, keys Keys, want Expect) (*Manifest, error) {
	if err := Verify(data, sigMLDSA, sigEd25519, keys); err != nil {
		return nil, err
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&m); err != nil {
		return nil, errors.New("The manifest is not valid.")
	}
	switch {
	case m.Version != 1 || m.Cipher != "AES-256-GCM" || m.ChunkSize != ChunkSize:
		return nil, errors.New("The manifest uses an unknown format.")
	case m.FileID != want.FileID || m.OrgID != want.OrgID || m.OwnerID != want.OwnerID:
		return nil, errors.New("The manifest belongs to another file.")
	case m.ChunkCount != len(want.Hashes) || m.ChunkCount == 0:
		return nil, errors.New("Some chunks are missing.")
	case !bytes.Equal(m.ChunksHash, ChunksHash(want.Hashes)):
		return nil, errors.New("The stored chunks do not match the manifest.")
	case len(m.Owner) == 0 || len(m.Meta) == 0:
		return nil, errors.New("The manifest is incomplete.")
	}
	return &m, nil
}

// Verify checks both signatures: a manifest counts only if both are valid.
func Verify(data, sigMLDSA, sigEd25519 []byte, keys Keys) error {
	pk, err := mldsa.NewPublicKey(mldsa.MLDSA65(), keys.MLDSA)
	if err != nil {
		return errors.New("The signing key is not valid.")
	}
	if err := mldsa.Verify(pk, data, sigMLDSA, &mldsa.Options{Context: SignatureContext}); err != nil {
		return errors.New("The manifest signature (ML-DSA) is not valid.")
	}
	if len(keys.Ed25519) != ed25519.PublicKeySize || !ed25519.Verify(keys.Ed25519, data, sigEd25519) {
		return errors.New("The manifest signature (Ed25519) is not valid.")
	}
	return nil
}

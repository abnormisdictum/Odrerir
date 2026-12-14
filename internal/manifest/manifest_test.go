package manifest

import (
	"encoding/json"
	"os"
	"testing"
)

// browser-vector.json was made with the same JavaScript libraries the web
// interface uses (web/static/vendor/noble), so this checks that the browser
// and the server agree on ML-DSA-65 and Ed25519 signatures.
type vector struct {
	Manifest      []byte   `json:"manifest"`
	MLDSAPublic   []byte   `json:"mldsa_public"`
	Ed25519Public []byte   `json:"ed25519_public"`
	SigMLDSA      []byte   `json:"sig_mldsa"`
	SigEd25519    []byte   `json:"sig_ed25519"`
	Hashes        [][]byte `json:"hashes"`
}

func load(t *testing.T) vector {
	b, err := os.ReadFile("testdata/browser-vector.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vector
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestBrowserManifestChecks(t *testing.T) {
	v := load(t)
	keys := Keys{MLDSA: v.MLDSAPublic, Ed25519: v.Ed25519Public}
	want := Expect{FileID: "f1", OrgID: "o1", OwnerID: "u1", ChunkSize: 65536, Hashes: v.Hashes}
	if _, err := Check(v.Manifest, v.SigMLDSA, v.SigEd25519, keys, want); err != nil {
		t.Fatal(err)
	}
	bad := func(name string, data, s1, s2 []byte, w Expect) {
		if _, err := Check(data, s1, s2, keys, w); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	tampered := append([]byte{}, v.Manifest...)
	tampered[10] ^= 1
	bad("changed manifest", tampered, v.SigMLDSA, v.SigEd25519, want)
	bad("missing ML-DSA", v.Manifest, nil, v.SigEd25519, want)
	bad("missing Ed25519", v.Manifest, v.SigMLDSA, nil, want)
	other := want
	other.FileID = "f2"
	bad("other file", v.Manifest, v.SigMLDSA, v.SigEd25519, other)
	other = want
	other.OwnerID = "u2"
	bad("other owner", v.Manifest, v.SigMLDSA, v.SigEd25519, other)
	other = want
	other.Hashes = v.Hashes[:1]
	bad("missing chunk", v.Manifest, v.SigMLDSA, v.SigEd25519, other)
	other = want
	other.Hashes = [][]byte{v.Hashes[1], v.Hashes[0]}
	bad("reordered chunks", v.Manifest, v.SigMLDSA, v.SigEd25519, other)
}

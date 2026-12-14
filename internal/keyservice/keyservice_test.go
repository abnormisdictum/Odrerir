package keyservice

import (
	"bytes"
	"context"
	"testing"

	"github.com/abnormisdictum/odrerir/internal/secretbox"
	"github.com/abnormisdictum/odrerir/internal/xwing"
)

type memKeys map[string][2][]byte

func (m memKeys) ServiceKey(_ context.Context, org string) ([]byte, []byte, bool, error) {
	k, ok := m[org]
	return k[0], k[1], ok, nil
}

func (m memKeys) AddServiceKey(_ context.Context, org string, pub, sealed []byte) error {
	if _, ok := m[org]; !ok {
		m[org] = [2][]byte{pub, sealed}
	}
	return nil
}

func TestRewrap(t *testing.T) {
	ctx := context.Background()
	box, _ := secretbox.New(bytes.Repeat([]byte{1}, 32))
	s := NewSoftware(memKeys{}, box)

	svc, err := s.PublicKey(ctx, "org1")
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := s.PublicKey(ctx, "org1"); !bytes.Equal(svc, again) {
		t.Fatal("the service key changed")
	}
	if other, _ := s.PublicKey(ctx, "org2"); bytes.Equal(svc, other) {
		t.Fatal("two organizations share a service key")
	}

	// The artist's browser wraps K to the service key.
	K := bytes.Repeat([]byte{9}, 32)
	wrapped, _ := xwing.Seal(svc, K, ServiceAAD("org1", "f1"))
	if err := s.Check(ctx, "org1", "f1", wrapped); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx, "org1", "f2", wrapped); err == nil {
		t.Fatal("a key wrapped for one track passed for another")
	}
	if err := s.Check(ctx, "org2", "f1", wrapped); err == nil {
		t.Fatal("another organization's service key opened the track key")
	}

	// A purchase wraps it to the listener, whose device opens it.
	seed := xwing.NewSeed()
	lk, _ := xwing.PublicKey(seed)
	out, err := s.Rewrap(ctx, Rewrap{OrgID: "org1", FileID: "f1", ListenerID: "u1", Wrapped: wrapped, ListenerKey: lk})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := xwing.Open(seed, out, ListenerAAD("org1", "f1", "u1")); err != nil || !bytes.Equal(got, K) {
		t.Fatalf("listener could not open the key: %v", err)
	}
	if _, err := xwing.Open(seed, out, ListenerAAD("org1", "f1", "u2")); err == nil {
		t.Fatal("the grant is not bound to its listener")
	}
}

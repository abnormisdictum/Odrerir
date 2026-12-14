// Package keyservice gives a listener the key of a track they bought.
//
// As the security design says (docs/design/security-and-delivery.md, 7.2),
// the artist's browser wraps each track key K to a service key of the
// organization. When a listener buys the track, the service unwraps K and
// wraps it again to the listener's own public key, so only the listener's
// device can open it. Every wrap is X-Wing (ML-KEM-768 + X25519), bound to
// the organization, the track and (for listeners) the listener.
//
// Software is the first key service: each organization's service key is a
// random X-Wing seed, sealed with the server's master key. An HSM or cloud
// KMS can take its place later behind the same Service interface, without
// changing the browser or the stored keys' format.
package keyservice

import (
	"context"
	"errors"

	"github.com/abnormisdictum/odrerir/internal/xwing"
)

// Service wraps track keys to listeners.
type Service interface {
	// PublicKey returns the organization's service public key, making the
	// key pair the first time it is asked for.
	PublicKey(ctx context.Context, orgID string) ([]byte, error)
	// Check says whether a track key an artist wrapped opens with the
	// organization's service key.
	Check(ctx context.Context, orgID, fileID string, wrapped []byte) error
	// Rewrap opens a track key wrapped to the service key and wraps it to
	// a listener's public key.
	Rewrap(ctx context.Context, r Rewrap) ([]byte, error)
}

// Rewrap is one listener's grant of one track.
type Rewrap struct {
	OrgID, FileID, ListenerID string
	Wrapped                   []byte // K wrapped to the organization's service key
	ListenerKey               []byte // the listener's X-Wing public key
}

// ErrNotConfigured means no key service is in use; grants wait.
var ErrNotConfigured = errors.New("keyservice: no key service is configured; the key waits")

// ServiceAAD binds a track key wrapped to the service key to its
// organization and track. The browser uses the same text.
func ServiceAAD(orgID, fileID string) []byte {
	return []byte("odrerir-service-v1|" + orgID + "|" + fileID)
}

// ListenerAAD binds a track key wrapped to a listener to the organization,
// the track and the listener. The browser uses the same text.
func ListenerAAD(orgID, fileID, listenerID string) []byte {
	return []byte("odrerir-grant-v1|" + orgID + "|" + fileID + "|" + listenerID)
}

// KeyStore keeps the organizations' sealed service keys.
type KeyStore interface {
	// ServiceKey reads an organization's key; found is false if it has none.
	ServiceKey(ctx context.Context, orgID string) (public, sealed []byte, found bool, err error)
	// AddServiceKey saves a new key unless the organization already has one.
	AddServiceKey(ctx context.Context, orgID string, public, sealed []byte) error
}

// Sealer seals values with the server's master key (secretbox.Box).
type Sealer interface {
	Seal(plaintext []byte, context string) []byte
	Open(sealed []byte, context string) ([]byte, error)
}

// Software keeps each organization's service key in the database, sealed
// with the master key. Anyone who holds both the database and the master
// key can unwrap the track keys of tracks on sale; an HSM would keep the
// service key out of reach even then.
type Software struct {
	keys KeyStore
	box  Sealer
}

// NewSoftware returns the software key service.
func NewSoftware(keys KeyStore, box Sealer) *Software { return &Software{keys: keys, box: box} }

func sealContext(orgID string) string { return "servicekey:" + orgID }

// PublicKey returns the organization's service public key.
func (s *Software) PublicKey(ctx context.Context, orgID string) ([]byte, error) {
	pub, _, err := s.ensure(ctx, orgID)
	return pub, err
}

// ensure loads the organization's key, making it the first time. If two
// requests make one at once, the first saved wins and both use it.
func (s *Software) ensure(ctx context.Context, orgID string) (public, sealed []byte, err error) {
	pub, sealed, found, err := s.keys.ServiceKey(ctx, orgID)
	if err != nil || found {
		return pub, sealed, err
	}
	seed := xwing.NewSeed()
	defer clear(seed)
	if pub, err = xwing.PublicKey(seed); err != nil {
		return nil, nil, err
	}
	if err := s.keys.AddServiceKey(ctx, orgID, pub, s.box.Seal(seed, sealContext(orgID))); err != nil {
		return nil, nil, err
	}
	pub, sealed, found, err = s.keys.ServiceKey(ctx, orgID)
	if err == nil && !found {
		err = errors.New("keyservice: the service key was not saved")
	}
	return pub, sealed, err
}

// open unwraps a track key with the organization's service key. The
// caller clears the key when done.
func (s *Software) open(ctx context.Context, orgID, fileID string, wrapped []byte) ([]byte, error) {
	_, sealed, found, err := s.keys.ServiceKey(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("keyservice: the organization has no service key")
	}
	seed, err := s.box.Open(sealed, sealContext(orgID))
	if err != nil {
		return nil, err
	}
	defer clear(seed)
	return xwing.Open(seed, wrapped, ServiceAAD(orgID, fileID))
}

// Check says whether a wrapped track key opens and is 32 bytes long.
func (s *Software) Check(ctx context.Context, orgID, fileID string, wrapped []byte) error {
	k, err := s.open(ctx, orgID, fileID, wrapped)
	if err != nil {
		return err
	}
	defer clear(k)
	if len(k) != 32 {
		return errors.New("keyservice: a track key is 32 bytes")
	}
	return nil
}

// Rewrap wraps a track key to a listener.
func (s *Software) Rewrap(ctx context.Context, r Rewrap) ([]byte, error) {
	k, err := s.open(ctx, r.OrgID, r.FileID, r.Wrapped)
	if err != nil {
		return nil, err
	}
	defer clear(k)
	return xwing.Seal(r.ListenerKey, k, ListenerAAD(r.OrgID, r.FileID, r.ListenerID))
}

// Off is a key service that is switched off: every grant waits.
type Off struct{}

func (Off) PublicKey(context.Context, string) ([]byte, error)   { return nil, ErrNotConfigured }
func (Off) Check(context.Context, string, string, []byte) error { return ErrNotConfigured }
func (Off) Rewrap(context.Context, Rewrap) ([]byte, error)      { return nil, ErrNotConfigured }

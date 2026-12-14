// Package keyservice gives a listener the key of a track they bought.
//
// As the security design says (docs/design/security-and-delivery.md, 7.2),
// the track key is wrapped to the artist and to a service key held in an
// HSM or KMS. On purchase, the service unwraps it and wraps it again to the
// listener's public key, ideally inside the HSM so the key never reaches
// server memory. No HSM or KMS has been chosen yet, so for now purchases
// wait here: the library entry is made with its key "waiting", and a key
// service, once configured, fills it in.
package keyservice

import (
	"context"
	"errors"
)

// Grant is one purchase whose track key the listener should get.
type Grant struct {
	OrgID, FileID, ListenerID, OrderID string
}

// Service wraps track keys to listeners.
type Service interface {
	Grant(ctx context.Context, g Grant) error
}

// ErrNotConfigured means no key service is set up yet; the grant waits.
var ErrNotConfigured = errors.New("keyservice: no key service is configured; the key waits")

// Waiting is the service in use until an HSM or KMS is chosen.
type Waiting struct{}

// Grant leaves the key waiting.
func (Waiting) Grant(context.Context, Grant) error { return ErrNotConfigured }

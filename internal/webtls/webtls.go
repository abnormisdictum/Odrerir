// Package webtls serves the web interface's certificate and applies
// certificate and post-quantum changes made in the web interface at once,
// without a restart.
//
// Whatever the chosen source, a name other than the public host (such as
// localhost) gets the server's self-made certificate. So an administrator
// on the server's own machine can always reach the settings to repair a
// wrong address or a certificate that does not work.
package webtls

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"slices"
	"sync/atomic"

	"golang.org/x/crypto/acme/autocert"

	"github.com/abnormisdictum/odrerir/internal/certs"
	"github.com/abnormisdictum/odrerir/internal/settings"
	"github.com/abnormisdictum/odrerir/internal/tlsconf"
)

// Cache keeps certificates and keys between restarts (in the database).
type Cache interface {
	Get(ctx context.Context, name string) ([]byte, error) // returns ErrMiss when absent
	Put(ctx context.Context, name string, data []byte) error
	Delete(ctx context.Context, name string) error
}

// ErrMiss is returned by a Cache for a missing item.
var ErrMiss = errors.New("webtls: not cached")

// Manager holds the TLS configuration in use.
type Manager struct {
	cache Cache
	cur   atomic.Pointer[tls.Config]
}

// New returns a Manager. Call Apply before serving.
func New(cache Cache) *Manager { return &Manager{cache: cache} }

// ServerConfig is the configuration to give http.Server: every handshake
// uses whatever Apply set last.
func (m *Manager) ServerConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			return m.cur.Load(), nil
		},
	}
}

// Apply switches to the certificate and key exchange in s.
func (m *Manager) Apply(ctx context.Context, s settings.Server) error {
	host := s.Host()
	self, err := m.selfMade(ctx, host)
	if err != nil {
		return err
	}
	primary := func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return self, nil }
	cfg := tlsconf.Server(s.PQOnly)
	switch s.TLS.Mode {
	case settings.TLSUpload:
		c, err := tls.X509KeyPair([]byte(s.TLS.CertPEM), []byte(s.TLS.KeyPEM))
		if err != nil {
			return err
		}
		primary = func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &c, nil }
	case settings.TLSACME:
		am := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(host),
			Cache:      acmeCache{m.cache},
			Email:      s.TLS.ACMEEmail,
		}
		primary = am.GetCertificate
		cfg.NextProtos = append(cfg.NextProtos, "acme-tls/1")
	}
	cfg.GetCertificate = func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
		if hello.ServerName == host {
			return primary(hello)
		}
		return self, nil
	}
	m.cur.Store(cfg)
	return nil
}

// selfMade returns the self-made certificate for host (plus localhost),
// making a new one when the host changed.
func (m *Manager) selfMade(ctx context.Context, host string) (*tls.Certificate, error) {
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	if host != "" && !slices.Contains(hosts, host) {
		hosts = append([]string{host}, hosts...)
	}
	var saved struct {
		Hosts     []string
		Cert, Key []byte
	}
	data, err := m.cache.Get(ctx, "self")
	if err == nil && json.Unmarshal(data, &saved) == nil && slices.Equal(saved.Hosts, hosts) {
		if c, err := tls.X509KeyPair(saved.Cert, saved.Key); err == nil {
			return &c, nil
		}
	} else if err != nil && !errors.Is(err, ErrMiss) {
		return nil, err
	}
	pair, err := certs.PublicSelfSigned(hosts)
	if err != nil {
		return nil, err
	}
	saved.Hosts, saved.Cert, saved.Key = hosts, pair.CertPEM, pair.KeyPEM
	if data, err = json.Marshal(saved); err != nil {
		return nil, err
	}
	if err := m.cache.Put(ctx, "self", data); err != nil {
		return nil, err
	}
	c, err := tls.X509KeyPair(pair.CertPEM, pair.KeyPEM)
	return &c, err
}

// acmeCache stores Let's Encrypt items in the same cache, under "acme:".
type acmeCache struct{ c Cache }

func (a acmeCache) Get(ctx context.Context, key string) ([]byte, error) {
	b, err := a.c.Get(ctx, "acme:"+key)
	if errors.Is(err, ErrMiss) {
		return nil, autocert.ErrCacheMiss
	}
	return b, err
}

func (a acmeCache) Put(ctx context.Context, key string, data []byte) error {
	return a.c.Put(ctx, "acme:"+key, data)
}

func (a acmeCache) Delete(ctx context.Context, key string) error {
	return a.c.Delete(ctx, "acme:"+key)
}

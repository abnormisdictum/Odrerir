package webtls

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/abnormisdictum/odrerir/internal/certs"
	"github.com/abnormisdictum/odrerir/internal/settings"
)

type memCache struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (c *memCache) Get(_ context.Context, n string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b, ok := c.m[n]; ok {
		return b, nil
	}
	return nil, ErrMiss
}
func (c *memCache) Put(_ context.Context, n string, b []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[n] = b
	return nil
}
func (c *memCache) Delete(_ context.Context, n string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, n)
	return nil
}

// serve starts an HTTPS server using m and returns its address.
func serve(t *testing.T, m *Manager) string {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.TLS = m.ServerConfig()
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

// leaf connects with the given server name and returns the certificate's
// first DNS name and the key exchange used.
func leaf(t *testing.T, addr, name string, groups ...tls.CurveID) (string, tls.CurveID, error) {
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true, ServerName: name, CurvePreferences: groups})
	if err != nil {
		return "", 0, err
	}
	defer conn.Close()
	cs := conn.ConnectionState()
	return cs.PeerCertificates[0].Subject.CommonName, cs.CurveID, nil
}

func TestApplySwitchesWithoutRestart(t *testing.T) {
	ctx := context.Background()
	m := New(&memCache{m: map[string][]byte{}})
	s := settings.Defaults("https://music.example.org")
	if err := m.Apply(ctx, s); err != nil {
		t.Fatal(err)
	}
	addr := serve(t, m)
	if cn, curve, err := leaf(t, addr, "music.example.org"); err != nil || cn != "music.example.org" || curve != tls.X25519MLKEM768 {
		t.Fatalf("self-made: %q %v %v", cn, curve, err)
	}
	if _, _, err := leaf(t, addr, "music.example.org", tls.X25519); err == nil {
		t.Fatal("X25519 alone accepted while post-quantum only")
	}

	// Upload a certificate and allow X25519: both apply to the next handshake.
	up, err := certs.PublicSelfSigned([]string{"uploaded.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	s.PQOnly = false
	s.TLS = settings.TLS{Mode: settings.TLSUpload, CertPEM: string(up.CertPEM), KeyPEM: string(up.KeyPEM)}
	if err := m.Apply(ctx, s); err != nil {
		t.Fatal(err)
	}
	if cn, _, err := leaf(t, addr, "music.example.org", tls.X25519); err != nil || cn != "uploaded.example.org" {
		t.Fatalf("uploaded: %q %v", cn, err)
	}
	// Other names (localhost) keep the self-made certificate, for repairs.
	if cn, _, err := leaf(t, addr, "localhost"); err != nil || cn != "music.example.org" {
		t.Fatalf("localhost: %q %v", cn, err)
	}
}

func TestSelfMadeIsReusedUntilHostChanges(t *testing.T) {
	ctx := context.Background()
	m := New(&memCache{m: map[string][]byte{}})
	a, _ := m.selfMade(ctx, "a.example.org")
	b, _ := m.selfMade(ctx, "a.example.org")
	c, _ := m.selfMade(ctx, "c.example.org")
	if string(a.Certificate[0]) != string(b.Certificate[0]) {
		t.Fatal("certificate not reused")
	}
	if string(a.Certificate[0]) == string(c.Certificate[0]) {
		t.Fatal("certificate not renewed for a new host")
	}
}

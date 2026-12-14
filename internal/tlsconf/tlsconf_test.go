package tlsconf

import (
	"crypto/tls"
	"os"
	"path/filepath"
	"testing"

	"github.com/abnormisdictum/odrerir/internal/certs"
)

// TestPinnedHandshake runs a real TLS handshake with the pinned ML-DSA
// certificate and checks that it is post-quantum end to end.
func TestPinnedHandshake(t *testing.T) {
	pair, err := certs.InternalPinned([]string{"db"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pin := filepath.Join(dir, "db.crt")
	os.WriteFile(pin, pair.CertPEM, 0o600)
	kp, _ := tls.X509KeyPair(pair.CertPEM, pair.KeyPEM)
	srvCfg := Server(true)
	srvCfg.Certificates = []tls.Certificate{kp}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srvCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			c.(*tls.Conn).Handshake()
			c.Close()
		}
	}()
	cli, err := Client(pin, "db")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", ln.Addr().String(), cli)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	st := conn.ConnectionState()
	if st.CurveID != tls.X25519MLKEM768 || st.Version != tls.VersionTLS13 {
		t.Fatalf("got group %v version %x", st.CurveID, st.Version)
	}
	if st.CipherSuite != tls.TLS_AES_256_GCM_SHA384 && st.CipherSuite != tls.TLS_CHACHA20_POLY1305_SHA256 {
		t.Fatalf("negotiated %s, want a 256-bit cipher", tls.CipherSuiteName(st.CipherSuite))
	}

	// A different certificate must be refused.
	other, _ := certs.InternalPinned([]string{"db"})
	os.WriteFile(pin, other.CertPEM, 0o600)
	cli, _ = Client(pin, "db")
	go func() {
		c, err := ln.Accept()
		if err == nil {
			c.(*tls.Conn).Handshake()
			c.Close()
		}
	}()
	if c, err := tls.Dial("tcp", ln.Addr().String(), cli); err == nil {
		c.Close()
		t.Fatal("handshake with an unpinned certificate succeeded")
	}
}

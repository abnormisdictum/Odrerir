package settings

import (
	"testing"

	"github.com/abnormisdictum/odrerir/internal/certs"
)

func TestValidate(t *testing.T) {
	pair, err := certs.PublicSelfSigned([]string{"music.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	ok := func(s Server) Server { s.PQOnly = true; return s }
	cases := []struct {
		name string
		s    Server
		good bool
	}{
		{"defaults", Defaults(""), true},
		{"path in address", ok(Server{PublicURL: "https://a.example.org/x", TLS: TLS{Mode: TLSSelf}, Backup: Backup{Mode: BackupNone}}), false},
		{"plain http", ok(Server{PublicURL: "http://a.example.org", TLS: TLS{Mode: TLSSelf}, Backup: Backup{Mode: BackupNone}}), false},
		{"acme on localhost", ok(Server{PublicURL: "https://localhost:8443", TLS: TLS{Mode: TLSACME}, Backup: Backup{Mode: BackupNone}}), false},
		{"acme on IP", ok(Server{PublicURL: "https://192.0.2.1", TLS: TLS{Mode: TLSACME}, Backup: Backup{Mode: BackupNone}}), false},
		{"acme on domain", ok(Server{PublicURL: "https://music.example.org", TLS: TLS{Mode: TLSACME}, Backup: Backup{Mode: BackupNone}}), true},
		{"upload pair", ok(Server{PublicURL: "https://music.example.org", TLS: TLS{Mode: TLSUpload, CertPEM: string(pair.CertPEM), KeyPEM: string(pair.KeyPEM)}, Backup: Backup{Mode: BackupNone}}), true},
		{"upload without key", ok(Server{PublicURL: "https://music.example.org", TLS: TLS{Mode: TLSUpload, CertPEM: string(pair.CertPEM)}, Backup: Backup{Mode: BackupNone}}), false},
		{"custom backup without keys", ok(Server{PublicURL: "https://a.example.org", TLS: TLS{Mode: TLSSelf}, Backup: Backup{Mode: BackupCustom, Endpoint: "https://b.example.org:8333"}}), false},
		{"custom backup over http", ok(Server{PublicURL: "https://a.example.org", TLS: TLS{Mode: TLSSelf}, Backup: Backup{Mode: BackupCustom, Endpoint: "http://b.example.org", AccessKey: "a", SecretKey: "b"}}), false},
		{"custom backup", ok(Server{PublicURL: "https://a.example.org", TLS: TLS{Mode: TLSSelf}, Backup: Backup{Mode: BackupCustom, Endpoint: "https://b.example.org:8333", AccessKey: "a", SecretKey: "b"}}), true},
		{"unknown mode", ok(Server{PublicURL: "https://a.example.org", TLS: TLS{Mode: "x"}, Backup: Backup{Mode: BackupNone}}), false},
	}
	for _, c := range cases {
		if err := c.s.Validate(); (err == nil) != c.good {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.good)
		}
	}
}

func TestValidateDropsUnusedSecrets(t *testing.T) {
	s := Server{PublicURL: "https://a.example.org/", TLS: TLS{Mode: TLSSelf, KeyPEM: "old key"}, Backup: Backup{Mode: BackupNone, SecretKey: "old"}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.TLS.KeyPEM != "" || s.Backup.SecretKey != "" || s.PublicURL != "https://a.example.org" {
		t.Fatalf("not tidied: %+v", s)
	}
}

func TestKeepSecretsAndPublic(t *testing.T) {
	old := Server{TLS: TLS{Mode: TLSUpload, CertPEM: "C", KeyPEM: "K"}, Backup: Backup{Mode: BackupCustom, Endpoint: "https://b", SecretKey: "S"}}
	in := old.Public()
	if in.TLS.KeyPEM != "" || in.Backup.SecretKey != "" {
		t.Fatal("Public leaks secrets")
	}
	in.KeepSecrets(old)
	if in.TLS.KeyPEM != "K" || in.Backup.SecretKey != "S" {
		t.Fatal("secrets not kept")
	}
	// A different certificate or backup address must not reuse the old secrets.
	in = old.Public()
	in.TLS.CertPEM, in.Backup.Endpoint = "other", "https://other"
	in.KeepSecrets(old)
	if in.TLS.KeyPEM != "" || in.Backup.SecretKey != "" {
		t.Fatal("old secrets reused for new certificate or store")
	}
}

func TestTrustedProxies(t *testing.T) {
	s := Defaults("https://music.example.org")
	s.Proxies = []string{" 172.18.0.5 ", "10.1.2.3/16"}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.Proxies[0] != "172.18.0.5/32" || s.Proxies[1] != "10.1.0.0/16" || len(s.TrustedProxies()) != 2 {
		t.Fatalf("not tidied: %v", s.Proxies)
	}
	for _, bad := range []string{"proxy.example.org", "0.0.0.0/0", "10.0.0.0/7", "::/0", "2001:db8::/31"} {
		s.Proxies = []string{bad}
		if s.Validate() == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

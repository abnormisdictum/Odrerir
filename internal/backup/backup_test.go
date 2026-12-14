package backup

import (
	"strings"
	"testing"
)

type server struct {
	PublicURL string `yaml:"public_url"`
	PQOnly    bool   `yaml:"pq_only"`
}

func TestRoundTripWithSecrets(t *testing.T) {
	f := File{Server: server{"https://a.example.org", true}, Organizations: []Organization{{Slug: "x", Name: "X", SSO: &SSO{Issuer: "https://idp", ClientID: "c"}}}}
	data, err := Write(f, Secrets{TLSKeyPEM: "KEY", SSOSecrets: map[string]string{"x": "s3cret"}}, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"KEY", "s3cret"} {
		if strings.Contains(string(data), leak) {
			t.Fatalf("secret %q in plain text:\n%s", leak, data)
		}
	}
	var s server
	got, sec, err := Read(data, &s, nil, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if s.PublicURL != "https://a.example.org" || !s.PQOnly || got.Organizations[0].SSO.ClientID != "c" {
		t.Fatalf("lost settings: %+v %+v", s, got)
	}
	if sec.TLSKeyPEM != "KEY" || sec.SSOSecrets["x"] != "s3cret" {
		t.Fatalf("lost secrets: %+v", sec)
	}
	if _, _, err := Read(data, &s, nil, "wrong passphrase!"); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
	// Without a passphrase the settings still import, secrets are empty.
	if _, sec, err := Read(data, &s, nil, ""); err != nil || sec.TLSKeyPEM != "" {
		t.Fatal(err, sec)
	}
}

func TestNoPassphraseMeansNoSecrets(t *testing.T) {
	data, err := Write(File{}, Secrets{TLSKeyPEM: "KEY"}, "")
	if err != nil || strings.Contains(string(data), "KEY") || strings.Contains(string(data), "secrets") {
		t.Fatalf("%v\n%s", err, data)
	}
	if _, err := Write(File{}, Secrets{}, "short"); err == nil {
		t.Fatal("short passphrase accepted")
	}
}

func TestRejectsOtherFiles(t *testing.T) {
	for _, in := range []string{"", "a: b", "odrerir_settings: odrerir settings backup\nversion: 99\n", "\x00\x01"} {
		if _, _, err := Read([]byte(in), nil, nil, ""); err == nil {
			t.Errorf("accepted %q", in)
		}
	}
}

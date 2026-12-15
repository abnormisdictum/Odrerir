// Package settings holds the server settings that administrators change in
// the web interface: the address, the certificate, the post-quantum switch,
// the trusted reverse proxies and the backup store. It only describes and checks them; applying them
// is up to the parts that use them.
package settings

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"

	"github.com/abnormisdictum/odrerir/internal/clientip"
)

// Certificate sources.
const (
	TLSSelf   = "self"   // a certificate the server makes for itself
	TLSUpload = "upload" // a certificate and key the administrator uploads
	TLSACME   = "acme"   // a free certificate from Let's Encrypt
)

// Backup store choices.
const (
	BackupNone    = "none"
	BackupBundled = "bundled" // the second store that ships with Odrerir
	BackupCustom  = "custom"  // any S3-compatible store
)

// Server is the whole set of server settings.
type Server struct {
	PublicURL string `json:"public_url" yaml:"public_url"`
	PQOnly    bool   `json:"pq_only" yaml:"pq_only"`
	TLS       TLS    `json:"tls" yaml:"tls"`
	Backup    Backup `json:"backup" yaml:"backup"`
	// Proxies are the reverse proxies in front of Odrerir (addresses or
	// networks). Only requests from them may say, in X-Forwarded-For,
	// which visitor they carry.
	Proxies []string `json:"trusted_proxies" yaml:"trusted_proxies,omitempty"`
}

// TLS says where the web certificate comes from.
type TLS struct {
	Mode      string `json:"mode" yaml:"mode"`
	ACMEEmail string `json:"acme_email,omitempty" yaml:"acme_email,omitempty"`
	CertPEM   string `json:"cert_pem,omitempty" yaml:"cert_pem,omitempty"`
	KeyPEM    string `json:"key_pem,omitempty" yaml:"-"` // secret
}

// Backup describes the backup store.
type Backup struct {
	Mode      string `json:"mode" yaml:"mode"`
	Endpoint  string `json:"endpoint,omitempty" yaml:"endpoint,omitempty"`
	AccessKey string `json:"access_key,omitempty" yaml:"access_key,omitempty"`
	SecretKey string `json:"secret_key,omitempty" yaml:"-"` // secret
	CertPEM   string `json:"cert_pem,omitempty" yaml:"cert_pem,omitempty"`
}

// Defaults are the settings of a new install.
func Defaults(publicURL string) Server {
	if publicURL == "" {
		publicURL = "https://localhost:8443"
	}
	return Server{
		PublicURL: publicURL,
		PQOnly:    true,
		TLS:       TLS{Mode: TLSSelf},
		Backup:    Backup{Mode: BackupNone},
	}
}

// Host returns the host name of the public address, without the port.
func (s Server) Host() string {
	u, err := url.Parse(s.PublicURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// Validate checks the settings and tidies the address.
func (s *Server) Validate() error {
	u, err := url.Parse(strings.TrimSpace(s.PublicURL))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("The web address must look like https://music.example.org (no path).")
	}
	s.PublicURL = "https://" + u.Host
	switch s.TLS.Mode {
	case TLSSelf:
		s.TLS.CertPEM, s.TLS.KeyPEM, s.TLS.ACMEEmail = "", "", ""
	case TLSUpload:
		if _, err := tls.X509KeyPair([]byte(s.TLS.CertPEM), []byte(s.TLS.KeyPEM)); err != nil {
			return errors.New("The certificate and private key do not fit together, or are not PEM files.")
		}
		s.TLS.ACMEEmail = ""
	case TLSACME:
		if net.ParseIP(u.Hostname()) != nil || !strings.Contains(u.Hostname(), ".") {
			return errors.New("Let's Encrypt needs a public domain name in the web address, not an IP address or localhost.")
		}
		s.TLS.CertPEM, s.TLS.KeyPEM = "", ""
	default:
		return errors.New("Choose where the certificate comes from.")
	}
	if err := s.validateProxies(); err != nil {
		return err
	}
	switch s.Backup.Mode {
	case BackupNone, BackupBundled:
		s.Backup = Backup{Mode: s.Backup.Mode}
	case BackupCustom:
		b, err := url.Parse(s.Backup.Endpoint)
		if err != nil || b.Scheme != "https" || b.Hostname() == "" || (b.Path != "" && b.Path != "/") {
			return errors.New("The backup store address must look like https://backup.example.org:8333.")
		}
		s.Backup.Endpoint = "https://" + b.Host
		if s.Backup.AccessKey == "" || s.Backup.SecretKey == "" {
			return errors.New("Enter the backup store's access key and secret key.")
		}
		if strings.TrimSpace(s.Backup.CertPEM) != "" {
			if _, err := ParseCert(s.Backup.CertPEM); err != nil {
				return errors.New("The backup store's certificate is not a PEM certificate.")
			}
		}
	default:
		return errors.New("Choose a backup store.")
	}
	return nil
}

// ParseCert reads the first certificate in a PEM text.
func ParseCert(p string) (*x509.Certificate, error) {
	block, _ := pem.Decode([]byte(p))
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("no PEM certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

// KeepSecrets fills empty secret fields of s from old, so a form that does
// not send secrets back does not erase them.
func (s *Server) KeepSecrets(old Server) {
	if s.TLS.Mode == TLSUpload && s.TLS.KeyPEM == "" && s.TLS.CertPEM == old.TLS.CertPEM {
		s.TLS.KeyPEM = old.TLS.KeyPEM
	}
	if s.Backup.Mode == BackupCustom && s.Backup.SecretKey == "" && s.Backup.Endpoint == old.Backup.Endpoint {
		s.Backup.SecretKey = old.Backup.SecretKey
	}
}

// maxProxies caps the trusted proxy list; a real setup has one or two.
const maxProxies = 20

// validateProxies checks the trusted proxy list and writes it in its
// standard form. A network wider than /8 (IPv4) or /32 (IPv6) would let
// much of the internet claim any address, so it is refused.
func (s *Server) validateProxies() error {
	if len(s.Proxies) > maxProxies {
		return fmt.Errorf("Name at most %d reverse proxies.", maxProxies)
	}
	ps, bad := clientip.ParsePrefixes(s.Proxies)
	if bad != "" {
		return fmt.Errorf("%q is not an IP address or network (like 172.18.0.5 or 172.18.0.0/16).", bad)
	}
	s.Proxies = make([]string, len(ps))
	for i, p := range ps {
		if (p.Addr().Is4() && p.Bits() < 8) || (p.Addr().Is6() && p.Bits() < 32) {
			return fmt.Errorf("%s is too wide for a reverse proxy. Name the proxy's own address.", p)
		}
		s.Proxies[i] = p.String()
	}
	return nil
}

// TrustedProxies returns the checked trusted proxy networks.
func (s Server) TrustedProxies() []netip.Prefix {
	ps, _ := clientip.ParsePrefixes(s.Proxies)
	return ps
}

// Public returns a copy without secrets, for showing in the web interface.
func (s Server) Public() Server {
	s.TLS.KeyPEM = ""
	s.Backup.SecretKey = ""
	return s
}

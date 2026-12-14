// Package config reads settings from environment variables.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Config holds the server settings.
type Config struct {
	PublicURL    *url.URL // where users reach the web interface, e.g. https://music.example.org
	Listen       string   // address to listen on, e.g. :8443
	TLSCertFile  string   // PEM certificate chain for HTTPS
	TLSKeyFile   string   // PEM private key for HTTPS
	ACMEDomain   string   // if set, get a certificate automatically (Let's Encrypt)
	ACMEEmail    string
	ACMECacheDir string
	PQOnly       bool   // allow only the hybrid post-quantum key exchange
	MasterKey    []byte // 32 bytes, seals secrets stored in the database
	DBURL        string // primary (read-write) PostgreSQL URL, without password
	DBReadURL    string // optional replica URL for reads; defaults to DBURL
	DBPassword   string
	DBCAFile     string // CA that signed the database certificate

	S3       S3Target  // main object store (required)
	S3Backup *S3Target // optional separate backup store
}

// S3Target is one S3-compatible endpoint.
type S3Target struct {
	Endpoint  string
	Region    string
	AccessKey string
	SecretKey string
	CAFile    string
}

// Env returns the variable or a default.
func Env(name, def string) string {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		return v
	}
	return def
}

// ReadSecret reads a secret file named by an environment variable and trims
// the trailing newline. Secrets are passed as files, never as values in the
// environment, so they do not show up in process listings or `docker inspect`.
func ReadSecret(envName string) (string, error) {
	path := os.Getenv(envName)
	if path == "" {
		return "", fmt.Errorf("%s is not set", envName)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s: %w", envName, err)
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

// Load reads the server configuration.
func Load() (*Config, error) {
	c := &Config{
		Listen:       Env("ODRERIR_LISTEN", ":8443"),
		TLSCertFile:  Env("ODRERIR_TLS_CERT_FILE", ""),
		TLSKeyFile:   Env("ODRERIR_TLS_KEY_FILE", ""),
		ACMEDomain:   Env("ODRERIR_ACME_DOMAIN", ""),
		ACMEEmail:    Env("ODRERIR_ACME_EMAIL", ""),
		ACMECacheDir: Env("ODRERIR_ACME_CACHE_DIR", "/var/lib/odrerir/acme"),
		PQOnly:       Env("ODRERIR_TLS_PQ_ONLY", "true") == "true",
		DBURL:        Env("ODRERIR_DB_URL", ""),
		DBCAFile:     Env("ODRERIR_DB_CA_FILE", ""),
	}
	c.DBReadURL = Env("ODRERIR_DB_READ_URL", c.DBURL)

	u, err := url.Parse(Env("ODRERIR_PUBLIC_URL", ""))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("ODRERIR_PUBLIC_URL must be an https:// URL")
	}
	c.PublicURL = u

	if c.ACMEDomain == "" && (c.TLSCertFile == "" || c.TLSKeyFile == "") {
		return nil, errors.New("set ODRERIR_TLS_CERT_FILE and ODRERIR_TLS_KEY_FILE, or ODRERIR_ACME_DOMAIN")
	}
	if c.DBURL == "" || c.DBCAFile == "" {
		return nil, errors.New("ODRERIR_DB_URL and ODRERIR_DB_CA_FILE are required")
	}
	if c.DBPassword, err = ReadSecret("ODRERIR_DB_PASSWORD_FILE"); err != nil {
		return nil, err
	}
	mk, err := ReadSecret("ODRERIR_MASTER_KEY_FILE")
	if err != nil {
		return nil, err
	}
	if c.MasterKey, err = base64.StdEncoding.DecodeString(mk); err != nil || len(c.MasterKey) != 32 {
		return nil, errors.New("master key must be 32 bytes, base64 encoded")
	}
	s3, err := loadS3("ODRERIR_S3")
	if err != nil {
		return nil, err
	}
	if s3 == nil {
		return nil, errors.New("ODRERIR_S3_ENDPOINT is required")
	}
	c.S3 = *s3
	if c.S3Backup, err = loadS3("ODRERIR_S3_BACKUP"); err != nil {
		return nil, err
	}
	return c, nil
}

// loadS3 reads PREFIX_ENDPOINT, PREFIX_CA_FILE and the key files. It returns
// nil when PREFIX_ENDPOINT is empty.
func loadS3(prefix string) (*S3Target, error) {
	t := &S3Target{
		Endpoint: Env(prefix+"_ENDPOINT", ""),
		Region:   Env(prefix+"_REGION", "us-east-1"),
		CAFile:   Env(prefix+"_CA_FILE", ""),
	}
	if t.Endpoint == "" {
		return nil, nil
	}
	if t.CAFile == "" {
		return nil, fmt.Errorf("%s_CA_FILE is required", prefix)
	}
	var err error
	if t.AccessKey, err = ReadSecret(prefix + "_ACCESS_KEY_FILE"); err != nil {
		return nil, err
	}
	if t.SecretKey, err = ReadSecret(prefix + "_SECRET_KEY_FILE"); err != nil {
		return nil, err
	}
	return t, nil
}

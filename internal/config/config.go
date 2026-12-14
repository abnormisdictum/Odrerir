// Package config reads settings from environment variables.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Config holds what the server needs before it can read its database.
// Everything else (address, certificate, backup store, policies) is set in
// the web interface and kept in the database.
type Config struct {
	// PublicURL is the web address to start with, until an administrator
	// sets one in the web interface.
	PublicURL  string
	Listen     string // address to listen on, e.g. :8443
	MasterKey  []byte // 32 bytes, seals secrets stored in the database
	DBURL      string // primary (read-write) PostgreSQL URL, without password
	DBReadURL  string // optional replica URL for reads; defaults to DBURL
	DBPassword string
	DBCAFile   string // CA that signed the database certificate

	S3            S3Target  // main object store (required)
	BundledBackup *S3Target // the backup store shipped alongside, if any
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
		PublicURL: Env("ODRERIR_PUBLIC_URL", "https://localhost:8443"),
		Listen:    Env("ODRERIR_LISTEN", ":8443"),
		DBURL:     Env("ODRERIR_DB_URL", ""),
		DBCAFile:  Env("ODRERIR_DB_CA_FILE", ""),
	}
	c.DBReadURL = Env("ODRERIR_DB_READ_URL", c.DBURL)
	var err error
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
	if c.BundledBackup, err = loadS3("ODRERIR_S3_BACKUP"); err != nil {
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

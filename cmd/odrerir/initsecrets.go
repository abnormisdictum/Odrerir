package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/abnormisdictum/odrerir/internal/certs"
)

// Owners of the files inside the containers.
const (
	uidPostgres = 999   // the postgres user in the official image
	uidOdrerir  = 65532 // the nonroot user in the server image
	uidStorage  = 1000  // the seaweed user in the SeaweedFS image
)

// storageSecurity is SeaweedFS's security.toml: TLS 1.3 only.
const storageSecurity = `[tls]
min_version = "TLS 1.3"
`

// storageIdentity is SeaweedFS's S3 access configuration: one account,
// for the Odrerir server.
func storageIdentity(accessKey, secretKey string) []byte {
	return []byte(fmt.Sprintf(`{"identities":[{"name":"odrerir","credentials":[{"accessKey":%q,"secretKey":%q}],"actions":["Admin","Read","List","Tagging","Write"]}]}`+"\n", accessKey, secretKey))
}

const pgHBA = `# Only TLS connections, only SCRAM-SHA-256 passwords.
local   all  all                scram-sha-256
hostssl all  all  0.0.0.0/0     scram-sha-256
hostssl all  all  ::/0          scram-sha-256
`

// secretFile is one file to write.
type secretFile struct {
	path string
	data []byte
	uid  int
	mode os.FileMode
}

// initSecrets creates the secrets a docker compose install needs. Secrets
// come in groups (database and web, main store, backup store); each group
// is created once, so running this again never changes an existing secret,
// and an upgrade that adds a group only adds that group.
//
// Layout (each folder is mounted only into the container that needs it):
//
//	postgres/        server.crt server.key pg_hba.conf owner_password
//	migrate/         owner_password app_password db.crt (pinned database certificate)
//	app/             master.key db_password db.crt tls.crt tls.key
//	                 s3.crt s3_access_key s3_secret_key (and s3-backup*)
//	storage/         s3.crt s3.key s3.json security.toml (main object store)
//	storage-backup/  the same, for the optional backup store
func initSecrets(args []string) error {
	fs := flag.NewFlagSet("init-secrets", flag.ExitOnError)
	dir := fs.String("dir", "/secrets", "folder to write secrets into")
	dbHost := fs.String("db-host", "postgres", "database host name")
	public := fs.String("public-hosts", "localhost,127.0.0.1", "comma-separated names for the self-signed web certificate")
	fs.Parse(args)

	groups := []struct {
		marker string
		make   func() ([]secretFile, error)
	}{
		{"initialized", func() ([]secretFile, error) { return coreSecrets(*dbHost, strings.Split(*public, ",")) }},
		{"initialized-storage", func() ([]secretFile, error) { return storageSecrets("storage", "s3") }},
		{"initialized-storage-backup", func() ([]secretFile, error) { return storageSecrets("storage-backup", "s3-backup") }},
	}
	for _, g := range groups {
		marker := filepath.Join(*dir, g.marker)
		if _, err := os.Stat(marker); err == nil {
			continue
		}
		files, err := g.make()
		if err != nil {
			return err
		}
		if err := writeSecrets(*dir, files); err != nil {
			return err
		}
		if err := os.WriteFile(marker, []byte("ok\n"), 0o644); err != nil {
			return err
		}
		fmt.Println("created secrets:", g.marker)
	}
	return nil
}

// coreSecrets makes the database passwords and certificate, the web
// certificate and the master key.
func coreSecrets(dbHost string, publicHosts []string) ([]secretFile, error) {
	ownerPW, appPW, master := randomB64(32), randomB64(32), randomB64(32)
	pgPair, err := certs.InternalPinned([]string{dbHost})
	if err != nil {
		return nil, err
	}
	webPair, err := certs.PublicSelfSigned(publicHosts)
	if err != nil {
		return nil, err
	}
	return []secretFile{
		{"postgres/server.crt", pgPair.CertPEM, uidPostgres, 0o644},
		{"postgres/server.key", pgPair.KeyPEM, uidPostgres, 0o600},
		{"postgres/pg_hba.conf", []byte(pgHBA), uidPostgres, 0o644},
		{"postgres/owner_password", []byte(ownerPW), uidPostgres, 0o600},
		{"migrate/owner_password", []byte(ownerPW), uidOdrerir, 0o600},
		{"migrate/app_password", []byte(appPW), uidOdrerir, 0o600},
		{"migrate/db.crt", pgPair.CertPEM, uidOdrerir, 0o644},
		{"app/db_password", []byte(appPW), uidOdrerir, 0o600},
		{"app/db.crt", pgPair.CertPEM, uidOdrerir, 0o644},
		{"app/tls.crt", webPair.CertPEM, uidOdrerir, 0o644},
		{"app/tls.key", webPair.KeyPEM, uidOdrerir, 0o600},
		{"app/master.key", []byte(master), uidOdrerir, 0o600},
	}, nil
}

// storageSecrets makes an object store's certificate (pinned by the
// server, ML-DSA-65 key) and its S3 access key.
func storageSecrets(host, prefix string) ([]secretFile, error) {
	pair, err := certs.InternalPinned([]string{host})
	if err != nil {
		return nil, err
	}
	access, secret := randomHex(16), randomHex(32)
	return []secretFile{
		{"app/" + prefix + ".crt", pair.CertPEM, uidOdrerir, 0o644},
		{"app/" + prefix + "_access_key", []byte(access), uidOdrerir, 0o600},
		{"app/" + prefix + "_secret_key", []byte(secret), uidOdrerir, 0o600},
		{host + "/s3.crt", pair.CertPEM, uidStorage, 0o644},
		{host + "/s3.key", pair.KeyPEM, uidStorage, 0o600},
		{host + "/s3.json", storageIdentity(access, secret), uidStorage, 0o600},
		{host + "/security.toml", []byte(storageSecurity), uidStorage, 0o644},
	}, nil
}

// writeSecrets writes files and gives each folder and file to its user.
func writeSecrets(dir string, files []secretFile) error {
	for _, f := range files {
		p := filepath.Join(dir, f.path)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(p, f.data, f.mode); err != nil {
			return err
		}
		for _, q := range []string{filepath.Dir(p), p} {
			if err := os.Chown(q, f.uid, f.uid); err != nil && !errors.Is(err, os.ErrPermission) {
				return err
			}
		}
	}
	return nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func randomB64(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

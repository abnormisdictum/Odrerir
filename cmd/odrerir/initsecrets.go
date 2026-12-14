package main

import (
	"crypto/rand"
	"encoding/base64"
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
)

const pgHBA = `# Only TLS connections, only SCRAM-SHA-256 passwords.
local   all  all                scram-sha-256
hostssl all  all  0.0.0.0/0     scram-sha-256
hostssl all  all  ::/0          scram-sha-256
`

// initSecrets creates every secret a docker compose install needs, once.
// Existing files are never overwritten, so running it again is safe.
//
// Layout (each folder is mounted only into the container that needs it):
//
//	postgres/  server.crt server.key pg_hba.conf owner_password
//	migrate/   owner_password app_password db.crt (the pinned database certificate)
//	app/       master.key db_password db.crt tls.crt tls.key
func initSecrets(args []string) error {
	fs := flag.NewFlagSet("init-secrets", flag.ExitOnError)
	dir := fs.String("dir", "/secrets", "folder to write secrets into")
	dbHost := fs.String("db-host", "postgres", "database host name")
	public := fs.String("public-hosts", "localhost,127.0.0.1", "comma-separated names for the self-signed web certificate")
	fs.Parse(args)

	done := filepath.Join(*dir, "initialized")
	if _, err := os.Stat(done); err == nil {
		fmt.Println("secrets already exist; nothing to do")
		return nil
	}
	for _, d := range []string{"postgres", "migrate", "app"} {
		if err := os.MkdirAll(filepath.Join(*dir, d), 0o700); err != nil {
			return err
		}
	}
	ownerPW, appPW, master := randomB64(32), randomB64(32), randomB64(32)

	pgPair, err := certs.InternalPinned([]string{*dbHost})
	if err != nil {
		return err
	}
	webPair, err := certs.PublicSelfSigned(strings.Split(*public, ","))
	if err != nil {
		return err
	}

	files := []struct {
		path string
		data []byte
		uid  int
		mode os.FileMode
	}{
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
	}
	for _, f := range files {
		p := filepath.Join(*dir, f.path)
		if err := os.WriteFile(p, f.data, f.mode); err != nil {
			return err
		}
		if err := os.Chown(p, f.uid, f.uid); err != nil && !errors.Is(err, os.ErrPermission) {
			return err
		}
	}
	for d, uid := range map[string]int{"postgres": uidPostgres, "migrate": uidOdrerir, "app": uidOdrerir} {
		os.Chown(filepath.Join(*dir, d), uid, uid)
	}
	if err := os.WriteFile(done, []byte("ok\n"), 0o644); err != nil {
		return err
	}
	fmt.Println("secrets created in", *dir)
	return nil
}

func randomB64(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

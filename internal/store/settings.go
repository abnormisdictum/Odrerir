package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/abnormisdictum/odrerir/internal/secretbox"
	"github.com/abnormisdictum/odrerir/internal/settings"
)

const serverSettingsContext = "server-settings"

// ServerSettings reads the server settings. ok is false when none are saved.
func (s *Store) ServerSettings(ctx context.Context, box *secretbox.Box) (x settings.Server, ok bool, err error) {
	var sealed []byte
	err = s.db.Write.QueryRow(ctx, "SELECT sealed FROM server_settings").Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return x, false, nil
	} else if err != nil {
		return x, false, err
	}
	plain, err := box.Open(sealed, serverSettingsContext)
	if err != nil {
		return x, false, err
	}
	return x, true, json.Unmarshal(plain, &x)
}

// SetServerSettings saves the server settings.
func (s *Store) SetServerSettings(ctx context.Context, box *secretbox.Box, x settings.Server) error {
	plain, err := json.Marshal(x)
	if err != nil {
		return err
	}
	_, err = s.db.Write.Exec(ctx, `INSERT INTO server_settings (sealed) VALUES ($1)
		ON CONFLICT (id) DO UPDATE SET sealed=excluded.sealed, updated_at=now()`, box.Seal(plain, serverSettingsContext))
	return err
}

// CertCacheGet reads a cached certificate item; ErrNotFound if missing.
func (s *Store) CertCacheGet(ctx context.Context, box *secretbox.Box, name string) ([]byte, error) {
	var sealed []byte
	if err := s.db.Write.QueryRow(ctx, "SELECT sealed FROM cert_cache WHERE name=$1", name).Scan(&sealed); err != nil {
		return nil, mapErr(err)
	}
	return box.Open(sealed, "cert-cache:"+name)
}

// CertCachePut stores a certificate item.
func (s *Store) CertCachePut(ctx context.Context, box *secretbox.Box, name string, data []byte) error {
	_, err := s.db.Write.Exec(ctx, `INSERT INTO cert_cache (name, sealed) VALUES ($1,$2)
		ON CONFLICT (name) DO UPDATE SET sealed=excluded.sealed, updated_at=now()`, name, box.Seal(data, "cert-cache:"+name))
	return err
}

// CertCacheDelete removes a certificate item.
func (s *Store) CertCacheDelete(ctx context.Context, name string) error {
	_, err := s.db.Write.Exec(ctx, "DELETE FROM cert_cache WHERE name=$1", name)
	return err
}

// SetUserSetupDone records that a person finished their first-time setup.
func (s *Store) SetUserSetupDone(ctx context.Context, userID string) error {
	_, err := s.db.Write.Exec(ctx, "UPDATE users SET setup_done=true WHERE id=$1", userID)
	return err
}

// SetOrgSetupDone records that an organization's guided setup is finished.
func (s *Store) SetOrgSetupDone(ctx context.Context, orgID string) error {
	_, err := s.db.Write.Exec(ctx, "UPDATE organizations SET setup_done=true WHERE id=$1", orgID)
	return err
}

// SetSystemSetupDone records that the platform's guided setup is finished.
func (s *Store) SetSystemSetupDone(ctx context.Context) error {
	_, err := s.db.Write.Exec(ctx, "UPDATE system_settings SET setup_done=true, updated_at=now()")
	return err
}

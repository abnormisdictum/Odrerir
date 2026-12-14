package store

import (
	"context"
	"time"

	"github.com/abnormisdictum/odrerir/internal/token"
)

// SSOProvider is an organization's OpenID Connect identity provider.
type SSOProvider struct {
	OrgID           string    `json:"-"`
	Issuer          string    `json:"issuer"`
	ClientID        string    `json:"client_id"`
	ClientSecretEnc []byte    `json:"-"`
	Enabled         bool      `json:"enabled"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// SSOProviderFor returns an organization's provider.
func (s *Store) SSOProviderFor(ctx context.Context, orgID string) (*SSOProvider, error) {
	var p SSOProvider
	err := s.db.Write.QueryRow(ctx, "SELECT org_id, issuer, client_id, client_secret_enc, enabled, updated_at FROM sso_providers WHERE org_id=$1", orgID).
		Scan(&p.OrgID, &p.Issuer, &p.ClientID, &p.ClientSecretEnc, &p.Enabled, &p.UpdatedAt)
	if err != nil {
		return nil, mapErr(err)
	}
	return &p, nil
}

// PutSSOProvider creates or replaces an organization's provider. A nil
// sealed secret keeps the stored one.
func (s *Store) PutSSOProvider(ctx context.Context, orgID, issuer, clientID string, sealedSecret []byte, enabled bool) error {
	_, err := s.db.Write.Exec(ctx, `INSERT INTO sso_providers (org_id, issuer, client_id, client_secret_enc, enabled)
		VALUES ($1,$2,$3,coalesce($4, ''::bytea),$5)
		ON CONFLICT (org_id) DO UPDATE SET issuer=$2, client_id=$3,
			client_secret_enc=coalesce($4, sso_providers.client_secret_enc), enabled=$5, updated_at=now()`,
		orgID, issuer, clientID, sealedSecret, enabled)
	return mapErr(err)
}

// SSOState is an SSO sign-in in progress.
type SSOState struct {
	OrgID    string
	Nonce    string
	Verifier string
}

// CreateSSOState stores a sign-in in progress under a state token.
func (s *Store) CreateSSOState(ctx context.Context, state string, st SSOState) error {
	_, err := s.db.Write.Exec(ctx, "INSERT INTO sso_states (state_hash, org_id, nonce, verifier, expires_at) VALUES ($1,$2,$3,$4,$5)",
		token.Hash(state), st.OrgID, st.Nonce, st.Verifier, time.Now().Add(10*time.Minute))
	return err
}

// ConsumeSSOState returns and deletes a live state; each works once.
func (s *Store) ConsumeSSOState(ctx context.Context, state string) (*SSOState, error) {
	var st SSOState
	err := s.db.Write.QueryRow(ctx, "DELETE FROM sso_states WHERE state_hash=$1 AND expires_at > now() RETURNING org_id, nonce, verifier",
		token.Hash(state)).Scan(&st.OrgID, &st.Nonce, &st.Verifier)
	if err != nil {
		return nil, mapErr(err)
	}
	return &st, nil
}

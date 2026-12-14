package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/abnormisdictum/odrerir/internal/token"
)

// SetupLinkLifetime is how long a set-password link works.
const SetupLinkLifetime = 72 * time.Hour

// CreateSetupToken makes a one-time set-password token for a user,
// replacing any earlier one.
func (s *Store) CreateSetupToken(ctx context.Context, userID string) (string, error) {
	t := token.New()
	err := pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM setup_tokens WHERE user_id=$1", userID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO setup_tokens (token_hash, user_id, expires_at) VALUES ($1,$2,$3)",
			token.Hash(t), userID, time.Now().Add(SetupLinkLifetime))
		return err
	})
	return t, err
}

// ConsumeSetupToken deletes a live token and returns its user ID.
func (s *Store) ConsumeSetupToken(ctx context.Context, t string) (string, error) {
	var id string
	err := s.db.Write.QueryRow(ctx, "DELETE FROM setup_tokens WHERE token_hash=$1 AND expires_at > now() RETURNING user_id",
		token.Hash(t)).Scan(&id)
	return id, mapErr(err)
}

// SystemSettings are platform-wide policies.
type SystemSettings struct {
	RequireMFA   bool `json:"require_mfa" yaml:"require_mfa"`
	ReplicateAll bool `json:"replicate_all" yaml:"replicate_all"` // every organization keeps a backup copy
}

// GetSystemSettings reads the platform policies.
func (s *Store) GetSystemSettings(ctx context.Context) (*SystemSettings, error) {
	var x SystemSettings
	err := s.db.Write.QueryRow(ctx, "SELECT require_mfa, replicate_all FROM system_settings").Scan(&x.RequireMFA, &x.ReplicateAll)
	return &x, err
}

// SetSystemSettings writes the platform policies.
func (s *Store) SetSystemSettings(ctx context.Context, x SystemSettings) error {
	_, err := s.db.Write.Exec(ctx, "UPDATE system_settings SET require_mfa=$1, replicate_all=$2, updated_at=now()", x.RequireMFA, x.ReplicateAll)
	return err
}

// AuditEvent is one entry in the audit log.
type AuditEvent struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	OrgID   *string   `json:"org_id"`
	ActorID *string   `json:"actor_id"`
	Actor   string    `json:"actor"`
	Action  string    `json:"action"`
	Target  string    `json:"target"`
	IP      string    `json:"ip"`
}

// Audit appends an event. orgID and actorID may be nil.
func (s *Store) Audit(ctx context.Context, orgID, actorID *string, action, target, ip string) error {
	_, err := s.db.Write.Exec(ctx, "INSERT INTO audit_log (org_id, actor_id, action, target, ip) VALUES ($1,$2,$3,$4,$5)",
		orgID, actorID, action, truncate(target, 300), ip)
	return err
}

// ListAudit returns the newest events, for one organization or (orgID nil) all.
func (s *Store) ListAudit(ctx context.Context, orgID *string, limit int) ([]AuditEvent, error) {
	rows, err := s.db.Read.Query(ctx, `SELECT a.id, a.at, a.org_id, a.actor_id, coalesce(u.email, ''), a.action, a.target, a.ip
		FROM audit_log a LEFT JOIN users u ON u.id = a.actor_id
		WHERE $1::uuid IS NULL OR a.org_id = $1 ORDER BY a.id DESC LIMIT $2`, orgID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEvent{}
	for rows.Next() {
		var e AuditEvent
		if err := rows.Scan(&e.ID, &e.At, &e.OrgID, &e.ActorID, &e.Actor, &e.Action, &e.Target, &e.IP); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

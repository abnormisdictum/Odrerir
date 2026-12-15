package store

import (
	"context"
	"strings"
	"time"

	"github.com/abnormisdictum/odrerir/internal/token"
)

// Session stages.
const (
	StageMFA    = "mfa"    // password accepted, waiting for the second factor
	StageEnroll = "enroll" // must set up two-factor authentication first
	StageFull   = "full"   // signed in
)

// Session lifetimes.
const (
	IdleTimeout     = time.Hour
	MaxLifetime     = 12 * time.Hour
	PartialLifetime = 10 * time.Minute // for mfa and enroll stages
)

// Session is a signed-in browser.
type Session struct {
	ID         string    `json:"id"`
	UserID     string    `json:"-"`
	Stage      string    `json:"-"`
	ViaSSO     bool      `json:"via_sso"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	IP         string    `json:"ip"`
	UserAgent  string    `json:"user_agent"`
}

// Context is everything a request needs about its caller, loaded in one query.
type Context struct {
	Session       Session
	User          User
	OrgName       string
	OrgDisabled   bool
	OrgRequireMFA bool
	OrgRequireSSO bool
	SysRequireMFA bool
	OrgSetupDone  bool   // the organization's guided setup is finished
	SysSetupDone  bool   // the platform's guided setup is finished
	OrgGrants     []byte // which groups may use which features (JSON); nil means the defaults
}

func lifetime(stage string) time.Duration {
	if stage == StageFull {
		return IdleTimeout
	}
	return PartialLifetime
}

// CreateSession starts a session and returns its secret token.
func (s *Store) CreateSession(ctx context.Context, userID, stage string, viaSSO bool, ip, ua string) (string, error) {
	t := token.New()
	_, err := s.db.Write.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, stage, via_sso, expires_at, ip, user_agent)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, token.Hash(t), userID, stage, viaSSO, time.Now().Add(lifetime(stage)), ip, truncate(ua, 300))
	return t, err
}

// SessionContext loads a live session with its user, organization and
// system policy. Expired sessions are not returned.
func (s *Store) SessionContext(ctx context.Context, tok string) (*Context, error) {
	var c Context
	u := &c.User
	err := s.db.Write.QueryRow(ctx, `SELECT s.id, s.user_id, s.stage, s.via_sso, s.created_at, s.last_seen_at, s.ip, s.user_agent,
		u.id, u.org_id, coalesce(u.role, ''), u.is_sysadmin, u.email, u.name, u.theme, u.accent, u.disabled,
		u.password_hash IS NOT NULL, u.totp_secret_enc IS NOT NULL, u.sso_subject IS NOT NULL, u.created_at, u.setup_done,
		coalesce((SELECT array_agg(ur.role ORDER BY ur.role) FROM user_roles ur WHERE ur.user_id=u.id), '{}'),
		coalesce((SELECT array_agg(gm.group_id::text ORDER BY gm.group_id) FROM group_members gm WHERE gm.user_id=u.id), '{}'),
		coalesce(o.name, ''), coalesce(o.disabled, false), coalesce(o.require_mfa, false), coalesce(o.require_sso, false), coalesce(o.setup_done, true), o.permissions,
		st.require_mfa, st.setup_done
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		LEFT JOIN organizations o ON o.id = u.org_id
		CROSS JOIN system_settings st
		WHERE s.token_hash=$1 AND s.expires_at > now()
		  AND s.created_at > now() - $2::interval`, token.Hash(tok), MaxLifetime.String()).Scan(
		&c.Session.ID, &c.Session.UserID, &c.Session.Stage, &c.Session.ViaSSO, &c.Session.CreatedAt, &c.Session.LastSeenAt,
		&c.Session.IP, &c.Session.UserAgent,
		&u.ID, &u.OrgID, &u.Role, &u.Sysadmin, &u.Email, &u.Name, &u.Theme, &u.Accent, &u.Disabled,
		&u.HasPassword, &u.HasMFA, &u.HasSSO, &u.CreatedAt, &u.SetupDone, &u.Roles, &u.Groups,
		&c.OrgName, &c.OrgDisabled, &c.OrgRequireMFA, &c.OrgRequireSSO, &c.OrgSetupDone, &c.OrgGrants, &c.SysRequireMFA, &c.SysSetupDone)
	if err != nil {
		return nil, mapErr(err)
	}
	return &c, nil
}

// TouchSession extends a full session's idle timeout, at most once a minute.
func (s *Store) TouchSession(ctx context.Context, c *Context) error {
	if c.Session.Stage != StageFull || time.Since(c.Session.LastSeenAt) < time.Minute {
		return nil
	}
	_, err := s.db.Write.Exec(ctx, "UPDATE sessions SET last_seen_at=now(), expires_at=$2 WHERE id=$1",
		c.Session.ID, time.Now().Add(IdleTimeout))
	return err
}

// PromoteSession moves a session to a new stage under a new token, so a
// token seen before sign-in completed is useless afterwards.
func (s *Store) PromoteSession(ctx context.Context, id, stage string) (string, error) {
	t := token.New()
	err := one(s.db.Write.Exec(ctx, "UPDATE sessions SET token_hash=$2, stage=$3, expires_at=$4, last_seen_at=now() WHERE id=$1",
		id, token.Hash(t), stage, time.Now().Add(lifetime(stage))))
	return t, err
}

// DeleteSession ends one of a user's sessions.
func (s *Store) DeleteSession(ctx context.Context, userID, id string) error {
	return one(s.db.Write.Exec(ctx, "DELETE FROM sessions WHERE id=$1 AND user_id=$2", id, userID))
}

// DeleteUserSessions ends all of a user's sessions except keepID (may be "").
func (s *Store) DeleteUserSessions(ctx context.Context, userID, keepID string) error {
	_, err := s.db.Write.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1 AND id::text <> $2", userID, keepID)
	return err
}

// ListSessions lists a user's live sessions.
func (s *Store) ListSessions(ctx context.Context, userID string) ([]Session, error) {
	rows, err := s.db.Read.Query(ctx, `SELECT id, via_sso, created_at, last_seen_at, ip, user_agent
		FROM sessions WHERE user_id=$1 AND stage='full' AND expires_at > now() ORDER BY last_seen_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var x Session
		if err := rows.Scan(&x.ID, &x.ViaSSO, &x.CreatedAt, &x.LastSeenAt, &x.IP, &x.UserAgent); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// DeleteExpired removes expired sessions, setup links and SSO states.
func (s *Store) DeleteExpired(ctx context.Context) error {
	for _, q := range []string{
		"DELETE FROM sessions WHERE expires_at < now() OR created_at < now() - '" + MaxLifetime.String() + "'::interval",
		"DELETE FROM setup_tokens WHERE expires_at < now()",
		"DELETE FROM sso_states WHERE expires_at < now()",
		"DELETE FROM login_failures WHERE updated_at < now() - '1 day'::interval AND (locked_until IS NULL OR locked_until < now())",
	} {
		if _, err := s.db.Write.Exec(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// truncate shortens s to at most n bytes and keeps it valid UTF-8.
func truncate(s string, n int) string {
	if len(s) > n {
		s = s[:n]
	}
	return strings.ToValidUTF8(s, "")
}

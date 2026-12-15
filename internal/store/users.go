package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Roles inside an organization. Being a system administrator is separate
// (User.Sysadmin), so a system administrator can also be a member.
const (
	RoleOrgAdmin = "org_admin"
	RoleUser     = "user"
)

// User is an account.
type User struct {
	ID            string    `json:"id"`
	OrgID         *string   `json:"org_id"`
	Role          string    `json:"role"`   // role in the organization; "" if none
	Roles         []string  `json:"roles"`  // artist, editor, moderator, listener, bot
	Groups        []string  `json:"groups"` // ids of the organization's own groups they are in
	Sysadmin      bool      `json:"sysadmin"`
	Email         string    `json:"email"`
	Name          string    `json:"name"`
	Theme         string    `json:"theme"`
	Accent        string    `json:"accent"`
	Disabled      bool      `json:"disabled"`
	HasPassword   bool      `json:"has_password"`
	HasMFA        bool      `json:"mfa"`
	HasSSO        bool      `json:"sso"`
	CreatedAt     time.Time `json:"created_at"`
	SetupDone     bool      `json:"setup_done"` // finished first-time setup
	PasswordHash  string    `json:"-"`
	TOTPSecretEnc []byte    `json:"-"`
	TOTPPending   []byte    `json:"-"`
	TOTPLastStep  int64     `json:"-"`
}

const userCols = `id, org_id, coalesce(role, ''), is_sysadmin, email, name, theme, accent, disabled,
	coalesce(password_hash, ''), totp_secret_enc, totp_pending_enc, totp_last_step,
	sso_subject IS NOT NULL, created_at, setup_done,
	coalesce((SELECT array_agg(ur.role ORDER BY ur.role) FROM user_roles ur WHERE ur.user_id=users.id), '{}'),
	coalesce((SELECT array_agg(gm.group_id::text ORDER BY gm.group_id) FROM group_members gm WHERE gm.user_id=users.id), '{}')`

func scanUser(row pgx.Row) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.OrgID, &u.Role, &u.Sysadmin, &u.Email, &u.Name, &u.Theme, &u.Accent, &u.Disabled,
		&u.PasswordHash, &u.TOTPSecretEnc, &u.TOTPPending, &u.TOTPLastStep, &u.HasSSO, &u.CreatedAt, &u.SetupDone, &u.Roles, &u.Groups)
	if err != nil {
		return nil, mapErr(err)
	}
	u.HasPassword = u.PasswordHash != ""
	u.HasMFA = u.TOTPSecretEnc != nil
	return &u, nil
}

func scanUsers(rows pgx.Rows, err error) ([]User, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// UserByEmail finds an account by (lower-case) email.
func (s *Store) UserByEmail(ctx context.Context, email string) (*User, error) {
	return scanUser(s.db.Write.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE email=$1", email))
}

// UserByID finds an account.
func (s *Store) UserByID(ctx context.Context, id string) (*User, error) {
	return scanUser(s.db.Write.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id=$1", id))
}

// UserInOrg finds an account only if it belongs to orgID.
func (s *Store) UserInOrg(ctx context.Context, orgID, id string) (*User, error) {
	return scanUser(s.db.Write.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id=$1 AND org_id=$2", id, orgID))
}

// UserBySSO finds an account by its identity provider subject.
func (s *Store) UserBySSO(ctx context.Context, orgID, subject string) (*User, error) {
	return scanUser(s.db.Write.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE org_id=$1 AND sso_subject=$2", orgID, subject))
}

// ListUsers lists an organization's accounts.
func (s *Store) ListUsers(ctx context.Context, orgID string) ([]User, error) {
	return scanUsers(s.db.Read.Query(ctx, "SELECT "+userCols+" FROM users WHERE org_id=$1 ORDER BY email", orgID))
}

// ListSysadmins lists the system administrators.
func (s *Store) ListSysadmins(ctx context.Context) ([]User, error) {
	return scanUsers(s.db.Read.Query(ctx, "SELECT "+userCols+" FROM users WHERE is_sysadmin ORDER BY email"))
}

// CountSysadmins counts system administrators.
func (s *Store) CountSysadmins(ctx context.Context) (int, error) {
	var n int
	err := s.db.Write.QueryRow(ctx, "SELECT count(*) FROM users WHERE is_sysadmin").Scan(&n)
	return n, err
}

// DefaultRole is the role a new member starts with (an admin can change it).
const DefaultRole = "listener"

// CreateUser adds an organization member with no password, as a listener.
func (s *Store) CreateUser(ctx context.Context, orgID, role, email, name string) (*User, error) {
	return s.addMember(ctx, orgID, role, email, name, nil)
}

// RegisterUser adds a member who signed up by themselves: a plain member
// and listener, with the password they chose.
func (s *Store) RegisterUser(ctx context.Context, orgID, email, name, passwordHash string) (*User, error) {
	return s.addMember(ctx, orgID, RoleUser, email, name, &passwordHash)
}

// addMember adds an organization member with the default role.
func (s *Store) addMember(ctx context.Context, orgID, role, email, name string, passwordHash *string) (*User, error) {
	var u *User
	err := pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		var err error
		u, err = scanUser(tx.QueryRow(ctx,
			"INSERT INTO users (org_id, role, email, name, password_hash) VALUES ($1,$2,$3,$4,$5) RETURNING "+userCols,
			orgID, role, email, name, passwordHash))
		if err != nil {
			return err
		}
		u.Roles = []string{DefaultRole}
		_, err = tx.Exec(ctx, "INSERT INTO user_roles (user_id, role) VALUES ($1,$2)", u.ID, DefaultRole)
		return err
	})
	return u, mapErr(err)
}

// CreateSysadmin adds a system administrator with no password.
func (s *Store) CreateSysadmin(ctx context.Context, email, name string) (*User, error) {
	return scanUser(s.db.Write.QueryRow(ctx,
		"INSERT INTO users (is_sysadmin, email, name) VALUES (true,$1,$2) RETURNING "+userCols, email, name))
}

// SetMembership puts a system administrator in an organization with a
// role, or (orgID nil) takes them out of any.
func (s *Store) SetMembership(ctx context.Context, id string, orgID *string, role string) error {
	var r *string
	if orgID != nil {
		r = &role
	}
	// Roles and groups belong to one organization: moving to another starts without any.
	if _, err := s.db.Write.Exec(ctx, `DELETE FROM user_roles WHERE user_id=$1
		AND (SELECT org_id FROM users WHERE id=$1) IS DISTINCT FROM $2::uuid`, id, orgID); err != nil {
		return err
	}
	if _, err := s.db.Write.Exec(ctx, `DELETE FROM group_members WHERE user_id=$1
		AND (SELECT org_id FROM users WHERE id=$1) IS DISTINCT FROM $2::uuid`, id, orgID); err != nil {
		return err
	}
	return one(s.db.Write.Exec(ctx,
		"UPDATE users SET org_id=$2, role=$3, sso_subject=NULL WHERE id=$1 AND is_sysadmin", id, orgID, r))
}

// UpdateUser sets role and disabled for an account in orgID.
func (s *Store) UpdateUser(ctx context.Context, orgID, id, role string, disabled bool) error {
	return one(s.db.Write.Exec(ctx, "UPDATE users SET role=$3, disabled=$4 WHERE id=$1 AND org_id=$2", id, orgID, role, disabled))
}

// SetSysadminDisabled enables or disables a system administrator.
func (s *Store) SetSysadminDisabled(ctx context.Context, id string, disabled bool) error {
	return one(s.db.Write.Exec(ctx, "UPDATE users SET disabled=$2 WHERE id=$1 AND is_sysadmin", id, disabled))
}

// SetProfile sets the display name and appearance.
func (s *Store) SetProfile(ctx context.Context, id, name, theme, accent string) error {
	return one(s.db.Write.Exec(ctx, "UPDATE users SET name=$2, theme=$3, accent=$4 WHERE id=$1", id, name, theme, accent))
}

// SetPassword stores a new password hash and clears any lockout.
func (s *Store) SetPassword(ctx context.Context, id, hash string) error {
	return pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		if err := one(tx.Exec(ctx, "UPDATE users SET password_hash=$2 WHERE id=$1", id, hash)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM login_failures WHERE user_id=$1", id)
		return err
	})
}

// Lockout policy: after maxFailures wrong passwords, refuse for lockFor.
const (
	maxFailures = 10
	lockFor     = 15 * time.Minute
)

// LoginLocked reports whether source (a visitor's address or network) is
// locked out of the account.
func (s *Store) LoginLocked(ctx context.Context, userID, source string) (bool, error) {
	var locked bool
	err := s.db.Write.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM login_failures
		WHERE user_id=$1 AND source=$2 AND locked_until > now())`, userID, source).Scan(&locked)
	return locked, err
}

// RecordLoginFailure counts a wrong password from source and locks that
// source out of the account when the limit is reached. Counting starts
// again once a lock has run out.
func (s *Store) RecordLoginFailure(ctx context.Context, userID, source string) error {
	_, err := s.db.Write.Exec(ctx, `INSERT INTO login_failures AS f (user_id, source, failures) VALUES ($1, $2, 1)
		ON CONFLICT (user_id, source) DO UPDATE SET updated_at = now(),
		failures = CASE WHEN f.locked_until <= now() THEN 1 ELSE f.failures + 1 END,
		locked_until = CASE WHEN f.locked_until <= now() THEN NULL
			WHEN f.failures + 1 >= $3 THEN now() + $4::interval ELSE f.locked_until END`,
		userID, source, maxFailures, lockFor.String())
	return err
}

// ResetLoginFailures clears the count for source after a good password.
func (s *Store) ResetLoginFailures(ctx context.Context, userID, source string) error {
	_, err := s.db.Write.Exec(ctx, "DELETE FROM login_failures WHERE user_id=$1 AND source=$2", userID, source)
	return err
}

// SetTOTPPending stores a secret that is waiting for its first code.
func (s *Store) SetTOTPPending(ctx context.Context, id string, sealed []byte) error {
	return one(s.db.Write.Exec(ctx, "UPDATE users SET totp_pending_enc=$2 WHERE id=$1", id, sealed))
}

// ActivateTOTP makes the pending secret the active one.
func (s *Store) ActivateTOTP(ctx context.Context, id string, sealed []byte, step int64) error {
	return one(s.db.Write.Exec(ctx,
		"UPDATE users SET totp_secret_enc=$2, totp_pending_enc=NULL, totp_last_step=$3 WHERE id=$1", id, sealed, step))
}

// ClearTOTP removes two-factor authentication and recovery codes.
func (s *Store) ClearTOTP(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE users SET totp_secret_enc=NULL, totp_pending_enc=NULL, totp_last_step=0 WHERE id=$1", id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM recovery_codes WHERE user_id=$1", id)
		return err
	})
}

// UseTOTPStep records a used time step. It fails if that step (or a later
// one) was already used, so each code works only once, even across servers.
func (s *Store) UseTOTPStep(ctx context.Context, id string, step int64) error {
	return one(s.db.Write.Exec(ctx, "UPDATE users SET totp_last_step=$2 WHERE id=$1 AND totp_last_step < $2", id, step))
}

// ReplaceRecoveryCodes stores new recovery code hashes, removing old ones.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, id string, hashes [][]byte) error {
	return pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM recovery_codes WHERE user_id=$1", id); err != nil {
			return err
		}
		for _, h := range hashes {
			if _, err := tx.Exec(ctx, "INSERT INTO recovery_codes (user_id, code_hash) VALUES ($1,$2)", id, h); err != nil {
				return err
			}
		}
		return nil
	})
}

// UseRecoveryCode deletes a matching recovery code; ErrNotFound if none.
func (s *Store) UseRecoveryCode(ctx context.Context, id string, hash []byte) error {
	return one(s.db.Write.Exec(ctx, "DELETE FROM recovery_codes WHERE user_id=$1 AND code_hash=$2", id, hash))
}

// LinkSSO records the identity provider subject for an account.
// System administrators are never linked: an organization's identity
// provider must not be able to sign in as one.
func (s *Store) LinkSSO(ctx context.Context, orgID, id, subject string) error {
	return one(s.db.Write.Exec(ctx, "UPDATE users SET sso_subject=$3 WHERE id=$1 AND org_id=$2 AND NOT is_sysadmin", id, orgID, subject))
}

// CreateFirstSysadmin adds a system administrator only if none exists yet.
// The advisory lock makes two simultaneous attempts safe.
func (s *Store) CreateFirstSysadmin(ctx context.Context, email, name, hash string) (*User, error) {
	var u *User
	err := pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(7262018)"); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE is_sysadmin").Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrConflict
		}
		var err error
		u, err = scanUser(tx.QueryRow(ctx,
			"INSERT INTO users (is_sysadmin, email, name, password_hash) VALUES (true,$1,$2,$3) RETURNING "+userCols, email, name, hash))
		return err
	})
	return u, mapErr(err)
}

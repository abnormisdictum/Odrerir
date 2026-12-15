package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Org is a tenant.
type Org struct {
	ID         string    `json:"id"`
	Slug       string    `json:"slug"`
	Name       string    `json:"name"`
	RequireMFA bool      `json:"require_mfa"`
	RequireSSO bool      `json:"require_sso"`
	Replicate  bool      `json:"replicate"`         // keep a copy of files in the backup store
	OpenJoin   bool      `json:"open_registration"` // anyone may sign up, as a listener
	Disabled   bool      `json:"disabled"`
	CreatedAt  time.Time `json:"created_at"`
	SetupDone  bool      `json:"setup_done"` // finished the guided setup
}

const orgCols = "id, slug, name, require_mfa, require_sso, replicate, disabled, created_at, setup_done, open_registration"

func scanOrg(row pgx.Row) (*Org, error) {
	var o Org
	if err := row.Scan(&o.ID, &o.Slug, &o.Name, &o.RequireMFA, &o.RequireSSO, &o.Replicate, &o.Disabled, &o.CreatedAt, &o.SetupDone, &o.OpenJoin); err != nil {
		return nil, mapErr(err)
	}
	return &o, nil
}

// OrgByID finds an organization.
func (s *Store) OrgByID(ctx context.Context, id string) (*Org, error) {
	return scanOrg(s.db.Write.QueryRow(ctx, "SELECT "+orgCols+" FROM organizations WHERE id=$1", id))
}

// OrgBySlug finds an organization by its short name.
func (s *Store) OrgBySlug(ctx context.Context, slug string) (*Org, error) {
	return scanOrg(s.db.Write.QueryRow(ctx, "SELECT "+orgCols+" FROM organizations WHERE slug=$1", slug))
}

// ListOrgs lists all organizations.
func (s *Store) ListOrgs(ctx context.Context) ([]Org, error) {
	rows, err := s.db.Read.Query(ctx, "SELECT "+orgCols+" FROM organizations ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Org{}
	for rows.Next() {
		o, err := scanOrg(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// CreateOrgWithAdmin adds an organization and its first administrator in
// one transaction.
func (s *Store) CreateOrgWithAdmin(ctx context.Context, slug, name, adminEmail, adminName string) (*Org, *User, error) {
	var org *Org
	var admin *User
	err := pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		var err error
		org, err = scanOrg(tx.QueryRow(ctx, "INSERT INTO organizations (slug, name) VALUES ($1,$2) RETURNING "+orgCols, slug, name))
		if err != nil {
			return err
		}
		admin, err = scanUser(tx.QueryRow(ctx,
			"INSERT INTO users (org_id, role, email, name) VALUES ($1,'org_admin',$2,$3) RETURNING "+userCols,
			org.ID, adminEmail, adminName))
		if err != nil {
			return err
		}
		admin.Roles = []string{DefaultRole}
		_, err = tx.Exec(ctx, "INSERT INTO user_roles (user_id, role) VALUES ($1,$2)", admin.ID, DefaultRole)
		return err
	})
	return org, admin, mapErr(err)
}

// UpdateOrg sets an organization's name and policies.
func (s *Store) UpdateOrg(ctx context.Context, o *Org) error {
	return one(s.db.Write.Exec(ctx, "UPDATE organizations SET name=$2, require_mfa=$3, require_sso=$4, replicate=$5, open_registration=$6 WHERE id=$1",
		o.ID, o.Name, o.RequireMFA, o.RequireSSO, o.Replicate, o.OpenJoin))
}

// SetOrgDisabled suspends or restores an organization.
func (s *Store) SetOrgDisabled(ctx context.Context, id string, disabled bool) error {
	return one(s.db.Write.Exec(ctx, "UPDATE organizations SET disabled=$2 WHERE id=$1", id, disabled))
}

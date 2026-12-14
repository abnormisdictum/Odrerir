package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Group is one of an organization's own groups.
type Group struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Members     int       `json:"members"`
	CreatedAt   time.Time `json:"created_at"`
}

// ListGroups lists an organization's own groups by name.
func (s *Store) ListGroups(ctx context.Context, orgID string) ([]Group, error) {
	rows, err := s.db.Read.Query(ctx, `SELECT g.id, g.name, g.description,
		(SELECT count(*) FROM group_members m WHERE m.group_id=g.id), g.created_at
		FROM org_groups g WHERE g.org_id=$1 ORDER BY lower(g.name)`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.Description, &g.Members, &g.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// CreateGroup adds a group; ErrConflict if the name is taken.
func (s *Store) CreateGroup(ctx context.Context, orgID, name, description string) (*Group, error) {
	var g Group
	err := s.db.Write.QueryRow(ctx, `INSERT INTO org_groups (org_id, name, description) VALUES ($1,$2,$3)
		RETURNING id, name, description, created_at`, orgID, name, description).Scan(&g.ID, &g.Name, &g.Description, &g.CreatedAt)
	return &g, mapErr(err)
}

// UpdateGroup renames a group or changes its description.
func (s *Store) UpdateGroup(ctx context.Context, orgID, id, name, description string) error {
	return one(s.db.Write.Exec(ctx, "UPDATE org_groups SET name=$3, description=$4 WHERE id=$1 AND org_id=$2", id, orgID, name, description))
}

// DeleteGroup removes a group and its memberships.
func (s *Store) DeleteGroup(ctx context.Context, orgID, id string) error {
	return one(s.db.Write.Exec(ctx, "DELETE FROM org_groups WHERE id=$1 AND org_id=$2", id, orgID))
}

// GroupsExist counts how many of the ids are groups of the organization.
func (s *Store) GroupsExist(ctx context.Context, orgID string, ids []string) (int, error) {
	var n int
	err := s.db.Write.QueryRow(ctx, "SELECT count(*) FROM org_groups WHERE org_id=$1 AND id = ANY($2::uuid[])", orgID, ids).Scan(&n)
	return n, err
}

// SetGroups replaces the groups a member is in.
func (s *Store) SetGroups(ctx context.Context, userID string, ids []string) error {
	return pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM group_members WHERE user_id=$1", userID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO group_members (group_id, user_id) SELECT unnest($2::uuid[]), $1", userID, ids)
		return err
	})
}

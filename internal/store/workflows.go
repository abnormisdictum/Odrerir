package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// SetRoles replaces a member's roles.
func (s *Store) SetRoles(ctx context.Context, userID string, roles []string) error {
	return pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM user_roles WHERE user_id=$1", userID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO user_roles (user_id, role) SELECT $1, unnest($2::text[])", userID, roles)
		return err
	})
}

// Workflow is one saved version of an organization's workflow.
type Workflow struct {
	Version   int             `json:"version"`
	Graph     json.RawMessage `json:"graph"`
	CreatedBy *string         `json:"created_by"`
	CreatedAt time.Time       `json:"created_at"`
}

// CurrentWorkflow returns an organization's newest workflow; ErrNotFound
// if it never saved one.
func (s *Store) CurrentWorkflow(ctx context.Context, orgID string) (*Workflow, error) {
	var w Workflow
	err := s.db.Write.QueryRow(ctx, `SELECT version, graph, created_by, created_at FROM org_workflows
		WHERE org_id=$1 ORDER BY version DESC LIMIT 1`, orgID).Scan(&w.Version, &w.Graph, &w.CreatedBy, &w.CreatedAt)
	return &w, mapErr(err)
}

// WorkflowVersion returns one saved version.
func (s *Store) WorkflowVersion(ctx context.Context, orgID string, version int) (*Workflow, error) {
	var w Workflow
	err := s.db.Write.QueryRow(ctx, `SELECT version, graph, created_by, created_at FROM org_workflows
		WHERE org_id=$1 AND version=$2`, orgID, version).Scan(&w.Version, &w.Graph, &w.CreatedBy, &w.CreatedAt)
	return &w, mapErr(err)
}

// SaveWorkflow stores a new version and returns its number. Two saves at
// once make one of them fail with ErrConflict.
func (s *Store) SaveWorkflow(ctx context.Context, orgID string, graph []byte, by *string) (int, error) {
	var v int
	err := s.db.Write.QueryRow(ctx, `INSERT INTO org_workflows (org_id, version, graph, created_by)
		SELECT $1, coalesce(max(version), 0) + 1, $2, $3 FROM org_workflows WHERE org_id=$1
		RETURNING version`, orgID, graph, by).Scan(&v)
	return v, mapErr(err)
}

// Recipient is someone a new file's key can be shared with.
type Recipient struct {
	UserID    string `json:"user_id"`
	Name      string `json:"name"`
	KEMPublic []byte `json:"kem_public"`
}

// RecipientsFor lists the active members of an organization who hold one
// of the roles and have encryption keys, apart from the uploader.
func (s *Store) RecipientsFor(ctx context.Context, orgID, except string, roles []string) ([]Recipient, error) {
	rows, err := s.db.Read.Query(ctx, `SELECT u.id, coalesce(nullif(u.name, ''), u.email), k.kem_public
		FROM users u JOIN user_keys k ON k.user_id = u.id
		WHERE u.org_id=$1 AND u.id <> $2 AND NOT u.disabled
		  AND EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id=u.id AND r.role = ANY($3))
		ORDER BY u.email LIMIT 200`, orgID, except, roles)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Recipient{}
	for rows.Next() {
		var r Recipient
		if err := rows.Scan(&r.UserID, &r.Name, &r.KEMPublic); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MembersOf counts how many of the given users are members of orgID.
func (s *Store) MembersOf(ctx context.Context, orgID string, ids []string) (int, error) {
	var n int
	err := s.db.Write.QueryRow(ctx, "SELECT count(*) FROM users WHERE org_id=$1 AND id = ANY($2::uuid[])", orgID, ids).Scan(&n)
	return n, err
}

// Review is one person's decision on a file at a step.
type Review struct {
	Stage     string    `json:"stage"`
	Reviewer  string    `json:"reviewer"`
	Decision  string    `json:"decision"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

// AddReview records a decision; ErrConflict if this person already
// decided at this step.
func (s *Store) AddReview(ctx context.Context, fileID, stage, reviewerID, decision, note string) error {
	_, err := s.db.Write.Exec(ctx, `INSERT INTO file_reviews (file_id, stage, reviewer_id, decision, note)
		VALUES ($1,$2,$3,$4,$5)`, fileID, stage, reviewerID, decision, note)
	return mapErr(err)
}

// Approvals counts approvals of a file at a step.
func (s *Store) Approvals(ctx context.Context, fileID, stage string) (int, error) {
	var n int
	err := s.db.Write.QueryRow(ctx, "SELECT count(*) FROM file_reviews WHERE file_id=$1 AND stage=$2 AND decision='approved'",
		fileID, stage).Scan(&n)
	return n, err
}

// MoveFile moves a file from one step to the next, only if it is still at
// the first (so two decisions at once move it once). outcome is set when
// the next step is an ending.
func (s *Store) MoveFile(ctx context.Context, fileID, from, to string, outcome *string) (bool, error) {
	tag, err := s.db.Write.Exec(ctx, "UPDATE files SET stage=$3, outcome=$4 WHERE id=$1 AND stage=$2 AND outcome IS NULL",
		fileID, from, to, outcome)
	return tag.RowsAffected() == 1, err
}

// ReviewsOf lists the decisions on a file, oldest first.
func (s *Store) ReviewsOf(ctx context.Context, fileID string) ([]Review, error) {
	rows, err := s.db.Read.Query(ctx, `SELECT r.stage, coalesce(nullif(u.name, ''), u.email), r.decision, r.note, r.created_at
		FROM file_reviews r JOIN users u ON u.id = r.reviewer_id WHERE r.file_id=$1 ORDER BY r.created_at`, fileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Review{}
	for rows.Next() {
		var r Review
		if err := rows.Scan(&r.Stage, &r.Reviewer, &r.Decision, &r.Note, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// waitingFor selects files that wait at a review step done by one of the
// roles, that were shared with the reviewer, that are not theirs, and that
// they have not decided on yet at that step.
const waitingFor = `f.state='ready' AND f.outcome IS NULL AND f.org_id=$2 AND f.owner_id <> $1
	AND EXISTS (SELECT 1 FROM file_recipients fr WHERE fr.file_id=f.id AND fr.user_id=$1)
	AND NOT EXISTS (SELECT 1 FROM file_reviews rv WHERE rv.file_id=f.id AND rv.stage=f.stage AND rv.reviewer_id=$1)
	AND EXISTS (SELECT 1 FROM org_workflows w, jsonb_array_elements(w.graph->'nodes') n
		WHERE w.org_id=f.org_id AND w.version=f.workflow_version AND n->>'id'=f.stage
		  AND n->>'type'='review' AND n->>'role' = ANY($3))`

// ReviewQueue lists files waiting for this reviewer, oldest first.
func (s *Store) ReviewQueue(ctx context.Context, userID, orgID string, roles []string) ([]File, error) {
	return scanFiles(s.db.Read.Query(ctx, "SELECT "+fileCols+" FROM files f WHERE "+waitingFor+
		" ORDER BY f.finished_at LIMIT 500", userID, orgID, roles))
}

// ReviewFile finds one file waiting for this reviewer.
func (s *Store) ReviewFile(ctx context.Context, userID, orgID string, roles []string, fileID string) (*File, error) {
	return scanFile(s.db.Write.QueryRow(ctx, "SELECT "+fileCols+" FROM files f WHERE "+waitingFor+" AND f.id=$4",
		userID, orgID, roles, fileID))
}

// RoleCounts counts an organization's active members by role.
func (s *Store) RoleCounts(ctx context.Context, orgID string) (map[string]int, error) {
	rows, err := s.db.Read.Query(ctx, `SELECT r.role, count(*) FROM user_roles r JOIN users u ON u.id = r.user_id
		WHERE u.org_id=$1 AND NOT u.disabled GROUP BY r.role`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var role string
		var n int
		if err := rows.Scan(&role, &n); err != nil {
			return nil, err
		}
		out[role] = n
	}
	return out, rows.Err()
}

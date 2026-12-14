package store

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// OrgGrants reads which groups may use which features (JSON; nil means
// the defaults).
func (s *Store) OrgGrants(ctx context.Context, orgID string) ([]byte, error) {
	var data []byte
	err := s.db.Write.QueryRow(ctx, "SELECT permissions FROM organizations WHERE id=$1", orgID).Scan(&data)
	return data, mapErr(err)
}

// SetOrgGrants saves which groups may use which features.
func (s *Store) SetOrgGrants(ctx context.Context, orgID string, data []byte) error {
	return one(s.db.Write.Exec(ctx, "UPDATE organizations SET permissions=$2 WHERE id=$1", orgID, data))
}

// Run statuses.
const (
	RunRunning   = "running"
	RunWaiting   = "waiting"
	RunPublished = "published"
	RunReturned  = "returned"
	RunFailed    = "failed"
)

// Step statuses.
const (
	StepRunning = "running"
	StepWaiting = "waiting"
	StepPassed  = "passed"
	StepFailed  = "failed"
)

// Run is one execution of an organization's workflow on one upload.
type Run struct {
	ID              string     `json:"id"`
	OrgID           string     `json:"org_id"`
	FileID          *string    `json:"file_id"`
	OwnerID         *string    `json:"owner_id"`
	OwnerName       string     `json:"owner_name"`
	WorkflowVersion int        `json:"workflow_version"`
	Attempt         int        `json:"attempt"`
	RerunOf         *string    `json:"rerun_of"`
	StartedBy       *string    `json:"started_by"`
	Status          string     `json:"status"`
	Stage           string     `json:"stage"`
	StoredBytes     int64      `json:"stored_bytes"`
	StartedAt       time.Time  `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	Latest          bool       `json:"latest"` // the newest run of its file
	Steps           []Step     `json:"steps,omitempty"`
}

// Step is one step of a run.
type Step struct {
	Seq        int        `json:"seq"`
	NodeID     string     `json:"node_id"`
	NodeType   string     `json:"node_type"`
	NodeName   string     `json:"node_name"`
	Status     string     `json:"status"`
	Reason     string     `json:"reason"`
	ActorName  string     `json:"actor_name"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

const runCols = `r.id, r.org_id, r.file_id, r.owner_id, r.owner_name, r.workflow_version, r.attempt, r.rerun_of, r.started_by,
	r.status, r.stage, r.stored_bytes, r.started_at, r.finished_at,
	coalesce(r.file_id IS NULL OR r.attempt >= (SELECT max(x.attempt) FROM workflow_runs x WHERE x.file_id = r.file_id), true)`

// The latest column is NULL in INSERT ... RETURNING, where the subquery
// cannot see the new row yet; a run just created is the latest, hence true.

func scanRun(row pgx.Row) (*Run, error) {
	var r Run
	err := row.Scan(&r.ID, &r.OrgID, &r.FileID, &r.OwnerID, &r.OwnerName, &r.WorkflowVersion, &r.Attempt, &r.RerunOf, &r.StartedBy,
		&r.Status, &r.Stage, &r.StoredBytes, &r.StartedAt, &r.FinishedAt, &r.Latest)
	return &r, mapErr(err)
}

func scanRuns(rows pgx.Rows, err error) ([]Run, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// NewRun is how a run starts.
type NewRun struct {
	OrgID, FileID, OwnerID string
	WorkflowVersion        int
	RerunOf, StartedBy     *string
}

// CreateRun starts a run; its attempt number follows the file's last run.
func (s *Store) CreateRun(ctx context.Context, n NewRun) (*Run, error) {
	return scanRun(s.db.Write.QueryRow(ctx, `INSERT INTO workflow_runs
		(org_id, file_id, owner_id, owner_name, workflow_version, attempt, rerun_of, started_by)
		SELECT $1, $2, $3, (SELECT coalesce(nullif(name, ''), email) FROM users WHERE id=$3), $4,
			coalesce((SELECT max(attempt) FROM workflow_runs WHERE file_id=$2), 0) + 1, $5, $6
		RETURNING `+runColsFor("workflow_runs"), n.OrgID, n.FileID, n.OwnerID, n.WorkflowVersion, n.RerunOf, n.StartedBy))
}

func runColsFor(table string) string {
	return strings.ReplaceAll(runCols, "r.", table+".")
}

// StartStep adds the next step to a run.
func (s *Store) StartStep(ctx context.Context, runID string, st Step, actorID *string) error {
	var finished *time.Time
	if st.Status == StepPassed || st.Status == StepFailed {
		now := time.Now()
		finished = &now
	}
	_, err := s.db.Write.Exec(ctx, `INSERT INTO run_steps (run_id, seq, node_id, node_type, node_name, status, reason, actor_id, actor_name, finished_at)
		SELECT $1, coalesce((SELECT max(seq) FROM run_steps WHERE run_id=$1), 0) + 1, $2, $3, $4, $5, $6, $7,
			coalesce((SELECT coalesce(nullif(name, ''), email) FROM users WHERE id=$7), ''), $8`,
		runID, st.NodeID, st.NodeType, st.NodeName, st.Status, truncate(st.Reason, 4000), actorID, finished)
	return err
}

// EndStep sets the result of a run's open (running or waiting) step at a
// node. It reports false if there was no such open step.
func (s *Store) EndStep(ctx context.Context, runID, nodeID, status, reason string, actorID *string) (bool, error) {
	finished := "now()"
	if status == StepRunning || status == StepWaiting {
		finished = "NULL"
	}
	tag, err := s.db.Write.Exec(ctx, `UPDATE run_steps SET status=$3, reason=$4, actor_id=coalesce($5, actor_id),
		actor_name=coalesce((SELECT coalesce(nullif(name, ''), email) FROM users WHERE id=$5), actor_name), finished_at=`+finished+`
		WHERE run_id=$1 AND node_id=$2 AND status IN ('running', 'waiting')`, runID, nodeID, status, truncate(reason, 4000), actorID)
	return tag.RowsAffected() > 0, err
}

// SetRunStatus records where a run is and how it stands.
func (s *Store) SetRunStatus(ctx context.Context, runID, status, stage string) error {
	ended := status != RunRunning && status != RunWaiting
	_, err := s.db.Write.Exec(ctx, `UPDATE workflow_runs SET status=$2, stage=$3,
		finished_at = CASE WHEN $4 THEN coalesce(finished_at, now()) ELSE NULL END,
		stored_bytes = coalesce((SELECT sum(size) FROM file_chunks c WHERE c.file_id = workflow_runs.file_id), stored_bytes)
		WHERE id=$1`, runID, status, stage, ended)
	return err
}

// LatestRun returns the newest run of a file.
func (s *Store) LatestRun(ctx context.Context, fileID string) (*Run, error) {
	return scanRun(s.db.Write.QueryRow(ctx, "SELECT "+runCols+" FROM workflow_runs r WHERE r.file_id=$1 ORDER BY r.attempt DESC LIMIT 1", fileID))
}

// RunInOrg returns a run with its steps.
func (s *Store) RunInOrg(ctx context.Context, orgID, id string) (*Run, error) {
	r, err := scanRun(s.db.Write.QueryRow(ctx, "SELECT "+runCols+" FROM workflow_runs r WHERE r.id=$1 AND r.org_id=$2", id, orgID))
	if err != nil {
		return nil, err
	}
	r.Steps, err = s.stepsOf(ctx, r.ID)
	return r, err
}

// RunFilter narrows a run list.
type RunFilter struct {
	Status string // "" for all
	Limit  int
}

// ListRuns lists an organization's runs, newest first, with their steps.
func (s *Store) ListRuns(ctx context.Context, orgID string, f RunFilter) ([]Run, error) {
	runs, err := scanRuns(s.db.Read.Query(ctx, "SELECT "+runCols+` FROM workflow_runs r
		WHERE r.org_id=$1 AND ($2 = '' OR r.status = $2) ORDER BY r.started_at DESC LIMIT $3`, orgID, f.Status, f.Limit))
	if err != nil {
		return nil, err
	}
	return runs, s.addSteps(ctx, runs)
}

// RunsOfFile lists a file's runs, newest first, with their steps.
func (s *Store) RunsOfFile(ctx context.Context, fileID string) ([]Run, error) {
	runs, err := scanRuns(s.db.Read.Query(ctx, "SELECT "+runCols+" FROM workflow_runs r WHERE r.file_id=$1 ORDER BY r.attempt DESC", fileID))
	if err != nil {
		return nil, err
	}
	return runs, s.addSteps(ctx, runs)
}

// RunCounts counts an organization's runs by status.
func (s *Store) RunCounts(ctx context.Context, orgID string) (map[string]int, error) {
	rows, err := s.db.Read.Query(ctx, "SELECT status, count(*) FROM workflow_runs WHERE org_id=$1 GROUP BY status", orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			return nil, err
		}
		out[st] = n
	}
	return out, rows.Err()
}

func (s *Store) addSteps(ctx context.Context, runs []Run) error {
	for i := range runs {
		var err error
		if runs[i].Steps, err = s.stepsOf(ctx, runs[i].ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) stepsOf(ctx context.Context, runID string) ([]Step, error) {
	rows, err := s.db.Read.Query(ctx, `SELECT seq, node_id, node_type, node_name, status, reason, actor_name, started_at, finished_at
		FROM run_steps WHERE run_id=$1 ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		var st Step
		if err := rows.Scan(&st.Seq, &st.NodeID, &st.NodeType, &st.NodeName, &st.Status, &st.Reason, &st.ActorName, &st.StartedAt, &st.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// SetFileStage puts a file at a step of a workflow version (and records
// its outcome at an ending).
func (s *Store) SetFileStage(ctx context.Context, fileID string, version int, stage string, outcome *string) error {
	_, err := s.db.Write.Exec(ctx, "UPDATE files SET workflow_version=$2, stage=$3, outcome=$4 WHERE id=$1", fileID, version, stage, outcome)
	return err
}

// ClearReviews forgets a file's review decisions before a rerun (the old
// run's steps keep them).
func (s *Store) ClearReviews(ctx context.Context, fileID string) error {
	_, err := s.db.Write.Exec(ctx, "DELETE FROM file_reviews WHERE file_id=$1", fileID)
	return err
}

// AbleReviewers counts the active members holding a role who can open a
// file (its key was shared with them when it was uploaded).
func (s *Store) AbleReviewers(ctx context.Context, fileID, role string) (int, error) {
	var n int
	err := s.db.Write.QueryRow(ctx, `SELECT count(*) FROM file_recipients fr JOIN users u ON u.id = fr.user_id
		WHERE fr.file_id=$1 AND NOT u.disabled AND EXISTS (SELECT 1 FROM user_roles r WHERE r.user_id=u.id AND r.role=$2)`,
		fileID, role).Scan(&n)
	return n, err
}

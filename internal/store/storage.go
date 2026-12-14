package store

import (
	"context"
	"time"
)

// FullSync is the queue key that means "copy every object".
const FullSync = ""

// ReplicatedOrgs returns the IDs of organizations whose files must be
// copied to the backup store (their own choice, or required by the system).
func (s *Store) ReplicatedOrgs(ctx context.Context) ([]string, error) {
	rows, err := s.db.Read.Query(ctx, `SELECT o.id FROM organizations o CROSS JOIN system_settings st
		WHERE o.replicate OR st.replicate_all`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// IsReplicated reports whether one organization's files are replicated.
func (s *Store) IsReplicated(ctx context.Context, orgID string) (bool, error) {
	var on bool
	err := s.db.Write.QueryRow(ctx, `SELECT o.replicate OR st.replicate_all
		FROM organizations o CROSS JOIN system_settings st WHERE o.id=$1`, orgID).Scan(&on)
	return on, mapErr(err)
}

// QueueSync asks for one object (or, with FullSync, all objects) of an
// organization to be copied to the backup store.
func (s *Store) QueueSync(ctx context.Context, orgID, key string) error {
	_, err := s.db.Write.Exec(ctx, `INSERT INTO storage_sync (org_id, key) VALUES ($1,$2)
		ON CONFLICT (org_id, key) DO UPDATE SET next_at=now(), attempts=0`, orgID, key)
	return err
}

// SyncJob is one queued copy.
type SyncJob struct {
	OrgID    string
	Key      string
	Attempts int
}

// DueSyncs returns up to limit queued copies that are due.
func (s *Store) DueSyncs(ctx context.Context, limit int) ([]SyncJob, error) {
	rows, err := s.db.Write.Query(ctx, `SELECT org_id, key, attempts FROM storage_sync
		WHERE next_at <= now() ORDER BY next_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SyncJob
	for rows.Next() {
		var j SyncJob
		if err := rows.Scan(&j.OrgID, &j.Key, &j.Attempts); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// FinishSync removes a done copy from the queue.
func (s *Store) FinishSync(ctx context.Context, j SyncJob) error {
	_, err := s.db.Write.Exec(ctx, "DELETE FROM storage_sync WHERE org_id=$1 AND key=$2", j.OrgID, j.Key)
	return err
}

// RetrySync records a failed copy and schedules the next try, backing off
// up to an hour.
func (s *Store) RetrySync(ctx context.Context, j SyncJob, why string) error {
	wait := min(time.Duration(1<<min(j.Attempts, 12))*time.Second, time.Hour)
	_, err := s.db.Write.Exec(ctx, `UPDATE storage_sync SET attempts=attempts+1, next_at=now()+$3::interval, last_error=$4
		WHERE org_id=$1 AND key=$2`, j.OrgID, j.Key, wait.String(), truncate(why, 500))
	return err
}

// PendingSyncs counts queued copies, for the storage status page.
func (s *Store) PendingSyncs(ctx context.Context) (int, error) {
	var n int
	err := s.db.Read.QueryRow(ctx, "SELECT count(*) FROM storage_sync").Scan(&n)
	return n, err
}

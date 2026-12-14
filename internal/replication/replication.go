// Package replication keeps the backup store up to date: it works through
// the queue of objects whose backup copy is missing or stale.
package replication

import (
	"context"
	"log/slog"
	"time"

	"github.com/abnormisdictum/odrerir/internal/storage"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// Run processes the sync queue every interval until ctx ends.
func Run(ctx context.Context, st *store.Store, s *storage.Storage, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if s.HasBackup() {
			RunOnce(ctx, st, s)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunOnce handles the copies that are due now.
func RunOnce(ctx context.Context, st *store.Store, s *storage.Storage) {
	jobs, err := st.DueSyncs(ctx, 100)
	if err != nil {
		slog.Warn("replication: read queue", "err", err)
		return
	}
	for _, j := range jobs {
		if err := runJob(ctx, st, s, j); err != nil {
			slog.Warn("replication: copy failed, will retry", "org", j.OrgID, "key", j.Key, "err", err)
			st.RetrySync(ctx, j, err.Error())
			continue
		}
		st.FinishSync(ctx, j)
	}
}

func runJob(ctx context.Context, st *store.Store, s *storage.Storage, j store.SyncJob) error {
	on, err := st.IsReplicated(ctx, j.OrgID)
	if err != nil || !on {
		return err // replication was switched off: drop the job
	}
	jctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if j.Key == store.FullSync {
		return s.Backfill(jctx, j.OrgID)
	}
	return s.Sync(jctx, j.OrgID, j.Key)
}

// EnsureBuckets creates any missing organization buckets: in the main store
// for every organization, in the backup store for replicated ones.
func EnsureBuckets(ctx context.Context, st *store.Store, s *storage.Storage) {
	orgs, err := st.ListOrgs(ctx)
	if err != nil {
		slog.Warn("storage: list organizations", "err", err)
		return
	}
	replicated, _ := st.ReplicatedOrgs(ctx)
	rep := map[string]bool{}
	for _, id := range replicated {
		rep[id] = true
	}
	for _, o := range orgs {
		if err := s.Main.EnsureBucket(ctx, storage.Bucket(o.ID)); err != nil {
			slog.Warn("storage: main bucket", "org", o.Slug, "err", err)
		}
		if bk := s.Backup(); rep[o.ID] && bk != nil {
			if err := bk.EnsureBucket(ctx, storage.Bucket(o.ID)); err != nil {
				slog.Warn("storage: backup bucket", "org", o.Slug, "err", err)
			}
		}
	}
}

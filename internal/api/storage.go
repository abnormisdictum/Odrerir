package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/abnormisdictum/odrerir/internal/storage"
	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/token"
)

// targetStatus reports whether one store answers.
func targetStatus(ctx context.Context, t *storage.Target) map[string]any {
	if t == nil {
		return map[string]any{"configured": false}
	}
	st := map[string]any{"configured": true, "endpoint": t.Endpoint, "ok": true}
	if err := t.Ping(ctx); err != nil {
		st["ok"], st["error"] = false, "Not reachable."
	}
	return st
}

// storageStatus shows the stores, the cluster's own replication and the queue.
func (a *API) storageStatus(w http.ResponseWriter, r *http.Request, c *store.Context) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	pending, err := a.store.PendingSyncs(ctx)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"main":           targetStatus(ctx, a.storage.Main),
		"backup":         targetStatus(ctx, a.storage.Backup()),
		"pending_copies": pending,
	})
}

// storageTest writes, reads and deletes a small object in each store, so
// an admin can check the whole path, TLS and credentials included.
func (a *API) storageTest(w http.ResponseWriter, r *http.Request, c *store.Context) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	result := map[string]string{}
	for name, t := range map[string]*storage.Target{"main": a.storage.Main, "backup": a.storage.Backup()} {
		if t == nil {
			continue
		}
		result[name] = "ok"
		if err := probe(ctx, t); err != nil {
			slog.Warn("storage test", "store", name, "err", err)
			result[name] = "failed (details in the server log)"
		}
	}
	a.audit(r, nil, &c.User.ID, "storage.test", "")
	writeJSON(w, http.StatusOK, result)
}

const probeBucket = "odrerir-system"

func probe(ctx context.Context, t *storage.Target) error {
	if err := t.EnsureBucket(ctx, probeBucket); err != nil {
		return err
	}
	key, data := "probe/"+token.New(), []byte(token.New())
	if err := t.Put(ctx, probeBucket, key, data); err != nil {
		return err
	}
	got, err := t.Get(ctx, probeBucket, key)
	if err != nil {
		return err
	}
	if string(got) != string(data) {
		return errors.New("read back different data")
	}
	return t.Delete(ctx, probeBucket, key)
}

// queueFullSync asks for all of an organization's files to be copied.
func (a *API) queueFullSync(r *http.Request, orgID string) {
	if err := a.store.QueueSync(r.Context(), orgID, store.FullSync); err != nil {
		slog.Error("queue backup copy", "org", orgID, "err", err)
	}
}

// ensureBuckets creates a new organization's bucket(s). A store that is down
// does not stop the organization being created: buckets are also checked
// at every server start.
func (a *API) ensureBuckets(r *http.Request, orgID string) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := a.storage.Main.EnsureBucket(ctx, storage.Bucket(orgID)); err != nil {
		slog.Warn("create bucket", "org", orgID, "err", err)
	}
}

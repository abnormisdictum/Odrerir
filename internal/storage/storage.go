package storage

import (
	"context"
	"errors"
	"sync/atomic"
)

// Storage is the main store plus the optional backup store. The backup
// store can be changed while the server runs (SetBackup).
type Storage struct {
	Main   *Target
	backup atomic.Pointer[Target] // nil when no backup store is set up
}

// Bucket returns an organization's bucket name. Each organization has its
// own bucket, so one tenant's keys can never name another tenant's files.
func Bucket(orgID string) string { return "org-" + orgID }

// Backup returns the backup store, or nil.
func (s *Storage) Backup() *Target {
	if s == nil {
		return nil
	}
	return s.backup.Load()
}

// SetBackup switches to another backup store; nil turns backup copies off.
func (s *Storage) SetBackup(t *Target) { s.backup.Store(t) }

// HasBackup reports whether a backup store is set up.
func (s *Storage) HasBackup() bool { return s.Backup() != nil }

// Put stores data in the main store and, when replicate is true, in the
// backup store too. A failed backup write does not fail the call: it is
// returned as backupErr so the caller can queue the copy for later.
func (s *Storage) Put(ctx context.Context, orgID, key string, data []byte, replicate bool) (backupErr error, err error) {
	b := Bucket(orgID)
	if err := s.Main.Put(ctx, b, key, data); err != nil {
		return nil, err
	}
	if bk := s.Backup(); replicate && bk != nil {
		backupErr = bk.Put(ctx, b, key, data)
	}
	return backupErr, nil
}

// Get reads from the main store. When replicate is true and the main store
// fails (not merely "not found"), it fails over to the backup store.
func (s *Storage) Get(ctx context.Context, orgID, key string, replicate bool) ([]byte, error) {
	b := Bucket(orgID)
	data, err := s.Main.Get(ctx, b, key)
	bk := s.Backup()
	if err == nil || errors.Is(err, ErrNotFound) || !replicate || bk == nil {
		return data, err
	}
	return bk.Get(ctx, b, key)
}

// Delete removes an object from the main store and, if replicated, the backup.
func (s *Storage) Delete(ctx context.Context, orgID, key string, replicate bool) (backupErr error, err error) {
	b := Bucket(orgID)
	if err := s.Main.Delete(ctx, b, key); err != nil {
		return nil, err
	}
	if bk := s.Backup(); replicate && bk != nil {
		backupErr = bk.Delete(ctx, b, key)
	}
	return backupErr, nil
}

// Sync makes the backup copy of one object match the main store: copies
// it, or deletes the backup copy if the main object is gone.
func (s *Storage) Sync(ctx context.Context, orgID, key string) error {
	bk := s.Backup()
	if bk == nil {
		return nil
	}
	b := Bucket(orgID)
	data, err := s.Main.Get(ctx, b, key)
	if errors.Is(err, ErrNotFound) {
		return bk.Delete(ctx, b, key)
	}
	if err != nil {
		return err
	}
	return bk.Put(ctx, b, key, data)
}

// Backfill copies every object of an organization to the backup store.
// It is used when replication is switched on for files already stored.
func (s *Storage) Backfill(ctx context.Context, orgID string) error {
	bk := s.Backup()
	if bk == nil {
		return nil
	}
	b := Bucket(orgID)
	if err := bk.EnsureBucket(ctx, b); err != nil {
		return err
	}
	return s.Main.List(ctx, b, "", func(key string) error { return s.Sync(ctx, orgID, key) })
}

// DeletePrefix removes every object whose key starts with prefix, from the
// main store and (if replicate) the backup store.
func (s *Storage) DeletePrefix(ctx context.Context, orgID, prefix string, replicate bool) error {
	b := Bucket(orgID)
	var keys []string
	if err := s.Main.List(ctx, b, prefix, func(k string) error { keys = append(keys, k); return nil }); err != nil {
		return err
	}
	for _, k := range keys {
		if _, err := s.Delete(ctx, orgID, k, replicate); err != nil {
			return err
		}
	}
	if bk := s.Backup(); replicate && bk != nil {
		return bk.List(ctx, b, prefix, func(k string) error { return bk.Delete(ctx, b, k) })
	}
	return nil
}

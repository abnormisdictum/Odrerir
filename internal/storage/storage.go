package storage

import (
	"context"
	"errors"
)

// Storage is the main store plus the optional backup store.
type Storage struct {
	Main   *Target
	Backup *Target // nil when no backup store is configured
}

// Bucket returns an organization's bucket name. Each organization has its
// own bucket, so one tenant's keys can never name another tenant's files.
func Bucket(orgID string) string { return "org-" + orgID }

// HasBackup reports whether a backup store is configured.
func (s *Storage) HasBackup() bool { return s != nil && s.Backup != nil }

// Put stores data in the main store and, when replicate is true, in the
// backup store too. A failed backup write does not fail the call: it is
// returned as backupErr so the caller can queue the copy for later.
func (s *Storage) Put(ctx context.Context, orgID, key string, data []byte, replicate bool) (backupErr error, err error) {
	b := Bucket(orgID)
	if err := s.Main.Put(ctx, b, key, data); err != nil {
		return nil, err
	}
	if replicate && s.Backup != nil {
		backupErr = s.Backup.Put(ctx, b, key, data)
	}
	return backupErr, nil
}

// Get reads from the main store. When replicate is true and the main store
// fails (not merely "not found"), it fails over to the backup store.
func (s *Storage) Get(ctx context.Context, orgID, key string, replicate bool) ([]byte, error) {
	b := Bucket(orgID)
	data, err := s.Main.Get(ctx, b, key)
	if err == nil || errors.Is(err, ErrNotFound) || !replicate || s.Backup == nil {
		return data, err
	}
	return s.Backup.Get(ctx, b, key)
}

// Delete removes an object from the main store and, if replicated, the backup.
func (s *Storage) Delete(ctx context.Context, orgID, key string, replicate bool) (backupErr error, err error) {
	b := Bucket(orgID)
	if err := s.Main.Delete(ctx, b, key); err != nil {
		return nil, err
	}
	if replicate && s.Backup != nil {
		backupErr = s.Backup.Delete(ctx, b, key)
	}
	return backupErr, nil
}

// Sync makes the backup copy of one object match the main store: copies
// it, or deletes the backup copy if the main object is gone.
func (s *Storage) Sync(ctx context.Context, orgID, key string) error {
	if s.Backup == nil {
		return nil
	}
	b := Bucket(orgID)
	data, err := s.Main.Get(ctx, b, key)
	if errors.Is(err, ErrNotFound) {
		return s.Backup.Delete(ctx, b, key)
	}
	if err != nil {
		return err
	}
	return s.Backup.Put(ctx, b, key, data)
}

// Backfill copies every object of an organization to the backup store.
// It is used when replication is switched on for files already stored.
func (s *Storage) Backfill(ctx context.Context, orgID string) error {
	if s.Backup == nil {
		return nil
	}
	b := Bucket(orgID)
	if err := s.Backup.EnsureBucket(ctx, b); err != nil {
		return err
	}
	return s.Main.List(ctx, b, func(key string) error { return s.Sync(ctx, orgID, key) })
}

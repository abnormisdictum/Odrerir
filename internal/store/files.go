package store

import (
	"context"
	"time"
)

// UserKeys are a person's public keys and their private keys, encrypted on
// their device with their passphrase (the server cannot open the bundle).
type UserKeys struct {
	KEMPublic     []byte    `json:"kem_public"`
	MLDSAPublic   []byte    `json:"mldsa_public"`
	Ed25519Public []byte    `json:"ed25519_public"`
	PrivateBundle []byte    `json:"private_bundle"`
	CreatedAt     time.Time `json:"created_at"`
}

// KeysFor reads a person's keys; ErrNotFound if they have none yet.
func (s *Store) KeysFor(ctx context.Context, userID string) (*UserKeys, error) {
	var k UserKeys
	err := s.db.Write.QueryRow(ctx, `SELECT kem_public, mldsa_public, ed25519_public, private_bundle, created_at
		FROM user_keys WHERE user_id=$1`, userID).Scan(&k.KEMPublic, &k.MLDSAPublic, &k.Ed25519Public, &k.PrivateBundle, &k.CreatedAt)
	return &k, mapErr(err)
}

// CreateKeys stores a person's first keys; ErrConflict if they have keys.
func (s *Store) CreateKeys(ctx context.Context, userID string, k UserKeys) error {
	_, err := s.db.Write.Exec(ctx, `INSERT INTO user_keys (user_id, kem_public, mldsa_public, ed25519_public, private_bundle)
		VALUES ($1,$2,$3,$4,$5)`, userID, k.KEMPublic, k.MLDSAPublic, k.Ed25519Public, k.PrivateBundle)
	return mapErr(err)
}

// SetPrivateBundle replaces the encrypted private keys (a new passphrase).
func (s *Store) SetPrivateBundle(ctx context.Context, userID string, bundle []byte) error {
	return one(s.db.Write.Exec(ctx, "UPDATE user_keys SET private_bundle=$2, updated_at=now() WHERE user_id=$1", userID, bundle))
}

// File is an uploaded (or uploading) file in a person's folder.
type File struct {
	ID         string     `json:"id"`
	OrgID      string     `json:"org_id"`
	OwnerID    string     `json:"owner_id"`
	State      string     `json:"state"`
	ChunkCount *int       `json:"chunk_count"`
	Manifest   []byte     `json:"manifest,omitempty"`
	SigMLDSA   []byte     `json:"sig_mldsa,omitempty"`
	SigEd25519 []byte     `json:"sig_ed25519,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	StoredSize int64      `json:"stored_bytes"`
}

const fileCols = `f.id, f.org_id, f.owner_id, f.state, f.chunk_count, f.manifest, f.sig_mldsa, f.sig_ed25519,
	f.created_at, f.finished_at, coalesce((SELECT sum(size) FROM file_chunks c WHERE c.file_id=f.id), 0)`

// CreateFile starts an upload in a person's folder.
func (s *Store) CreateFile(ctx context.Context, orgID, ownerID string) (*File, error) {
	var f File
	err := s.db.Write.QueryRow(ctx, `INSERT INTO files (org_id, owner_id) VALUES ($1,$2) RETURNING id, org_id, owner_id, state, created_at`,
		orgID, ownerID).Scan(&f.ID, &f.OrgID, &f.OwnerID, &f.State, &f.CreatedAt)
	return &f, mapErr(err)
}

// OwnFile finds a file in a person's folder; ErrNotFound for anyone else's.
func (s *Store) OwnFile(ctx context.Context, ownerID, fileID string) (*File, error) {
	var f File
	err := s.db.Write.QueryRow(ctx, "SELECT "+fileCols+" FROM files f WHERE f.id=$1 AND f.owner_id=$2", fileID, ownerID).Scan(
		&f.ID, &f.OrgID, &f.OwnerID, &f.State, &f.ChunkCount, &f.Manifest, &f.SigMLDSA, &f.SigEd25519, &f.CreatedAt, &f.FinishedAt, &f.StoredSize)
	return &f, mapErr(err)
}

// ListFiles lists a person's finished files, newest first.
func (s *Store) ListFiles(ctx context.Context, ownerID string) ([]File, error) {
	rows, err := s.db.Read.Query(ctx, "SELECT "+fileCols+" FROM files f WHERE f.owner_id=$1 AND f.state='ready' ORDER BY f.created_at DESC LIMIT 1000", ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []File{}
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.ID, &f.OrgID, &f.OwnerID, &f.State, &f.ChunkCount, &f.Manifest, &f.SigMLDSA, &f.SigEd25519, &f.CreatedAt, &f.FinishedAt, &f.StoredSize); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// PutChunk records a stored chunk (replacing an earlier upload of it).
func (s *Store) PutChunk(ctx context.Context, fileID string, idx int, hash []byte, size int) error {
	_, err := s.db.Write.Exec(ctx, `INSERT INTO file_chunks (file_id, idx, hash, size) VALUES ($1,$2,$3,$4)
		ON CONFLICT (file_id, idx) DO UPDATE SET hash=excluded.hash, size=excluded.size`, fileID, idx, hash, size)
	return err
}

// ChunkHashes returns the stored chunk hashes in index order, or nil if
// the indexes are not exactly 0..n-1.
func (s *Store) ChunkHashes(ctx context.Context, fileID string) ([][]byte, error) {
	rows, err := s.db.Write.Query(ctx, "SELECT idx, hash FROM file_chunks WHERE file_id=$1 ORDER BY idx", fileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]byte
	for rows.Next() {
		var idx int
		var h []byte
		if err := rows.Scan(&idx, &h); err != nil {
			return nil, err
		}
		if idx != len(out) {
			return nil, rows.Err()
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// FinishFile stores the checked, signed manifest and marks the file ready.
func (s *Store) FinishFile(ctx context.Context, fileID string, chunks int, manifest, sigMLDSA, sigEd25519 []byte) error {
	return one(s.db.Write.Exec(ctx, `UPDATE files SET state='ready', chunk_count=$2, manifest=$3, sig_mldsa=$4, sig_ed25519=$5,
		finished_at=now() WHERE id=$1 AND state='uploading'`, fileID, chunks, manifest, sigMLDSA, sigEd25519))
}

// ChunkCount returns how many chunks are stored for a file.
func (s *Store) ChunkCount(ctx context.Context, fileID string) (int, error) {
	var n int
	err := s.db.Write.QueryRow(ctx, "SELECT count(*) FROM file_chunks WHERE file_id=$1", fileID).Scan(&n)
	return n, err
}

// DeleteFile removes a file's records (its chunks must be deleted from
// storage first).
func (s *Store) DeleteFile(ctx context.Context, fileID string) error {
	_, err := s.db.Write.Exec(ctx, "DELETE FROM files WHERE id=$1", fileID)
	return err
}

// StaleUploads returns uploads started before the cutoff and never
// finished, with their stored chunk counts.
func (s *Store) StaleUploads(ctx context.Context, before time.Time) ([]File, error) {
	rows, err := s.db.Write.Query(ctx, `SELECT f.id, f.org_id, f.owner_id, (SELECT count(*) FROM file_chunks c WHERE c.file_id=f.id)
		FROM files f WHERE f.state='uploading' AND f.created_at < $1 LIMIT 100`, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		var f File
		var n int
		if err := rows.Scan(&f.ID, &f.OrgID, &f.OwnerID, &n); err != nil {
			return nil, err
		}
		f.ChunkCount = &n
		out = append(out, f)
	}
	return out, rows.Err()
}

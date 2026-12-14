package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// nullID turns "" into NULL for optional uuid parameters.
func nullID(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}

// likePattern makes a case-insensitive "contains" pattern from typed
// text, so % and _ match only themselves; "" stays "" (no filter).
func likePattern(q string) string {
	if q == "" {
		return ""
	}
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// ServiceKey reads an organization's service key for the key service.
func (s *Store) ServiceKey(ctx context.Context, orgID string) (public, sealed []byte, found bool, err error) {
	err = s.db.Write.QueryRow(ctx, "SELECT kem_public, sealed FROM org_service_keys WHERE org_id=$1", orgID).Scan(&public, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, false, nil
	}
	return public, sealed, err == nil, mapErr(err)
}

// AddServiceKey saves an organization's first service key; an existing
// key is kept (it is never replaced).
func (s *Store) AddServiceKey(ctx context.Context, orgID string, public, sealed []byte) error {
	_, err := s.db.Write.Exec(ctx, `INSERT INTO org_service_keys (org_id, kem_public, sealed) VALUES ($1,$2,$3)
		ON CONFLICT (org_id) DO NOTHING`, orgID, public, sealed)
	return mapErr(err)
}

// SetServiceKey stores the key of one of an artist's listed tracks,
// wrapped to the organization's service key.
func (s *Store) SetServiceKey(ctx context.Context, artistID, fileID string, wrapped []byte) error {
	return one(s.db.Write.Exec(ctx, "UPDATE listings SET service_key=$3 WHERE file_id=$1 AND artist_id=$2",
		fileID, artistID, wrapped))
}

// Grant is a purchase whose key can be wrapped to its listener now: the
// artist shared the track key and the listener has a public key.
type Grant struct {
	OrgID, FileID, ListenerID string
	Wrapped                   []byte // K wrapped to the service key
	ListenerKey               []byte // the listener's X-Wing public key
}

// WaitingGrants lists such purchases, optionally only one listener's or
// one track's ("" for any).
func (s *Store) WaitingGrants(ctx context.Context, listenerID, fileID string, limit int) ([]Grant, error) {
	rows, err := s.db.Write.Query(ctx, `SELECT b.org_id, b.file_id, b.listener_id, l.service_key, k.kem_public
		FROM library b JOIN listings l ON l.file_id=b.file_id AND l.org_id=b.org_id
		JOIN user_keys k ON k.user_id=b.listener_id JOIN users u ON u.id=b.listener_id AND u.org_id=b.org_id
		WHERE b.key_state='waiting' AND l.service_key IS NOT NULL
			AND ($1::uuid IS NULL OR b.listener_id=$1) AND ($2::uuid IS NULL OR b.file_id=$2)
		LIMIT $3`, nullID(listenerID), nullID(fileID), limit)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Grant, error) {
		var g Grant
		return g, r.Scan(&g.OrgID, &g.FileID, &g.ListenerID, &g.Wrapped, &g.ListenerKey)
	})
}

// SetLibraryKey stores the track key wrapped to the listener.
func (s *Store) SetLibraryKey(ctx context.Context, listenerID, fileID string, wrapped []byte) error {
	return one(s.db.Write.Exec(ctx, `UPDATE library SET key_state='ready', wrapped_key=$3
		WHERE listener_id=$1 AND file_id=$2 AND key_state='waiting'`, listenerID, fileID, wrapped))
}

// PlayableTrack is what a listener's player needs to open a track they
// own: the signed manifest, the artist's signing keys, and the track key
// wrapped to the listener.
type PlayableTrack struct {
	FileID       string `json:"file_id"`
	OrgID        string `json:"org_id"`
	OwnerID      string `json:"owner_id"`
	Title        string `json:"title"`
	ArtistName   string `json:"artist_name"`
	ChunkSize    int    `json:"chunk_size"`
	ChunkCount   int    `json:"chunk_count"`
	Manifest     []byte `json:"manifest"`
	SigMLDSA     []byte `json:"sig_mldsa"`
	SigEd25519   []byte `json:"sig_ed25519"`
	OwnerMLDSA   []byte `json:"owner_mldsa_public"`
	OwnerEd25519 []byte `json:"owner_ed25519_public"`
	WrappedKey   []byte `json:"wrapped_key"`
	File         *File  `json:"-"`
}

// PlayableTrack loads a track in a listener's library, in their own
// organization, whose key is ready.
func (s *Store) PlayableTrack(ctx context.Context, orgID, listenerID, fileID string) (*PlayableTrack, error) {
	f, err := scanFile(s.db.Write.QueryRow(ctx, "SELECT "+fileCols+` FROM files f
		JOIN library b ON b.file_id=f.id AND b.listener_id=$2 AND b.org_id=$3 AND b.key_state='ready'
		WHERE f.id=$1 AND f.org_id=$3 AND f.state='ready'`, fileID, listenerID, orgID))
	if err != nil {
		return nil, err
	}
	t := &PlayableTrack{FileID: f.ID, OrgID: f.OrgID, OwnerID: f.OwnerID, ChunkSize: f.ChunkSize, Manifest: f.Manifest,
		SigMLDSA: f.SigMLDSA, SigEd25519: f.SigEd25519, File: f}
	if f.ChunkCount != nil {
		t.ChunkCount = *f.ChunkCount
	}
	err = s.db.Write.QueryRow(ctx, `SELECT o.title, o.artist_name, b.wrapped_key, k.mldsa_public, k.ed25519_public
		FROM library b JOIN orders o ON o.id=b.order_id JOIN user_keys k ON k.user_id=$3
		WHERE b.listener_id=$1 AND b.file_id=$2`, listenerID, fileID, f.OwnerID).
		Scan(&t.Title, &t.ArtistName, &t.WrappedKey, &t.OwnerMLDSA, &t.OwnerEd25519)
	return t, mapErr(err)
}

// LibraryItem is a track a listener bought.
type LibraryItem struct {
	FileID     string  `json:"file_id"`
	OrderID    string  `json:"order_id"`
	Title      string  `json:"title"`
	ArtistID   *string `json:"artist_id"`
	ArtistName string  `json:"artist_name"`
	KeyState   string  `json:"key_state"`
	// While the key waits: "your_key" (the listener has no encryption key
	// yet) or "artist" (the artist has not shared the track key yet).
	WaitingFor string    `json:"waiting_for,omitempty"`
	Live       bool      `json:"live"`
	GrantedAt  time.Time `json:"granted_at"`
}

// Library lists what a listener has bought, newest first.
func (s *Store) Library(ctx context.Context, listenerID string) ([]LibraryItem, error) {
	rows, err := s.db.Write.Query(ctx, `SELECT l.file_id, l.order_id, o.title, o.artist_id, o.artist_name, l.key_state, o.live, l.granted_at,
			CASE WHEN l.key_state='ready' THEN ''
				WHEN NOT EXISTS (SELECT 1 FROM user_keys k WHERE k.user_id=l.listener_id) THEN 'your_key'
				ELSE 'artist' END
		FROM library l JOIN orders o ON o.id=l.order_id WHERE l.listener_id=$1 ORDER BY l.granted_at DESC`, listenerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (LibraryItem, error) {
		var i LibraryItem
		return i, r.Scan(&i.FileID, &i.OrderID, &i.Title, &i.ArtistID, &i.ArtistName, &i.KeyState, &i.Live, &i.GrantedAt, &i.WaitingFor)
	})
}

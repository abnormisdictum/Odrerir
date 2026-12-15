package store

import (
	"context"
	"crypto/rand"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// NewID returns a random (version 4) UUID, for rows whose id must be known
// before they are written (a sealed value is bound to it).
func NewID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// OrgBilling reads an organization's store settings (JSON); nil means the
// defaults.
func (s *Store) OrgBilling(ctx context.Context, orgID string) ([]byte, error) {
	var data []byte
	err := s.db.Write.QueryRow(ctx, "SELECT billing FROM organizations WHERE id=$1", orgID).Scan(&data)
	return data, mapErr(err)
}

// SetOrgBilling saves an organization's store settings.
func (s *Store) SetOrgBilling(ctx context.Context, orgID string, data []byte) error {
	return one(s.db.Write.Exec(ctx, "UPDATE organizations SET billing=$2 WHERE id=$1", orgID, data))
}

// PaymentAccount is an artist's account with a payment provider.
type PaymentAccount struct {
	ID        string            `json:"id"`
	OrgID     string            `json:"org_id"`
	OwnerID   string            `json:"owner_id"`
	Provider  string            `json:"provider"`
	Label     string            `json:"label"`
	Live      bool              `json:"live"`
	Public    map[string]string `json:"public"`
	Sealed    []byte            `json:"-"`
	Disabled  bool              `json:"disabled"`
	CreatedAt time.Time         `json:"created_at"`
}

const accountCols = "id, org_id, owner_id, provider, label, live, public, sealed, disabled, created_at"

func scanAccount(row pgx.Row) (*PaymentAccount, error) {
	var a PaymentAccount
	err := row.Scan(&a.ID, &a.OrgID, &a.OwnerID, &a.Provider, &a.Label, &a.Live, &a.Public, &a.Sealed, &a.Disabled, &a.CreatedAt)
	return &a, mapErr(err)
}

// CreatePaymentAccount saves a new payment account (its ID set by NewID).
func (s *Store) CreatePaymentAccount(ctx context.Context, a PaymentAccount) error {
	_, err := s.db.Write.Exec(ctx, `INSERT INTO payment_accounts (id, org_id, owner_id, provider, label, live, public, sealed)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, a.ID, a.OrgID, a.OwnerID, a.Provider, a.Label, a.Live, a.Public, a.Sealed)
	return mapErr(err)
}

// PaymentAccounts lists an artist's payment accounts, newest first.
func (s *Store) PaymentAccounts(ctx context.Context, ownerID string) ([]PaymentAccount, error) {
	rows, err := s.db.Write.Query(ctx, "SELECT "+accountCols+" FROM payment_accounts WHERE owner_id=$1 ORDER BY created_at DESC", ownerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (PaymentAccount, error) {
		a, err := scanAccount(r)
		return *a, err
	})
}

// PaymentAccountByID reads a payment account, with its sealed settings.
func (s *Store) PaymentAccountByID(ctx context.Context, id string) (*PaymentAccount, error) {
	return scanAccount(s.db.Write.QueryRow(ctx, "SELECT "+accountCols+" FROM payment_accounts WHERE id=$1", id))
}

// DisablePaymentAccount stops an artist's account taking new payments and
// takes their tracks that use it off sale. It is kept, so past sales can
// still be refunded.
func (s *Store) DisablePaymentAccount(ctx context.Context, ownerID, id string) error {
	return pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		if err := one(tx.Exec(ctx, "UPDATE payment_accounts SET disabled=true WHERE id=$1 AND owner_id=$2", id, ownerID)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE listings SET on_sale=false, updated_at=now() WHERE account_id=$1", id)
		return err
	})
}

// Listing is a published track offered for sale.
type Listing struct {
	FileID     string    `json:"file_id"`
	OrgID      string    `json:"org_id"`
	ArtistID   string    `json:"artist_id"`
	ArtistName string    `json:"artist_name"`
	Title      string    `json:"title"`
	Currency   string    `json:"currency"`
	Price      int64     `json:"price"`
	AccountID  string    `json:"account_id"`
	OnSale     bool      `json:"on_sale"`
	UpdatedAt  time.Time `json:"updated_at"`
	KeyShared  bool      `json:"key_shared"` // the artist shared the track key with the key service
}

const listingCols = `l.file_id, l.org_id, l.artist_id, coalesce(nullif(u.name, ''), 'Unnamed artist'), l.title, l.currency, l.price,
	l.account_id, l.on_sale, l.updated_at, l.service_key IS NOT NULL`

func scanListing(row pgx.Row) (*Listing, error) {
	var l Listing
	err := row.Scan(&l.FileID, &l.OrgID, &l.ArtistID, &l.ArtistName, &l.Title, &l.Currency, &l.Price, &l.AccountID, &l.OnSale, &l.UpdatedAt, &l.KeyShared)
	return &l, mapErr(err)
}

func collectListings(rows pgx.Rows, err error) ([]Listing, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Listing, error) {
		l, err := scanListing(r)
		return *l, err
	})
}

// SaleListing reads a listing that can be bought now: on sale, its file
// published, its payment account enabled.
func (s *Store) SaleListing(ctx context.Context, orgID, fileID string) (*Listing, error) {
	return scanListing(s.db.Write.QueryRow(ctx, "SELECT "+listingCols+` FROM listings l JOIN users u ON u.id=l.artist_id
		JOIN files f ON f.id=l.file_id JOIN payment_accounts a ON a.id=l.account_id
		WHERE l.file_id=$1 AND l.org_id=$2 AND l.on_sale AND f.outcome='published' AND NOT a.disabled AND NOT u.disabled`, fileID, orgID))
}

// ListingFilter narrows StoreListings. OrgID is required.
type ListingFilter struct {
	OrgID    string
	ArtistID string // only this artist's tracks
	Query    string // title or artist name contains this text
	Limit    int    // at most 500
}

// StoreListings lists what can be bought in an organization, newest first.
func (s *Store) StoreListings(ctx context.Context, f ListingFilter) ([]Listing, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 500
	}
	return collectListings(s.db.Read.Query(ctx, "SELECT "+listingCols+` FROM listings l JOIN users u ON u.id=l.artist_id
		JOIN files f ON f.id=l.file_id JOIN payment_accounts a ON a.id=l.account_id
		WHERE l.org_id=$1 AND l.on_sale AND f.outcome='published' AND NOT a.disabled AND NOT u.disabled
			AND ($2::uuid IS NULL OR l.artist_id=$2)
			AND ($3 = '' OR l.title ILIKE $3 ESCAPE '\' OR u.name ILIKE $3 ESCAPE '\')
		ORDER BY l.updated_at DESC LIMIT $4`, f.OrgID, nullID(f.ArtistID), likePattern(f.Query), f.Limit))
}

// ArtistTrack is one of an artist's published files and its listing, if any.
type ArtistTrack struct {
	FileID      string    `json:"file_id"`
	PublishedAt time.Time `json:"published_at"`
	Listing     *Listing  `json:"listing"`
}

// ArtistTracks lists an artist's published files with their listings.
func (s *Store) ArtistTracks(ctx context.Context, artistID string) ([]ArtistTrack, error) {
	rows, err := s.db.Write.Query(ctx, `SELECT f.id, coalesce(f.finished_at, f.created_at) FROM files f
		WHERE f.owner_id=$1 AND f.outcome='published' ORDER BY f.created_at DESC`, artistID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ArtistTrack, error) {
		var t ArtistTrack
		return t, r.Scan(&t.FileID, &t.PublishedAt)
	})
	if err != nil {
		return nil, err
	}
	ls, err := collectListings(s.db.Write.Query(ctx, "SELECT "+listingCols+" FROM listings l JOIN users u ON u.id=l.artist_id WHERE l.artist_id=$1", artistID))
	if err != nil {
		return nil, err
	}
	for i := range out {
		for j := range ls {
			if ls[j].FileID == out[i].FileID {
				out[i].Listing = &ls[j]
			}
		}
	}
	return out, nil
}

// PutListing offers (or changes) one of an artist's published tracks. The
// file must be theirs and published, and the account theirs and enabled.
// ServiceKey, when given, is the track key wrapped to the key service;
// otherwise the one saved before stays. A track is only on sale with one,
// so a successful payment alone gives the buyer the track (ErrInvalid).
func (s *Store) PutListing(ctx context.Context, l Listing, serviceKey []byte) error {
	return one(s.db.Write.Exec(ctx, `INSERT INTO listings (file_id, org_id, artist_id, title, currency, price, account_id, on_sale, service_key)
		SELECT f.id, f.org_id, f.owner_id, $3, $4, $5, a.id, $6,
			coalesce($8, (SELECT service_key FROM listings WHERE file_id=f.id)) FROM files f
		JOIN payment_accounts a ON a.id=$7 AND a.owner_id=f.owner_id AND NOT a.disabled
		WHERE f.id=$1 AND f.owner_id=$2 AND f.outcome='published'
		ON CONFLICT (file_id) DO UPDATE SET title=EXCLUDED.title, currency=EXCLUDED.currency, price=EXCLUDED.price,
			account_id=EXCLUDED.account_id, on_sale=EXCLUDED.on_sale,
			service_key=EXCLUDED.service_key, updated_at=now()`,
		l.FileID, l.ArtistID, l.Title, l.Currency, l.Price, l.OnSale, l.AccountID, serviceKey))
}

// CreateTestPayment opens a payment of the test provider.
func (s *Store) CreateTestPayment(ctx context.Context, orderID, currency string, amount int64) error {
	_, err := s.db.Write.Exec(ctx, "INSERT INTO test_payments (order_id, currency, amount) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING", orderID, currency, amount)
	return mapErr(err)
}

// TestPayment reads a test payment.
func (s *Store) TestPayment(ctx context.Context, orderID string) (status, currency string, amount int64, err error) {
	err = mapErr(s.db.Write.QueryRow(ctx, "SELECT status, currency, amount FROM test_payments WHERE order_id=$1", orderID).Scan(&status, &currency, &amount))
	return
}

// AnswerTestPayment is the listener paying or declining on the test
// checkout page. Only their own open payment can be answered.
func (s *Store) AnswerTestPayment(ctx context.Context, listenerID, orderID string, pay bool) error {
	status := "declined"
	if pay {
		status = "paid"
	}
	return one(s.db.Write.Exec(ctx, `UPDATE test_payments t SET status=$3 FROM orders o
		WHERE t.order_id=$1 AND o.id=t.order_id AND o.listener_id=$2 AND t.status='open'`, orderID, listenerID, status))
}

// RefundTestPayment marks a test payment refunded.
func (s *Store) RefundTestPayment(ctx context.Context, orderID string) error {
	_, err := s.db.Write.Exec(ctx, "UPDATE test_payments SET status='refunded' WHERE order_id=$1 AND status IN ('paid', 'refunded')", orderID)
	return mapErr(err)
}

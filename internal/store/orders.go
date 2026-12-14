package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/abnormisdictum/odrerir/internal/ledger"
)

// Order statuses.
const (
	OrderStarting  = "starting"  // made, checkout not opened yet
	OrderPending   = "pending"   // the listener is at the provider's checkout
	OrderPaid      = "paid"      // paid, in the books and the listener's library
	OrderFailed    = "failed"    // cancelled, declined, expired, or the checkout could not open
	OrderRefunding = "refunding" // a refund is being sent to the provider
	OrderRefunded  = "refunded"  // refunded and reversed in the books
	OrderAttention = "attention" // the provider reported something that does not match: a person must look
)

// Order is a listener's purchase of one track.
type Order struct {
	ID           string          `json:"id"`
	OrgID        string          `json:"org_id"`
	ListenerID   string          `json:"listener_id"`
	ListenerName string          `json:"listener_name"`
	ArtistID     string          `json:"artist_id"`
	ArtistName   string          `json:"artist_name"`
	FileID       string          `json:"file_id"`
	Title        string          `json:"title"`
	Currency     string          `json:"currency"`
	Price        int64           `json:"price"`
	Fee          int64           `json:"fee"`
	Total        int64           `json:"total"`
	FeeRule      json.RawMessage `json:"fee_rule"`
	AccountID    string          `json:"account_id"`
	Provider     string          `json:"provider"`
	Live         bool            `json:"live"`
	ProviderRef  string          `json:"-"`
	PaymentRef   string          `json:"-"`
	Status       string          `json:"status"`
	Problem      string          `json:"problem"`
	CreatedAt    time.Time       `json:"created_at"`
	PaidAt       *time.Time      `json:"paid_at"`
	RefundedAt   *time.Time      `json:"refunded_at"`
}

const orderCols = `id, org_id, coalesce(listener_id::text, ''), listener_name, coalesce(artist_id::text, ''), artist_name,
	coalesce(file_id::text, ''), title, currency, price, fee, total, fee_rule, coalesce(account_id::text, ''), provider, live,
	coalesce(provider_ref, ''), coalesce(payment_ref, ''), status, problem, created_at, paid_at, refunded_at`

func scanOrder(row pgx.Row) (*Order, error) {
	var o Order
	err := row.Scan(&o.ID, &o.OrgID, &o.ListenerID, &o.ListenerName, &o.ArtistID, &o.ArtistName, &o.FileID, &o.Title,
		&o.Currency, &o.Price, &o.Fee, &o.Total, &o.FeeRule, &o.AccountID, &o.Provider, &o.Live, &o.ProviderRef, &o.PaymentRef,
		&o.Status, &o.Problem, &o.CreatedAt, &o.PaidAt, &o.RefundedAt)
	return &o, mapErr(err)
}

func collectOrders(rows pgx.Rows, err error) ([]Order, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Order, error) {
		o, err := scanOrder(r)
		return *o, err
	})
}

// ErrOwned is returned when a listener already owns a track.
var ErrOwned = errors.New("already bought")

// CreateOrder records a new order. Names are copied from the accounts.
func (s *Store) CreateOrder(ctx context.Context, o Order) (*Order, error) {
	var owned bool
	if err := s.db.Write.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM library WHERE listener_id=$1 AND file_id=$2)", o.ListenerID, o.FileID).Scan(&owned); err != nil {
		return nil, err
	}
	if owned {
		return nil, ErrOwned
	}
	return scanOrder(s.db.Write.QueryRow(ctx, `INSERT INTO orders (org_id, listener_id, listener_name, artist_id, artist_name, file_id,
		title, currency, price, fee, total, fee_rule, account_id, provider, live)
		VALUES ($1, $2, (SELECT coalesce(nullif(name, ''), email) FROM users WHERE id=$2), $3,
			(SELECT coalesce(nullif(name, ''), email) FROM users WHERE id=$3), $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING `+orderCols, o.OrgID, o.ListenerID, o.ArtistID, o.FileID, o.Title, o.Currency, o.Price, o.Fee, o.Total,
		o.FeeRule, o.AccountID, o.Provider, o.Live))
}

// OrderStarted records the provider's checkout id: the listener is paying.
func (s *Store) OrderStarted(ctx context.Context, id, ref string) error {
	return one(s.db.Write.Exec(ctx, "UPDATE orders SET status='pending', provider_ref=$2 WHERE id=$1 AND status='starting'", id, ref))
}

// OrderFailed ends an order that was not paid.
func (s *Store) OrderFailed(ctx context.Context, id, problem string) error {
	_, err := s.db.Write.Exec(ctx, "UPDATE orders SET status='failed', problem=$2 WHERE id=$1 AND status IN ('starting', 'pending')", id, problem)
	return err
}

// OrderAttention flags a pending order that a person must look at: the
// provider reported a payment that does not match, or a second payment
// for a track the listener already has. paymentRef, if known, lets an
// admin refund it.
func (s *Store) OrderAttention(ctx context.Context, id, problem, paymentRef string) error {
	_, err := s.db.Write.Exec(ctx, "UPDATE orders SET status='attention', problem=$2, payment_ref=coalesce($3, payment_ref) WHERE id=$1 AND status='pending'",
		id, problem, nullable(paymentRef))
	return err
}

// OrderChecked notes that the provider was asked about an order.
func (s *Store) OrderChecked(ctx context.Context, id string) error {
	_, err := s.db.Write.Exec(ctx, "UPDATE orders SET checked_at=now() WHERE id=$1", id)
	return err
}

// OrderByID reads an order.
func (s *Store) OrderByID(ctx context.Context, id string) (*Order, error) {
	return scanOrder(s.db.Write.QueryRow(ctx, "SELECT "+orderCols+" FROM orders WHERE id=$1", id))
}

// OrderByRef finds an order by its account and the provider's checkout id.
func (s *Store) OrderByRef(ctx context.Context, accountID, ref string) (*Order, error) {
	return scanOrder(s.db.Write.QueryRow(ctx, "SELECT "+orderCols+" FROM orders WHERE account_id=$1 AND provider_ref=$2", accountID, ref))
}

// OrderFilter picks orders to list; empty fields match everything.
type OrderFilter struct {
	OrgID, ListenerID, ArtistID, Status string
}

// Orders lists orders, newest first.
func (s *Store) Orders(ctx context.Context, f OrderFilter, limit int) ([]Order, error) {
	return collectOrders(s.db.Read.Query(ctx, "SELECT "+orderCols+` FROM orders
		WHERE ($1 = '' OR org_id::text=$1) AND ($2 = '' OR listener_id::text=$2) AND ($3 = '' OR artist_id::text=$3)
		AND ($4 = '' OR status=$4) AND status <> 'starting' ORDER BY created_at DESC LIMIT $5`,
		f.OrgID, f.ListenerID, f.ArtistID, f.Status, limit))
}

// OrdersToCheck lists pending orders to ask the provider about: made in
// the last two days and not asked in the last two minutes.
func (s *Store) OrdersToCheck(ctx context.Context, limit int) ([]Order, error) {
	return collectOrders(s.db.Write.Query(ctx, "SELECT "+orderCols+` FROM orders WHERE status='pending'
		AND created_at > now() - interval '2 days' AND (checked_at IS NULL OR checked_at < now() - interval '2 minutes')
		ORDER BY created_at LIMIT $1`, limit))
}

// ExpireOrders ends checkouts left unpaid for two days, and ones that never opened.
func (s *Store) ExpireOrders(ctx context.Context) error {
	_, err := s.db.Write.Exec(ctx, `UPDATE orders SET status='failed', problem='The checkout expired.'
		WHERE (status='pending' AND created_at < now() - interval '2 days') OR (status='starting' AND created_at < now() - interval '1 hour')`)
	return err
}

// orderPostings are a sale's two entries: the sale and its split.
func orderPostings(o *Order) []Posting {
	memo := o.Title + " bought by " + o.ListenerName
	return []Posting{
		{OrgID: o.OrgID, Currency: o.Currency, Live: o.Live, OrderID: o.ID, Entry: ledger.Sale(o.ArtistID, o.Price, o.Fee, memo)},
		{OrgID: o.OrgID, Currency: o.Currency, Live: o.Live, OrderID: o.ID, Entry: ledger.Collected(o.ArtistID, o.Price, o.Fee, memo)},
	}
}

// MarkPaid records a confirmed payment, all at once: the order is paid, the
// sale is in the books, and the track is in the listener's library. It
// reports false if the order was not pending (already handled).
func (s *Store) MarkPaid(ctx context.Context, id, paymentRef string) (bool, error) {
	done := false
	err := pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		o, err := scanOrder(tx.QueryRow(ctx, `UPDATE orders SET status='paid', payment_ref=$2, paid_at=now(), problem=''
			WHERE id=$1 AND status='pending' RETURNING `+orderCols, id, paymentRef))
		if errors.Is(err, ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		if o.ArtistID == "" || o.ListenerID == "" {
			return errors.New("order has no artist or listener")
		}
		for _, p := range orderPostings(o) {
			if err := post(ctx, tx, p); err != nil {
				return err
			}
		}
		if o.FileID != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO library (listener_id, file_id, org_id, order_id) VALUES ($1,$2,$3,$4)
				ON CONFLICT (listener_id, file_id) DO NOTHING`, o.ListenerID, o.FileID, o.OrgID, o.ID); err != nil {
				return err
			}
		}
		done = true
		return nil
	})
	return done, err
}

// BeginRefund moves a paid order (or one needing attention, that was
// paid) to refunding, so only one refund runs at a time.
func (s *Store) BeginRefund(ctx context.Context, id, from string) (*Order, error) {
	return scanOrder(s.db.Write.QueryRow(ctx, `UPDATE orders SET status='refunding'
		WHERE id=$1 AND status=$2 AND status IN ('paid', 'attention') AND payment_ref IS NOT NULL RETURNING `+orderCols, id, from))
}

// CancelRefund puts an order back as it was when the provider refused.
func (s *Store) CancelRefund(ctx context.Context, id, back string) error {
	_, err := s.db.Write.Exec(ctx, "UPDATE orders SET status=$2 WHERE id=$1 AND status='refunding'", id, back)
	return err
}

// FinishRefund records a refund, all at once: every entry of the sale is
// reversed, and the track leaves the listener's library.
func (s *Store) FinishRefund(ctx context.Context, id, by string) error {
	return pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error {
		o, err := scanOrder(tx.QueryRow(ctx, `UPDATE orders SET status='refunded', refunded_at=now(), refunded_by=$2
			WHERE id=$1 AND status='refunding' RETURNING `+orderCols, id, nullable(by)))
		if err != nil {
			return err
		}
		es, err := entries(ctx, tx, `e.order_id=$1 AND e.reverses IS NULL
			AND NOT EXISTS (SELECT 1 FROM journal_entries r WHERE r.reverses=e.id) ORDER BY e.seq DESC`, id)
		if err != nil {
			return err
		}
		for _, e := range es {
			if err := post(ctx, tx, Posting{OrgID: o.OrgID, Currency: e.Currency, Live: e.Live, OrderID: o.ID, Reverses: e.ID,
				PostedBy: by, Entry: ledger.Reverse(asEntry(e), "Refund: "+e.Memo)}); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "DELETE FROM library WHERE order_id=$1", id)
		return err
	})
}

// LibraryItem is a track a listener bought.
type LibraryItem struct {
	FileID     string    `json:"file_id"`
	OrderID    string    `json:"order_id"`
	Title      string    `json:"title"`
	ArtistName string    `json:"artist_name"`
	KeyState   string    `json:"key_state"`
	Live       bool      `json:"live"`
	GrantedAt  time.Time `json:"granted_at"`
}

// Library lists what a listener has bought, newest first.
func (s *Store) Library(ctx context.Context, listenerID string) ([]LibraryItem, error) {
	rows, err := s.db.Write.Query(ctx, `SELECT l.file_id, l.order_id, o.title, o.artist_name, l.key_state, o.live, l.granted_at
		FROM library l JOIN orders o ON o.id=l.order_id WHERE l.listener_id=$1 ORDER BY l.granted_at DESC`, listenerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (LibraryItem, error) {
		var i LibraryItem
		return i, r.Scan(&i.FileID, &i.OrderID, &i.Title, &i.ArtistName, &i.KeyState, &i.Live, &i.GrantedAt)
	})
}

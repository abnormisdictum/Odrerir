package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/abnormisdictum/odrerir/internal/db"
	"github.com/abnormisdictum/odrerir/internal/ledger"
)

// testStore connects to an empty database named by ODRERIR_TEST_DATABASE_URL
// (as its owner) and applies the migrations; without it the test is skipped.
func testStore(t *testing.T) (*Store, *pgxpool.Pool) {
	url := os.Getenv("ODRERIR_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set ODRERIR_TEST_DATABASE_URL to an empty PostgreSQL database to run")
	}
	ctx := context.Background()
	p, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if err := db.Migrate(ctx, p, "test-app-password"); err != nil {
		t.Fatal(err)
	}
	return New(&db.DB{Write: p, Read: p}), p
}

func TestPurchaseBooksAndRefund(t *testing.T) {
	s, pool := testStore(t)
	ctx := context.Background()
	org, _, err := s.CreateOrgWithAdmin(ctx, "shop-"+NewID()[:8], "Shop", NewID()[:8]+"@example.org", "Admin")
	if err != nil {
		t.Fatal(err)
	}
	artist, err := s.CreateUser(ctx, org.ID, RoleUser, NewID()[:8]+"@example.org", "Artist")
	if err != nil {
		t.Fatal(err)
	}
	listener, err := s.CreateUser(ctx, org.ID, RoleUser, NewID()[:8]+"@example.org", "Listener")
	if err != nil {
		t.Fatal(err)
	}
	var fileID string
	if err := pool.QueryRow(ctx, "INSERT INTO files (org_id, owner_id, outcome) VALUES ($1,$2,'published') RETURNING id", org.ID, artist.ID).Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	acct := PaymentAccount{ID: NewID(), OrgID: org.ID, OwnerID: artist.ID, Provider: "test", Label: "Test", Public: map[string]string{}, Sealed: []byte{1}}
	if err := s.CreatePaymentAccount(ctx, acct); err != nil {
		t.Fatal(err)
	}
	if err := s.PutListing(ctx, Listing{FileID: fileID, ArtistID: listener.ID, Title: "x", Currency: "EUR", Price: 100, AccountID: acct.ID}, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("someone else listed the track: %v", err)
	}
	if err := s.PutListing(ctx, Listing{FileID: fileID, ArtistID: artist.ID, Title: "Song", Currency: "EUR", Price: 990, AccountID: acct.ID, OnSale: true}, []byte{9}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaleListing(ctx, org.ID, fileID); err != nil {
		t.Fatal(err)
	}

	rule, _ := json.Marshal(map[string]any{"mode": "percent", "basis_points": 1000})
	newOrder := func() *Order {
		o, err := s.CreateOrder(ctx, Order{OrgID: org.ID, ListenerID: listener.ID, ArtistID: artist.ID, FileID: fileID, Title: "Song",
			Currency: "EUR", Price: 990, Fee: 99, Total: 1089, FeeRule: rule, AccountID: acct.ID, Provider: "test"})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.OrderStarted(ctx, o.ID, o.ID); err != nil {
			t.Fatal(err)
		}
		return o
	}
	o1, o2 := newOrder(), newOrder()
	if done, err := s.MarkPaid(ctx, o1.ID, "pay1"); err != nil || !done {
		t.Fatalf("paid: %v %v", done, err)
	}
	if done, err := s.MarkPaid(ctx, o1.ID, "pay1"); err != nil || done {
		t.Fatalf("paid twice: %v %v", done, err)
	}
	// A second checkout for the same track: the database refuses a second sale.
	if _, err := s.MarkPaid(ctx, o2.ID, "pay2"); !errors.Is(err, ErrConflict) {
		t.Fatalf("second sale: %v", err)
	}
	if _, err := s.CreateOrder(ctx, Order{OrgID: org.ID, ListenerID: listener.ID, FileID: fileID}); !errors.Is(err, ErrOwned) {
		t.Fatalf("bought again: %v", err)
	}
	lib, _ := s.Library(ctx, listener.ID)
	if len(lib) != 1 || lib[0].KeyState != "waiting" {
		t.Fatalf("library %+v", lib)
	}

	bal := func() map[string]int64 {
		out := map[string]int64{}
		bs, err := s.Balances(ctx, org.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range bs {
			out[b.Code] += b.Debit - b.Credit
		}
		return out
	}
	if b := bal(); b[ledger.FeesDue] != 99 || b[ledger.FeeIncome] != -99 || b[ledger.SalesClearing] != 0 || b[ledger.ArtistShare] != 0 {
		t.Fatalf("after sale %v", b)
	}
	if g, _ := s.GrossSales(ctx, org.ID, false); g["EUR"] != 1089 {
		t.Fatalf("gross %v", g)
	}

	// The books cannot be edited, even by the owner role.
	if _, err := pool.Exec(ctx, "UPDATE journal_lines SET debit = debit + 1 WHERE debit > 0"); err == nil {
		t.Fatal("journal line changed")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM journal_entries"); err == nil {
		t.Fatal("journal entry deleted")
	}

	// Fee payment, then refund.
	if err := s.PostEntry(ctx, Posting{OrgID: org.ID, Currency: "EUR", Entry: ledger.FeePayment(artist.ID, 99, "paid")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BeginRefund(ctx, o1.ID, OrderPaid); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRefund(ctx, o1.ID, ""); err != nil {
		t.Fatal(err)
	}
	if b := bal(); b[ledger.FeesDue] != -99 || b[ledger.FeeIncome] != 0 || b[ledger.FeesReceived] != 99 {
		t.Fatalf("after refund %v", b)
	}
	if g, _ := s.GrossSales(ctx, org.ID, false); g["EUR"] != 0 {
		t.Fatalf("gross after refund %v", g)
	}
	if lib, _ := s.Library(ctx, listener.ID); len(lib) != 0 {
		t.Fatal("refunded track still in library")
	}

	check, err := s.VerifyChain(ctx, org.ID)
	if err != nil || !check.OK || check.Entries != 5 {
		t.Fatalf("chain %+v %v", check, err)
	}
	// Tampering (with the guard switched off, as only the database owner
	// could) is found.
	if _, err := pool.Exec(ctx, `ALTER TABLE journal_lines DISABLE TRIGGER USER;
		UPDATE journal_lines SET credit = credit - 1 WHERE credit = 99 AND entry_id IN (SELECT id FROM journal_entries WHERE org_id = '`+org.ID+`' AND seq = 1);
		UPDATE journal_lines SET debit = debit - 1 WHERE debit = 1089 AND entry_id IN (SELECT id FROM journal_entries WHERE org_id = '`+org.ID+`' AND seq = 1);
		ALTER TABLE journal_lines ENABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	check, err = s.VerifyChain(ctx, org.ID)
	if err != nil || check.OK || check.BadSeq != 1 {
		t.Fatalf("tampering not found: %+v %v", check, err)
	}
}

func TestUnbalancedEntryRefused(t *testing.T) {
	_, pool := testStore(t)
	ctx := context.Background()
	var org string
	if err := pool.QueryRow(ctx, "INSERT INTO organizations (slug, name) VALUES ($1, 'U') RETURNING id", "u-"+NewID()[:8]).Scan(&org); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	id := NewID()
	var acct string
	tx.QueryRow(ctx, "INSERT INTO ledger_accounts (org_id, code, currency, live) VALUES ($1, '4000', 'EUR', true) RETURNING id", org).Scan(&acct)
	tx.Exec(ctx, `INSERT INTO journal_entries (id, org_id, seq, kind, currency, live, posted_at, prev_hash, hash)
		VALUES ($1, $2, 1, 'sale', 'EUR', true, now(), '', $3)`, id, org, make([]byte, 32))
	tx.Exec(ctx, "INSERT INTO journal_lines (entry_id, line, account_id, credit) VALUES ($1, 1, $2, 5)", id, acct)
	if err := tx.Commit(ctx); err == nil {
		t.Fatal("unbalanced entry committed")
	}
}

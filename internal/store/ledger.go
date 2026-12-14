package store

import (
	"bytes"
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/abnormisdictum/odrerir/internal/ledger"
)

// Posting is an entry to post, with what it belongs to.
type Posting struct {
	OrgID    string
	Currency string
	Live     bool
	OrderID  string // "" if none
	Reverses string // "" if none
	PostedBy string // "" for the server itself
	Entry    ledger.Entry
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// post writes one entry inside tx: next number, hash chained to the
// previous entry, lines on accounts that are made when first used. The
// database checks again that it balances when tx commits.
func post(ctx context.Context, tx pgx.Tx, p Posting) error {
	if err := p.Entry.Check(); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO ledger_heads (org_id, seq, hash) VALUES ($1, 0, '') ON CONFLICT DO NOTHING", p.OrgID); err != nil {
		return err
	}
	var seq int64
	var prev []byte
	if err := tx.QueryRow(ctx, "SELECT seq, hash FROM ledger_heads WHERE org_id=$1 FOR UPDATE", p.OrgID).Scan(&seq, &prev); err != nil {
		return err
	}
	sealed := ledger.Sealed{
		ID: NewID(), OrgID: p.OrgID, Seq: seq + 1, Currency: p.Currency, Live: p.Live, OrderID: p.OrderID,
		Reverses: p.Reverses, PostedBy: p.PostedBy, PostedAt: time.Now().UTC().Truncate(time.Microsecond), Entry: p.Entry,
	}
	hash := ledger.Hash(prev, sealed)
	if _, err := tx.Exec(ctx, `INSERT INTO journal_entries (id, org_id, seq, kind, memo, currency, live, order_id, reverses, posted_by, posted_at, prev_hash, hash)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		sealed.ID, p.OrgID, sealed.Seq, p.Entry.Kind, p.Entry.Memo, p.Currency, p.Live, nullable(p.OrderID), nullable(p.Reverses),
		nullable(p.PostedBy), sealed.PostedAt, prev, hash); err != nil {
		return mapErr(err)
	}
	for i, l := range p.Entry.Lines {
		var acct string
		err := tx.QueryRow(ctx, `INSERT INTO ledger_accounts (org_id, code, party_id, party_name, currency, live)
			VALUES ($1, $2, $3, coalesce((SELECT coalesce(nullif(name, ''), email) FROM users WHERE id=$3), ''), $4, $5)
			ON CONFLICT (org_id, code, party_id, currency, live) DO UPDATE SET party_name=ledger_accounts.party_name
			RETURNING id`, p.OrgID, l.Code, nullable(l.Party), p.Currency, p.Live).Scan(&acct)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO journal_lines (entry_id, line, account_id, debit, credit) VALUES ($1,$2,$3,$4,$5)",
			sealed.ID, i+1, acct, l.Debit, l.Credit); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, "UPDATE ledger_heads SET seq=$2, hash=$3 WHERE org_id=$1", p.OrgID, sealed.Seq, hash)
	return err
}

// PostEntry posts one entry on its own (a fee payment, for example).
func (s *Store) PostEntry(ctx context.Context, p Posting) error {
	return pgx.BeginFunc(ctx, s.db.Write, func(tx pgx.Tx) error { return post(ctx, tx, p) })
}

// JournalLine is a posted line with its account.
type JournalLine struct {
	Code      string `json:"code"`
	PartyID   string `json:"party_id"`
	PartyName string `json:"party_name"`
	Debit     int64  `json:"debit"`
	Credit    int64  `json:"credit"`
}

// JournalEntry is a posted entry.
type JournalEntry struct {
	ID         string        `json:"id"`
	Seq        int64         `json:"seq"`
	Kind       string        `json:"kind"`
	Memo       string        `json:"memo"`
	Currency   string        `json:"currency"`
	Live       bool          `json:"live"`
	OrderID    string        `json:"order_id"`
	Reverses   string        `json:"reverses"`
	ReversedBy string        `json:"reversed_by"`
	PostedBy   string        `json:"posted_by"`
	PostedAt   time.Time     `json:"posted_at"`
	PrevHash   []byte        `json:"-"`
	Hash       []byte        `json:"hash"`
	Lines      []JournalLine `json:"lines"`
}

const entryCols = `e.id, e.seq, e.kind, e.memo, e.currency, e.live, coalesce(e.order_id::text, ''), coalesce(e.reverses::text, ''),
	coalesce((SELECT r.id::text FROM journal_entries r WHERE r.reverses=e.id), ''), coalesce(e.posted_by::text, ''),
	e.posted_at, e.prev_hash, e.hash`

// entries reads entries and their lines.
func entries(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, where string, args ...any) ([]JournalEntry, error) {
	rows, err := q.Query(ctx, "SELECT "+entryCols+" FROM journal_entries e WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (JournalEntry, error) {
		var e JournalEntry
		err := r.Scan(&e.ID, &e.Seq, &e.Kind, &e.Memo, &e.Currency, &e.Live, &e.OrderID, &e.Reverses, &e.ReversedBy,
			&e.PostedBy, &e.PostedAt, &e.PrevHash, &e.Hash)
		e.Lines = []JournalLine{}
		return e, err
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	ids := make([]string, len(out))
	at := map[string]int{}
	for i, e := range out {
		ids[i] = e.ID
		at[e.ID] = i
	}
	rows, err = q.Query(ctx, `SELECT l.entry_id::text, a.code, coalesce(a.party_id::text, ''), a.party_name, l.debit, l.credit
		FROM journal_lines l JOIN ledger_accounts a ON a.id=l.account_id WHERE l.entry_id = ANY($1::uuid[]) ORDER BY l.entry_id, l.line`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var l JournalLine
		if err := rows.Scan(&id, &l.Code, &l.PartyID, &l.PartyName, &l.Debit, &l.Credit); err != nil {
			return nil, err
		}
		out[at[id]].Lines = append(out[at[id]].Lines, l)
	}
	return out, rows.Err()
}

// Journal lists an organization's entries, newest first: test or live
// books, entries numbered below before (0 for the newest).
func (s *Store) Journal(ctx context.Context, orgID string, live bool, before int64, limit int) ([]JournalEntry, error) {
	if before <= 0 {
		before = 1 << 62
	}
	return entries(ctx, s.db.Read, "e.org_id=$1 AND e.live=$2 AND e.seq < $3 ORDER BY e.seq DESC LIMIT $4", orgID, live, before, limit)
}

// Balance is an account's totals.
type Balance struct {
	Code      string `json:"code"`
	PartyID   string `json:"party_id"`
	PartyName string `json:"party_name"`
	Currency  string `json:"currency"`
	Debit     int64  `json:"debit"`
	Credit    int64  `json:"credit"`
}

// Balances totals every account of an organization's live or test books
// (a trial balance).
func (s *Store) Balances(ctx context.Context, orgID string, live bool) ([]Balance, error) {
	rows, err := s.db.Read.Query(ctx, `SELECT a.code, coalesce(a.party_id::text, ''), a.party_name, a.currency,
		coalesce(sum(l.debit), 0)::bigint, coalesce(sum(l.credit), 0)::bigint
		FROM ledger_accounts a LEFT JOIN journal_lines l ON l.account_id=a.id
		WHERE a.org_id=$1 AND a.live=$2 GROUP BY a.id ORDER BY a.currency, a.code, a.party_name`, orgID, live)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Balance, error) {
		var b Balance
		return b, r.Scan(&b.Code, &b.PartyID, &b.PartyName, &b.Currency, &b.Debit, &b.Credit)
	})
}

// ChainCheck is the result of checking an organization's hash chain.
type ChainCheck struct {
	Entries int64  `json:"entries"`
	OK      bool   `json:"ok"`
	BadSeq  int64  `json:"bad_seq,omitempty"` // the first entry that does not match
	Problem string `json:"problem,omitempty"`
}

// VerifyChain recomputes every entry's hash, oldest first, and checks the
// numbering and the stored head.
func (s *Store) VerifyChain(ctx context.Context, orgID string) (ChainCheck, error) {
	var out ChainCheck
	prev := []byte{}
	for from := int64(0); ; {
		batch, err := entries(ctx, s.db.Write, "e.org_id=$1 AND e.seq > $2 ORDER BY e.seq LIMIT 1000", orgID, from)
		if err != nil {
			return out, err
		}
		for _, e := range batch {
			sealed := ledger.Sealed{ID: e.ID, OrgID: orgID, Seq: e.Seq, Currency: e.Currency, Live: e.Live, OrderID: e.OrderID,
				Reverses: e.Reverses, PostedBy: e.PostedBy, PostedAt: e.PostedAt, Entry: ledger.Entry{Kind: e.Kind, Memo: e.Memo}}
			for _, l := range e.Lines {
				sealed.Lines = append(sealed.Lines, ledger.Line{Code: l.Code, Party: l.PartyID, Debit: l.Debit, Credit: l.Credit})
			}
			switch {
			case e.Seq != out.Entries+1:
				out.Problem = "An entry is missing before this one."
			case !bytes.Equal(e.PrevHash, prev):
				out.Problem = "This entry does not follow on from the one before."
			case !bytes.Equal(e.Hash, ledger.Hash(prev, sealed)):
				out.Problem = "This entry was changed after it was posted."
			case sealed.Check() != nil:
				out.Problem = "This entry does not balance."
			}
			if out.Problem != "" {
				out.BadSeq = e.Seq
				return out, nil
			}
			prev = e.Hash
			out.Entries++
			from = e.Seq
		}
		if len(batch) < 1000 {
			break
		}
	}
	var seq int64
	var head []byte
	err := s.db.Write.QueryRow(ctx, "SELECT seq, hash FROM ledger_heads WHERE org_id=$1", orgID).Scan(&seq, &head)
	if err != nil && err != pgx.ErrNoRows {
		return out, err
	}
	if seq != out.Entries || (seq > 0 && !bytes.Equal(head, prev)) {
		out.Problem, out.BadSeq = "The latest entries are missing.", out.Entries+1
		return out, nil
	}
	out.OK = true
	return out, nil
}

// EntryInOrg reads one entry of an organization.
func (s *Store) EntryInOrg(ctx context.Context, orgID, id string) (*JournalEntry, error) {
	es, err := entries(ctx, s.db.Write, "e.org_id=$1 AND e.id=$2", orgID, id)
	if err != nil {
		return nil, mapErr(err)
	}
	if len(es) == 0 {
		return nil, ErrNotFound
	}
	return &es[0], nil
}

// asEntry turns a posted entry back into the lines it was made of.
func asEntry(e JournalEntry) ledger.Entry {
	out := ledger.Entry{Kind: e.Kind, Memo: e.Memo}
	for _, l := range e.Lines {
		out.Lines = append(out.Lines, ledger.Line{Code: l.Code, Party: l.PartyID, Debit: l.Debit, Credit: l.Credit})
	}
	return out
}

// ReverseEntry posts the entry that undoes another. An entry is reversed
// at most once (the database refuses a second).
func (s *Store) ReverseEntry(ctx context.Context, orgID string, e JournalEntry, by, memo string) error {
	return s.PostEntry(ctx, Posting{OrgID: orgID, Currency: e.Currency, Live: e.Live, OrderID: e.OrderID, Reverses: e.ID,
		PostedBy: by, Entry: ledger.Reverse(asEntry(e), memo)})
}

// GrossSales totals what listeners paid, per currency, less refunds: the
// sale entries' debits to account 1000, less the reversals of them.
func (s *Store) GrossSales(ctx context.Context, orgID string, live bool) (map[string]int64, error) {
	rows, err := s.db.Read.Query(ctx, `SELECT e.currency, coalesce(sum(CASE WHEN e.kind='sale' THEN l.debit ELSE -l.credit END), 0)::bigint
		FROM journal_lines l JOIN journal_entries e ON e.id=l.entry_id JOIN ledger_accounts a ON a.id=l.account_id
		WHERE e.org_id=$1 AND e.live=$2 AND a.code='1000' AND (e.kind='sale'
			OR (e.kind='reversal' AND EXISTS (SELECT 1 FROM journal_entries s WHERE s.id=e.reverses AND s.kind='sale')))
		GROUP BY e.currency`, orgID, live)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var cur string
		var n int64
		if err := rows.Scan(&cur, &n); err != nil {
			return nil, err
		}
		out[cur] = n
	}
	return out, rows.Err()
}

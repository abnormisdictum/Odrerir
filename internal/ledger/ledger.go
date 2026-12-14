// Package ledger builds double-entry bookkeeping entries for the store and
// seals them into a hash chain.
//
// Every entry balances: its debits equal its credits, in one currency.
// Entries are never changed or deleted; a mistake or a refund is undone by
// a new entry that reverses the old one. Each entry's hash covers the
// previous entry's hash, so changing or removing any past entry breaks
// the chain from that point on.
//
// The organization acts as an agent for its artists (IFRS 15, and US GAAP
// ASC 606, "principal versus agent"): the listener buys the track from
// the artist, so only the platform fee is the organization's income. The
// gross sale still passes through two clearing accounts, so the books show
// what each listener paid and how it split.
package ledger

import (
	"crypto/sha3"
	"encoding/binary"
	"errors"
	"strconv"
	"time"
)

// Account codes.
const (
	SalesClearing = "1000" // what listeners paid, held in the artist's own payment account
	FeesDue       = "1100" // platform fees an artist owes the organization
	FeesReceived  = "1200" // platform fees the organization has received
	ArtistShare   = "2000" // the artist's share of a sale
	FeeIncome     = "4000" // the organization's income from platform fees
)

// Account types.
const (
	Asset     = "asset"
	Liability = "liability"
	Revenue   = "revenue"
)

// Account describes one account of the chart.
type Account struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	PerArtist   bool   `json:"per_artist"`
	Description string `json:"description"`
}

// Chart is the chart of accounts, in code order.
var Chart = []Account{
	{SalesClearing, "Sales collected by artists", Asset, true, "What listeners paid, held in the artist's own payment account. Clears to zero once the sale is split."},
	{FeesDue, "Platform fees due from artists", Asset, true, "Platform fees an artist collected for the organization and has not paid over yet."},
	{FeesReceived, "Platform fees received", Asset, false, "Platform fees the artists have paid to the organization."},
	{ArtistShare, "Artists' share of sales", Liability, true, "The artist's part of each sale. Clears to zero, since the artist already holds the money."},
	{FeeIncome, "Platform fee income", Revenue, false, "The organization's income: the platform fee on each sale, less refunds."},
}

// AccountByCode finds an account of the chart.
func AccountByCode(code string) (Account, bool) {
	for _, a := range Chart {
		if a.Code == code {
			return a, true
		}
	}
	return Account{}, false
}

// Entry kinds.
const (
	KindSale       = "sale"        // a listener paid
	KindCollected  = "collected"   // the artist keeps the payment and owes the fee
	KindFeePayment = "fee_payment" // an artist paid platform fees over
	KindReversal   = "reversal"    // undoes an earlier entry (refunds, corrections)
)

// Line is one side of an entry: a debit or a credit to one account. Party
// is the artist for per-artist accounts, otherwise "".
type Line struct {
	Code   string `json:"code"`
	Party  string `json:"party,omitempty"`
	Debit  int64  `json:"debit"`
	Credit int64  `json:"credit"`
}

// Entry is a balanced set of lines.
type Entry struct {
	Kind  string `json:"kind"`
	Memo  string `json:"memo"`
	Lines []Line `json:"lines"`
}

func debit(code, party string, n int64) Line  { return Line{Code: code, Party: party, Debit: n} }
func credit(code, party string, n int64) Line { return Line{Code: code, Party: party, Credit: n} }

// Sale records a listener paying price+fee for an artist's track.
func Sale(artist string, price, fee int64, memo string) Entry {
	lines := []Line{debit(SalesClearing, artist, price+fee), credit(ArtistShare, artist, price)}
	if fee > 0 {
		lines = append(lines, credit(FeeIncome, "", fee))
	}
	return Entry{Kind: KindSale, Memo: memo, Lines: lines}
}

// Collected records that the artist's payment account holds the whole
// payment: the artist's share is settled, and the fee becomes a debt the
// artist owes the organization.
func Collected(artist string, price, fee int64, memo string) Entry {
	lines := []Line{debit(ArtistShare, artist, price)}
	if fee > 0 {
		lines = append(lines, debit(FeesDue, artist, fee))
	}
	lines = append(lines, credit(SalesClearing, artist, price+fee))
	return Entry{Kind: KindCollected, Memo: memo, Lines: lines}
}

// FeePayment records an artist paying platform fees to the organization.
func FeePayment(artist string, amount int64, memo string) Entry {
	return Entry{Kind: KindFeePayment, Memo: memo, Lines: []Line{debit(FeesReceived, "", amount), credit(FeesDue, artist, amount)}}
}

// Reverse returns the entry that undoes e: every debit becomes a credit.
func Reverse(e Entry, memo string) Entry {
	out := Entry{Kind: KindReversal, Memo: memo}
	for _, l := range e.Lines {
		out.Lines = append(out.Lines, Line{Code: l.Code, Party: l.Party, Debit: l.Credit, Credit: l.Debit})
	}
	return out
}

// Check makes sure an entry is well formed and balances.
func (e Entry) Check() error {
	if len(e.Lines) < 2 {
		return errors.New("ledger: an entry needs at least two lines")
	}
	var dr, cr int64
	for _, l := range e.Lines {
		a, ok := AccountByCode(l.Code)
		if !ok {
			return errors.New("ledger: unknown account " + l.Code)
		}
		if a.PerArtist != (l.Party != "") {
			return errors.New("ledger: account " + l.Code + " party mismatch")
		}
		if l.Debit < 0 || l.Credit < 0 || (l.Debit == 0) == (l.Credit == 0) {
			return errors.New("ledger: each line is either a debit or a credit, more than zero")
		}
		dr += l.Debit
		cr += l.Credit
	}
	if dr != cr {
		return errors.New("ledger: debits " + strconv.FormatInt(dr, 10) + " and credits " + strconv.FormatInt(cr, 10) + " differ")
	}
	return nil
}

// Sealed is a posted entry with everything its hash covers.
type Sealed struct {
	ID       string
	OrgID    string
	Seq      int64
	Currency string
	Live     bool
	OrderID  string
	Reverses string
	PostedBy string
	PostedAt time.Time
	Entry
}

// Hash is SHA3-256 over the previous entry's hash and this entry. Every
// field is length-prefixed, so no two different entries encode the same.
func Hash(prev []byte, s Sealed) []byte {
	h := sha3.New256()
	put := func(b []byte) {
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(b))))
		h.Write(b)
	}
	str := func(v string) { put([]byte(v)) }
	num := func(v int64) { put(binary.BigEndian.AppendUint64(nil, uint64(v))) }
	str("odrerir-ledger-v1")
	put(prev)
	str(s.ID)
	str(s.OrgID)
	num(s.Seq)
	str(s.Currency)
	str(strconv.FormatBool(s.Live))
	str(s.OrderID)
	str(s.Reverses)
	str(s.PostedBy)
	str(s.PostedAt.UTC().Format(time.RFC3339Nano))
	str(s.Kind)
	str(s.Memo)
	num(int64(len(s.Lines)))
	for _, l := range s.Lines {
		str(l.Code)
		str(l.Party)
		num(l.Debit)
		num(l.Credit)
	}
	return h.Sum(nil)
}

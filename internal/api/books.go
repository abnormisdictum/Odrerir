package api

import (
	"bytes"
	"encoding/csv"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/abnormisdictum/odrerir/internal/ledger"
	"github.com/abnormisdictum/odrerir/internal/money"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// The books: a double-entry ledger per organization, kept apart for live
// and test payments. Nothing here changes a posted entry; fee payments are
// added, and a mistaken one is undone by a reversing entry.

// liveBooks reads ?test=1 (the test books) or the live books.
func liveBooks(r *http.Request) bool { return r.URL.Query().Get("test") != "1" }

// feeDue is what one artist owes the organization in platform fees.
type feeDue struct {
	ArtistID   string `json:"artist_id"`
	ArtistName string `json:"artist_name"`
	Currency   string `json:"currency"`
	Amount     int64  `json:"amount"` // below zero: the organization owes the artist (a refund after payment)
}

// bookTotal sums one currency's books.
type bookTotal struct {
	Currency string `json:"currency"`
	Debit    int64  `json:"debit"`  // equals Credit when the books balance
	Credit   int64  `json:"credit"` //
	Sales    int64  `json:"sales"`  // what listeners paid, less refunds
	Income   int64  `json:"income"` // platform fee income, less refunds
}

// books is the trial balance, totals per currency, and fees due per artist.
func (a *API) books(w http.ResponseWriter, r *http.Request, c *store.Context) {
	org, live := r.PathValue("org"), liveBooks(r)
	bal, err := a.store.Balances(r.Context(), org, live)
	if err != nil {
		internal(w, r, err)
		return
	}
	sales, err := a.store.GrossSales(r.Context(), org, live)
	if err != nil {
		internal(w, r, err)
		return
	}
	totals := []*bookTotal{}
	byCur := map[string]*bookTotal{}
	due := []feeDue{}
	for _, b := range bal {
		t := byCur[b.Currency]
		if t == nil {
			t = &bookTotal{Currency: b.Currency, Sales: sales[b.Currency]}
			byCur[b.Currency] = t
			totals = append(totals, t)
		}
		t.Debit += b.Debit
		t.Credit += b.Credit
		switch b.Code {
		case ledger.FeeIncome:
			t.Income += b.Credit - b.Debit
		case ledger.FeesDue:
			if n := b.Debit - b.Credit; n != 0 {
				due = append(due, feeDue{ArtistID: b.PartyID, ArtistName: b.PartyName, Currency: b.Currency, Amount: n})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"chart": ledger.Chart, "balances": bal, "totals": totals, "fees_due": due})
}

func (a *API) journal(w http.ResponseWriter, r *http.Request, c *store.Context) {
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	list, err := a.store.Journal(r.Context(), r.PathValue("org"), liveBooks(r), before, 100)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// csvCell keeps a spreadsheet from running text as a formula
// (CSV injection): text starting with = + - @ or a tab gets a quote mark.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// exportJournal returns the whole journal as CSV, one row per line, oldest
// first, for an accountant's software. Amounts are plain decimals in the
// entry's currency.
func (a *API) exportJournal(w http.ResponseWriter, r *http.Request, c *store.Context) {
	org, live := r.PathValue("org"), liveBooks(r)
	var all []store.JournalEntry
	for before := int64(0); len(all) < 200_000; {
		page, err := a.store.Journal(r.Context(), org, live, before, 1000)
		if err != nil {
			internal(w, r, err)
			return
		}
		all = append(all, page...)
		if len(page) < 1000 {
			break
		}
		before = page[len(page)-1].Seq
	}
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	cw.Write([]string{"entry", "posted_at", "kind", "memo", "order", "reverses_entry", "account", "account_name", "artist", "currency", "debit", "credit"})
	for i := len(all) - 1; i >= 0; i-- {
		e := all[i]
		for _, l := range e.Lines {
			acct, _ := ledger.AccountByCode(l.Code)
			amount := func(n int64) string {
				if n == 0 {
					return ""
				}
				return money.Format(n, e.Currency)
			}
			cw.Write([]string{strconv.FormatInt(e.Seq, 10), e.PostedAt.UTC().Format(time.RFC3339), e.Kind, csvCell(e.Memo), e.OrderID,
				e.Reverses, l.Code, acct.Name, csvCell(l.PartyName), e.Currency, amount(l.Debit), amount(l.Credit)})
		}
	}
	cw.Flush()
	name := "journal"
	if !live {
		name += "-test"
	}
	a.audit(r, &org, &c.User.ID, "books.exported", name)
	writeJSON(w, http.StatusOK, map[string]string{"name": name + "-" + time.Now().UTC().Format("2006-01-02") + ".csv", "csv": buf.String()})
}

// recordFeePayment books platform fees an artist paid to the organization.
func (a *API) recordFeePayment(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		ArtistID string `json:"artist_id"`
		Currency string `json:"currency"`
		Amount   string `json:"amount"`
		Memo     string `json:"memo"`
		Test     bool   `json:"test"`
	}
	if !decode(w, r, &in) {
		return
	}
	org := r.PathValue("org")
	if !money.Valid(in.Currency) {
		fail(w, http.StatusBadRequest, "Choose a currency.")
		return
	}
	n, err := money.Parse(in.Amount, in.Currency)
	if err != nil || n == 0 {
		fail(w, http.StatusBadRequest, "Enter the amount received, such as 12.50.")
		return
	}
	if !validText(in.Memo, 300) {
		fail(w, http.StatusBadRequest, "Keep the note under 300 characters, on one line.")
		return
	}
	if _, err := a.store.UserInOrg(r.Context(), org, in.ArtistID); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusBadRequest, "Choose an artist of this organization.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	memo := "Platform fees received"
	if in.Memo != "" {
		memo += ": " + in.Memo
	}
	err = a.store.PostEntry(r.Context(), store.Posting{OrgID: org, Currency: in.Currency, Live: !in.Test, PostedBy: c.User.ID,
		Entry: ledger.FeePayment(in.ArtistID, n, memo)})
	if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &org, &c.User.ID, "books.fee_payment", in.ArtistID+" "+money.Format(n, in.Currency)+" "+in.Currency)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// reverseEntry undoes a fee payment that was recorded by mistake. Sales
// are undone by refunding them, so the money really goes back.
func (a *API) reverseEntry(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Memo string `json:"memo"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !validText(in.Memo, 300) {
		fail(w, http.StatusBadRequest, "Keep the note under 300 characters, on one line.")
		return
	}
	org := r.PathValue("org")
	e, err := a.store.EntryInOrg(r.Context(), org, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	if e.Kind != ledger.KindFeePayment {
		fail(w, http.StatusBadRequest, "Only recorded fee payments can be reversed here. Refund a sale to reverse it.")
		return
	}
	memo := "Reversal of entry " + strconv.FormatInt(e.Seq, 10)
	if in.Memo != "" {
		memo += ": " + in.Memo
	}
	if err := a.store.ReverseEntry(r.Context(), org, *e, c.User.ID, memo); errors.Is(err, store.ErrConflict) {
		fail(w, http.StatusConflict, "This entry was already reversed.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &org, &c.User.ID, "books.reversal", e.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// verifyBooks recomputes the hash chain, to show nothing was changed.
func (a *API) verifyBooks(w http.ResponseWriter, r *http.Request, c *store.Context) {
	org := r.PathValue("org")
	res, err := a.store.VerifyChain(r.Context(), org)
	if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &org, &c.User.ID, "books.verified", strconv.FormatBool(res.OK))
	writeJSON(w, http.StatusOK, res)
}

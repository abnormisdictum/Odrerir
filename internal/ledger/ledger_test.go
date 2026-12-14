package ledger

import (
	"bytes"
	"testing"
	"time"
)

// balances adds up each account's debits minus credits.
func balances(es ...Entry) map[string]int64 {
	out := map[string]int64{}
	for _, e := range es {
		for _, l := range e.Lines {
			out[l.Code+"/"+l.Party] += l.Debit - l.Credit
		}
	}
	return out
}

func TestSaleAndCollected(t *testing.T) {
	sale, coll := Sale("a1", 1000, 50, ""), Collected("a1", 1000, 50, "")
	for _, e := range []Entry{sale, coll} {
		if err := e.Check(); err != nil {
			t.Fatal(err)
		}
	}
	b := balances(sale, coll)
	// The clearing accounts net to zero; the fee is due and earned.
	if b["1000/a1"] != 0 || b["2000/a1"] != 0 || b["1100/a1"] != 50 || b["4000/"] != -50 {
		t.Fatalf("%v", b)
	}
	// Paying the fee over clears what is due.
	pay := FeePayment("a1", 50, "")
	if err := pay.Check(); err != nil {
		t.Fatal(err)
	}
	b = balances(sale, coll, pay)
	if b["1100/a1"] != 0 || b["1200/"] != 50 {
		t.Fatalf("%v", b)
	}
}

func TestNoFee(t *testing.T) {
	for _, e := range []Entry{Sale("a", 700, 0, ""), Collected("a", 700, 0, "")} {
		if err := e.Check(); err != nil {
			t.Fatal(err)
		}
		if len(e.Lines) != 2 {
			t.Fatalf("zero lines kept: %+v", e)
		}
	}
}

func TestReverseUndoes(t *testing.T) {
	sale, coll := Sale("a", 999, 25, ""), Collected("a", 999, 25, "")
	r1, r2 := Reverse(sale, "refund"), Reverse(coll, "refund")
	if err := r1.Check(); err != nil || r1.Kind != KindReversal {
		t.Fatal(err)
	}
	for k, v := range balances(sale, coll, r1, r2) {
		if v != 0 {
			t.Errorf("%s = %d after refund", k, v)
		}
	}
}

func TestCheckRefuses(t *testing.T) {
	bad := []Entry{
		{Lines: []Line{{Code: FeeIncome, Credit: 5}}},
		{Lines: []Line{{Code: FeesReceived, Debit: 5}, {Code: FeeIncome, Credit: 4}}},
		{Lines: []Line{{Code: FeesReceived, Debit: 5}, {Code: "9999", Credit: 5}}},
		{Lines: []Line{{Code: FeesReceived, Debit: 5, Credit: 5}, {Code: FeeIncome, Credit: 0}}},
		{Lines: []Line{{Code: FeesReceived, Debit: -5}, {Code: FeeIncome, Credit: -5}}},
		{Lines: []Line{{Code: FeesDue, Debit: 5}, {Code: FeeIncome, Credit: 5}}}, // per-artist without party
		{Lines: []Line{{Code: FeesReceived, Party: "a", Debit: 5}, {Code: FeeIncome, Credit: 5}}},
	}
	for _, e := range bad {
		if e.Check() == nil {
			t.Errorf("accepted %+v", e)
		}
	}
}

func TestHashChain(t *testing.T) {
	at := time.Date(2026, 12, 14, 12, 0, 0, 123000, time.UTC)
	s := Sealed{ID: "e1", OrgID: "o", Seq: 1, Currency: "EUR", Live: true, PostedAt: at, Entry: Sale("a", 100, 5, "x")}
	h1 := Hash(nil, s)
	if !bytes.Equal(h1, Hash(nil, s)) || len(h1) != 32 {
		t.Fatal("not deterministic")
	}
	changed := s
	changed.Lines = append([]Line{}, s.Lines...)
	changed.Lines[0].Debit = 106
	if bytes.Equal(h1, Hash(nil, changed)) {
		t.Fatal("amount change not detected")
	}
	if bytes.Equal(h1, Hash([]byte{1}, s)) {
		t.Fatal("previous hash ignored")
	}
	if bytes.Equal(Hash(nil, Sealed{Entry: Entry{Kind: "ab", Memo: "c"}}), Hash(nil, Sealed{Entry: Entry{Kind: "a", Memo: "bc"}})) {
		t.Fatal("fields run together")
	}
}

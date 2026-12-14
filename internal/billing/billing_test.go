package billing

import "testing"

func TestFeeAmount(t *testing.T) {
	cases := []struct {
		fee   Fee
		price int64
		want  int64
	}{
		{Fee{Mode: FeeNone}, 999, 0},
		{Fee{Mode: FeePercent, BasisPoints: 250}, 1000, 25},
		{Fee{Mode: FeePercent, BasisPoints: 250}, 999, 25}, // 24.975 rounds up
		{Fee{Mode: FeePercent, BasisPoints: 250}, 980, 25}, // 24.5 rounds half up
		{Fee{Mode: FeePercent, BasisPoints: 250}, 979, 24}, // 24.475 rounds down
		{Fee{Mode: FeePercent, BasisPoints: 10000}, 1000, 1000},
		{Fee{Mode: FeeFlat, Flat: 30}, 1000, 30},
	}
	for _, c := range cases {
		if got := c.fee.Amount(c.price); got != c.want {
			t.Errorf("%+v on %d = %d, want %d", c.fee, c.price, got, c.want)
		}
	}
}

func TestValidate(t *testing.T) {
	known := func(p string) bool { return p == "stripe" }
	good := []Settings{
		Default(),
		{Currency: "EUR", Fee: Fee{Mode: FeePercent, BasisPoints: 500}},
		{Currency: "JPY", Fee: Fee{Mode: FeeFlat, Flat: 50}, Providers: []string{"stripe"}},
	}
	for _, s := range good {
		if err := s.Validate(known); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	bad := []Settings{
		{Currency: "eur", Fee: Fee{Mode: FeeNone}},
		{Currency: "EUR", Fee: Fee{Mode: FeePercent, BasisPoints: 0}},
		{Currency: "EUR", Fee: Fee{Mode: FeePercent, BasisPoints: 10001}},
		{Currency: "", Fee: Fee{Mode: FeeFlat, Flat: 10}},
		{Currency: "EUR", Fee: Fee{Mode: FeeFlat, Flat: -1}},
		{Currency: "EUR", Fee: Fee{Mode: FeeNone, Flat: 5}},
		{Currency: "EUR", Fee: Fee{Mode: "both"}},
		{Currency: "EUR", Fee: Fee{Mode: FeeNone}, Providers: []string{"bank"}},
	}
	for _, s := range bad {
		if err := s.Validate(known); err == nil {
			t.Errorf("%+v accepted", s)
		}
	}
}

func TestQuote(t *testing.T) {
	s := Settings{Currency: "EUR", Fee: Fee{Mode: FeePercent, BasisPoints: 1000}}
	q, err := s.Quote(990, "EUR")
	if err != nil || q.Price != 990 || q.Fee != 99 || q.Total != 1089 || q.Rule.BasisPoints != 1000 {
		t.Fatalf("%+v %v", q, err)
	}
	if _, err := s.Quote(990, "USD"); err != ErrOldCurrency {
		t.Error("other currency")
	}
	if _, err := Default().Quote(990, "EUR"); err != ErrClosed {
		t.Error("closed store")
	}
	if _, err := s.Quote(0, "EUR"); err != ErrInvalidPrice {
		t.Error("zero price")
	}
}

func TestParse(t *testing.T) {
	s, err := Parse([]byte(`{"currency":"GBP","fee":{"mode":"flat","flat":20}}`))
	if err != nil || s.Currency != "GBP" || s.Fee.Flat != 20 || s.Providers == nil {
		t.Fatalf("%+v %v", s, err)
	}
	if s, _ := Parse(nil); s.Fee.Mode != FeeNone {
		t.Error("default")
	}
}

// Package billing holds an organization's store settings (currency,
// platform fee, allowed payment providers) and works out what a listener
// pays: the artist's price plus the platform fee on top.
package billing

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/abnormisdictum/odrerir/internal/money"
)

// Fee modes.
const (
	FeeNone    = "none"
	FeePercent = "percent"
	FeeFlat    = "flat"
)

// MaxBasisPoints caps a percentage fee at 100% (10,000 basis points).
const MaxBasisPoints = 10_000

// Fee is the platform fee an organization adds to every purchase.
type Fee struct {
	Mode        string `json:"mode" yaml:"mode"`
	BasisPoints int64  `json:"basis_points,omitempty" yaml:"basis_points,omitempty"` // percent mode: 250 = 2.5%
	Flat        int64  `json:"flat,omitempty" yaml:"flat,omitempty"`                 // flat mode: minor units of the store currency
}

// Settings are an organization's store settings.
type Settings struct {
	// Currency is the ISO 4217 code every price is in; "" until an admin
	// chooses it, and the store stays closed until then.
	Currency string `json:"currency" yaml:"currency"`
	Fee      Fee    `json:"fee" yaml:"fee"`
	// Providers are the payment providers artists may use; empty means all.
	Providers []string `json:"providers" yaml:"providers,omitempty"`
	// TestPayments lets artists sell through providers' test modes, where
	// no real money moves. Off by default, since a test purchase still
	// adds the track to the listener's library.
	TestPayments bool `json:"test_payments" yaml:"test_payments,omitempty"`
}

// Default is a new organization's settings: no currency yet, no fee.
func Default() Settings { return Settings{Fee: Fee{Mode: FeeNone}, Providers: []string{}} }

// Parse reads saved settings; empty data means the defaults.
func Parse(data []byte) (Settings, error) {
	if len(data) == 0 {
		return Default(), nil
	}
	s := Default()
	if err := json.Unmarshal(data, &s); err != nil {
		return Default(), errors.New("The store settings are not valid.")
	}
	if s.Providers == nil {
		s.Providers = []string{}
	}
	return s, nil
}

// Validate checks the settings; knownProvider says whether a provider id exists.
func (s Settings) Validate(knownProvider func(string) bool) error {
	if s.Currency != "" && !money.Valid(s.Currency) {
		return errors.New("Choose a currency from the list.")
	}
	if err := s.Fee.validate(s.Currency); err != nil {
		return err
	}
	for _, p := range s.Providers {
		if !knownProvider(p) {
			return errors.New("Unknown payment provider.")
		}
	}
	return nil
}

func (f Fee) validate(currency string) error {
	switch f.Mode {
	case FeeNone:
		if f.BasisPoints != 0 || f.Flat != 0 {
			return errors.New("A store without a fee cannot have a fee amount.")
		}
	case FeePercent:
		if f.BasisPoints <= 0 || f.BasisPoints > MaxBasisPoints || f.Flat != 0 {
			return errors.New("A percentage fee is more than 0% and at most 100%.")
		}
	case FeeFlat:
		if currency == "" {
			return errors.New("Choose the store currency before setting a flat fee.")
		}
		if !money.ValidAmount(f.Flat) || f.BasisPoints != 0 {
			return errors.New("A flat fee is more than zero.")
		}
	default:
		return errors.New("The fee is none, a percentage or a flat amount.")
	}
	return nil
}

// Amount is the fee on a price, in the same minor units. A percentage is
// rounded half up to the nearest minor unit.
func (f Fee) Amount(price int64) int64 {
	switch f.Mode {
	case FeePercent:
		return (price*f.BasisPoints + MaxBasisPoints/2) / MaxBasisPoints
	case FeeFlat:
		return f.Flat
	}
	return 0
}

// AllowsProvider reports whether artists may use a payment provider.
func (s Settings) AllowsProvider(id string) bool {
	return len(s.Providers) == 0 || slices.Contains(s.Providers, id)
}

// Quote is what a listener pays for one track, and how it splits.
type Quote struct {
	Currency string `json:"currency"`
	Price    int64  `json:"price"` // the artist's share
	Fee      int64  `json:"fee"`   // the platform fee
	Total    int64  `json:"total"` // what the listener pays
	Rule     Fee    `json:"rule"`  // the fee rule in force, kept with the order
}

// Store errors the listener or artist can act on.
var (
	ErrClosed       = errors.New("The store is not open yet: an admin has to choose its currency.")
	ErrOldCurrency  = errors.New("This track's price is in another currency than the store's. The artist has to set its price again.")
	ErrInvalidPrice = errors.New("This track has no valid price.")
)

// Quote works out what a listener pays for a track priced in currency.
func (s Settings) Quote(price int64, currency string) (Quote, error) {
	if s.Currency == "" {
		return Quote{}, ErrClosed
	}
	if currency != s.Currency {
		return Quote{}, ErrOldCurrency
	}
	if !money.ValidAmount(price) {
		return Quote{}, ErrInvalidPrice
	}
	fee := s.Fee.Amount(price)
	return Quote{Currency: currency, Price: price, Fee: fee, Total: price + fee, Rule: s.Fee}, nil
}

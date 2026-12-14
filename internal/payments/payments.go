// Package payments is the interface every payment provider plug-in
// implements, and the registry of plug-ins.
//
// Odrerir never sees card or bank details: the listener pays on the
// provider's own checkout page. Odrerir never trusts what a notification
// or a returning browser says either. It asks the provider itself whether
// a payment went through (Confirm), over TLS, and checks the amount,
// currency and live or test mode against the order.
//
// Each artist connects their own account with a provider, so the money
// goes straight to them.
package payments

import (
	"context"
	"errors"
	"slices"
)

// Field is one setting an artist enters to connect their provider account.
type Field struct {
	ID     string   `json:"id"`
	Label  string   `json:"label"`
	Help   string   `json:"help"`
	Secret bool     `json:"secret"`           // never shown again once saved
	Choice []string `json:"choice,omitempty"` // allowed values, when it is a choice
}

// Credentials are the values of a provider's fields.
type Credentials map[string]string

// Checkout is a payment to start.
type Checkout struct {
	OrderID     string
	Description string
	Currency    string // ISO 4217
	Amount      int64  // minor units
	ReturnURL   string // where the listener comes back to, paid or not
	CancelURL   string
	NotifyURL   string // where the provider may send notifications
}

// Session is a started checkout.
type Session struct {
	Ref         string // the provider's id for it, passed to Confirm
	RedirectURL string // the provider's page where the listener pays
}

// Payment statuses.
const (
	Pending = "pending" // not paid yet, may still be
	Paid    = "paid"
	Failed  = "failed" // cancelled, expired or declined: will not be paid
)

// Payment is what the provider says about a checkout.
type Payment struct {
	Status   string
	Ref      string // the provider's id of the payment itself, used for refunds
	Currency string
	Amount   int64
	Live     bool // real money, not the provider's test mode
}

// Provider is one payment provider plug-in.
type Provider interface {
	ID() string
	Name() string
	Fields() []Field
	// Currencies lists the ISO 4217 codes it can take.
	Currencies() []string
	// Check validates credentials (format only; nothing is charged).
	Check(c Credentials) error
	// Live reports whether credentials take real money.
	Live(c Credentials) bool
	// Start opens a checkout on the provider's site.
	Start(ctx context.Context, c Credentials, co Checkout) (Session, error)
	// Confirm asks the provider about a checkout. It may complete it
	// (some providers need a capture after the listener approves). It is
	// safe to call any number of times.
	Confirm(ctx context.Context, c Credentials, sessionRef string) (Payment, error)
	// Refund gives the whole payment back. idem makes a repeat harmless.
	Refund(ctx context.Context, c Credentials, p Payment, idem string) error
	// NotificationRefs reads which checkouts a notification may be about.
	// The body is not trusted: the refs are only used to call Confirm.
	NotificationRefs(contentType string, body []byte) []string
}

// Info describes a provider for the interface.
type Info struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Fields     []Field  `json:"fields"`
	Currencies []string `json:"currencies"`
}

// Registry holds the provider plug-ins.
type Registry struct{ list []Provider }

// NewRegistry returns a registry of the given providers.
func NewRegistry(ps ...Provider) *Registry { return &Registry{list: ps} }

// Get finds a provider by id.
func (r *Registry) Get(id string) (Provider, bool) {
	for _, p := range r.list {
		if p.ID() == id {
			return p, true
		}
	}
	return nil, false
}

// Has reports whether a provider exists.
func (r *Registry) Has(id string) bool { _, ok := r.Get(id); return ok }

// List describes every provider.
func (r *Registry) List() []Info {
	out := []Info{}
	for _, p := range r.list {
		out = append(out, Info{ID: p.ID(), Name: p.Name(), Fields: p.Fields(), Currencies: p.Currencies()})
	}
	return out
}

// Supports reports whether a provider takes a currency.
func Supports(p Provider, currency string) bool { return slices.Contains(p.Currencies(), currency) }

// CheckFields makes sure every field is present, within size, and a
// listed choice where there is a list; unknown fields are refused.
func CheckFields(fields []Field, c Credentials) error {
	for k := range c {
		if !slices.ContainsFunc(fields, func(f Field) bool { return f.ID == k }) {
			return errors.New("Unknown setting " + k + ".")
		}
	}
	for _, f := range fields {
		v := c[f.ID]
		if v == "" || len(v) > 512 {
			return errors.New(f.Label + " is missing.")
		}
		if len(f.Choice) > 0 && !slices.Contains(f.Choice, v) {
			return errors.New(f.Label + " is not one of the choices.")
		}
	}
	return nil
}

// Public returns the credentials without the secret fields.
func Public(fields []Field, c Credentials) Credentials {
	out := Credentials{}
	for _, f := range fields {
		if !f.Secret {
			out[f.ID] = c[f.ID]
		}
	}
	return out
}

// ErrProvider is a provider answering with an error. Its text is safe to
// show: it never includes the provider's response.
var ErrProvider = errors.New("The payment provider refused the request.")

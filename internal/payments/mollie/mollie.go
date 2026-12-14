// Package mollie is the Mollie payment provider plug-in (Payments API).
// Mollie's notifications carry only a payment id, which is then looked up.
package mollie

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/abnormisdictum/odrerir/internal/money"
	"github.com/abnormisdictum/odrerir/internal/payments"
)

// Provider talks to the Mollie API.
type Provider struct {
	client payments.Doer
	base   string
}

// New returns the plug-in. base is "" for https://api.mollie.com.
func New(client payments.Doer, base string) *Provider {
	if base == "" {
		base = "https://api.mollie.com"
	}
	return &Provider{client: client, base: base}
}

func (p *Provider) ID() string   { return "mollie" }
func (p *Provider) Name() string { return "Mollie" }

func (p *Provider) Fields() []payments.Field {
	return []payments.Field{{ID: "api_key", Label: "API key", Secret: true,
		Help: "From the Mollie Dashboard, Developers, API keys. Keys starting with test_ take test payments only."}}
}

// Currencies are those Mollie takes whose decimals match ISO 4217.
func (p *Provider) Currencies() []string {
	return strings.Fields("AUD BRL CAD CHF CZK DKK EUR GBP HKD ILS MXN NOK NZD PHP PLN RON SEK SGD THB USD ZAR")
}

func (p *Provider) Check(c payments.Credentials) error {
	if err := payments.CheckFields(p.Fields(), c); err != nil {
		return err
	}
	k := c["api_key"]
	if (strings.HasPrefix(k, "live_") || strings.HasPrefix(k, "test_")) && safeRef(k) {
		return nil
	}
	return errors.New("A Mollie API key starts with live_ or test_.")
}

func (p *Provider) Live(c payments.Credentials) bool { return strings.HasPrefix(c["api_key"], "live_") }

func (p *Provider) header(c payments.Credentials, idem string) http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+c["api_key"])
	h.Set("Content-Type", "application/json")
	if idem != "" {
		h.Set("Idempotency-Key", idem)
	}
	return h
}

type amount struct {
	Currency string `json:"currency"`
	Value    string `json:"value"`
}

type payment struct {
	ID     string `json:"id"`
	Status string `json:"status"` // open, pending, authorized, paid, canceled, expired, failed
	Mode   string `json:"mode"`   // live or test
	Amount amount `json:"amount"`
	Links  struct {
		Checkout struct {
			Href string `json:"href"`
		} `json:"checkout"`
	} `json:"_links"`
}

func (p *Provider) Start(ctx context.Context, c payments.Credentials, co payments.Checkout) (payments.Session, error) {
	body := map[string]any{
		"amount":      amount{Currency: co.Currency, Value: money.Format(co.Amount, co.Currency)},
		"description": co.Description,
		"redirectUrl": co.ReturnURL,
		"cancelUrl":   co.CancelURL,
		"webhookUrl":  co.NotifyURL,
		"metadata":    map[string]string{"order_id": co.OrderID},
	}
	var out payment
	if err := payments.Call(ctx, p.client, "POST", p.base+"/v2/payments", p.header(c, "checkout-"+co.OrderID), payments.JSONBody(body), &out); err != nil {
		return payments.Session{}, err
	}
	if !strings.HasPrefix(out.ID, "tr_") || !safeRef(out.ID) || !strings.HasPrefix(out.Links.Checkout.Href, "https://") {
		return payments.Session{}, payments.ErrProvider
	}
	return payments.Session{Ref: out.ID, RedirectURL: out.Links.Checkout.Href}, nil
}

func (p *Provider) Confirm(ctx context.Context, c payments.Credentials, ref string) (payments.Payment, error) {
	if !strings.HasPrefix(ref, "tr_") || !safeRef(ref) {
		return payments.Payment{}, payments.ErrProvider
	}
	var m payment
	if err := payments.Call(ctx, p.client, "GET", p.base+"/v2/payments/"+url.PathEscape(ref), p.header(c, ""), nil, &m); err != nil {
		return payments.Payment{}, err
	}
	n, err := money.Parse(m.Amount.Value, m.Amount.Currency)
	if err != nil {
		return payments.Payment{}, payments.ErrProvider
	}
	out := payments.Payment{Status: payments.Pending, Ref: m.ID, Currency: m.Amount.Currency, Amount: n, Live: m.Mode == "live"}
	switch m.Status {
	case "paid":
		out.Status = payments.Paid
	case "canceled", "expired", "failed":
		out.Status = payments.Failed
	}
	return out, nil
}

func (p *Provider) Refund(ctx context.Context, c payments.Credentials, pay payments.Payment, idem string) error {
	if !safeRef(pay.Ref) {
		return payments.ErrProvider
	}
	body := map[string]any{"amount": amount{Currency: pay.Currency, Value: money.Format(pay.Amount, pay.Currency)}}
	return payments.Call(ctx, p.client, "POST", p.base+"/v2/payments/"+url.PathEscape(pay.Ref)+"/refunds", p.header(c, idem), payments.JSONBody(body), nil)
}

// NotificationRefs reads Mollie's webhook call: a form with the payment id.
func (p *Provider) NotificationRefs(_ string, body []byte) []string {
	v, err := url.ParseQuery(string(body))
	if id := v.Get("id"); err == nil && strings.HasPrefix(id, "tr_") && safeRef(id) {
		return []string{id}
	}
	return nil
}

func safeRef(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

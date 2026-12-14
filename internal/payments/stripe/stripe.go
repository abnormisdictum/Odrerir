// Package stripe is the Stripe payment provider plug-in: Stripe Checkout
// (hosted payment page), confirmed by reading the Checkout Session back.
package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/abnormisdictum/odrerir/internal/payments"
)

// Provider talks to the Stripe API.
type Provider struct {
	client payments.Doer
	base   string
}

// New returns the plug-in. base is "" for https://api.stripe.com.
func New(client payments.Doer, base string) *Provider {
	if base == "" {
		base = "https://api.stripe.com"
	}
	return &Provider{client: client, base: base}
}

func (p *Provider) ID() string   { return "stripe" }
func (p *Provider) Name() string { return "Stripe" }

func (p *Provider) Fields() []payments.Field {
	return []payments.Field{{ID: "secret_key", Label: "Secret key", Secret: true,
		Help: "From the Stripe Dashboard, Developers, API keys. A restricted key needs write access to Checkout Sessions and Refunds. Keys starting with sk_test_ or rk_test_ take test payments only."}}
}

// Currencies are those where Stripe's amount unit is the ISO 4217 minor
// unit (Stripe treats a few, such as HUF and ISK, differently).
func (p *Provider) Currencies() []string {
	return strings.Fields("AED AUD BRL CAD CHF CNY CZK DKK EUR GBP HKD ILS INR JPY KRW MXN MYR NOK NZD PHP PLN RON SEK SGD THB TRY USD ZAR")
}

func (p *Provider) Check(c payments.Credentials) error {
	if err := payments.CheckFields(p.Fields(), c); err != nil {
		return err
	}
	k := c["secret_key"]
	for _, pre := range []string{"sk_live_", "sk_test_", "rk_live_", "rk_test_"} {
		if strings.HasPrefix(k, pre) && safeRef(k) {
			return nil
		}
	}
	return errors.New("A Stripe secret key starts with sk_ or rk_. Publishable keys (pk_) can't take payments.")
}

func (p *Provider) Live(c payments.Credentials) bool {
	return strings.Contains(c["secret_key"], "_live_")
}

func (p *Provider) header(c payments.Credentials, idem string) http.Header {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+c["secret_key"])
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	if idem != "" {
		h.Set("Idempotency-Key", idem)
	}
	return h
}

func (p *Provider) Start(ctx context.Context, c payments.Credentials, co payments.Checkout) (payments.Session, error) {
	f := url.Values{}
	f.Set("mode", "payment")
	f.Set("success_url", co.ReturnURL)
	f.Set("cancel_url", co.CancelURL)
	f.Set("client_reference_id", co.OrderID)
	f.Set("metadata[order_id]", co.OrderID)
	f.Set("line_items[0][quantity]", "1")
	f.Set("line_items[0][price_data][currency]", strings.ToLower(co.Currency))
	f.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(co.Amount, 10))
	f.Set("line_items[0][price_data][product_data][name]", co.Description)
	var out struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	err := payments.Call(ctx, p.client, "POST", p.base+"/v1/checkout/sessions", p.header(c, "checkout-"+co.OrderID), strings.NewReader(f.Encode()), &out)
	if err != nil {
		return payments.Session{}, err
	}
	if !strings.HasPrefix(out.ID, "cs_") || !strings.HasPrefix(out.URL, "https://") {
		return payments.Session{}, payments.ErrProvider
	}
	return payments.Session{Ref: out.ID, RedirectURL: out.URL}, nil
}

type session struct {
	ID            string `json:"id"`
	Status        string `json:"status"`         // open, complete, expired
	PaymentStatus string `json:"payment_status"` // paid, unpaid, no_payment_required
	AmountTotal   int64  `json:"amount_total"`
	Currency      string `json:"currency"`
	Livemode      bool   `json:"livemode"`
	PaymentIntent string `json:"payment_intent"`
}

func (p *Provider) Confirm(ctx context.Context, c payments.Credentials, ref string) (payments.Payment, error) {
	if !strings.HasPrefix(ref, "cs_") || !safeRef(ref) {
		return payments.Payment{}, payments.ErrProvider
	}
	var s session
	if err := payments.Call(ctx, p.client, "GET", p.base+"/v1/checkout/sessions/"+url.PathEscape(ref), p.header(c, ""), nil, &s); err != nil {
		return payments.Payment{}, err
	}
	out := payments.Payment{Status: payments.Pending, Ref: s.PaymentIntent, Currency: strings.ToUpper(s.Currency), Amount: s.AmountTotal, Live: s.Livemode}
	switch {
	case s.PaymentStatus == "paid" && s.PaymentIntent != "":
		out.Status = payments.Paid
	case s.Status == "expired":
		out.Status = payments.Failed
	}
	return out, nil
}

func (p *Provider) Refund(ctx context.Context, c payments.Credentials, pay payments.Payment, idem string) error {
	if !safeRef(pay.Ref) {
		return payments.ErrProvider
	}
	f := url.Values{}
	f.Set("payment_intent", pay.Ref)
	f.Set("amount", strconv.FormatInt(pay.Amount, 10))
	return payments.Call(ctx, p.client, "POST", p.base+"/v1/refunds", p.header(c, idem), strings.NewReader(f.Encode()), nil)
}

// NotificationRefs reads a Stripe event (checkout.session.*).
func (p *Provider) NotificationRefs(_ string, body []byte) []string {
	var ev struct {
		Data struct {
			Object struct {
				ID string `json:"id"`
			} `json:"object"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &ev) != nil || !strings.HasPrefix(ev.Data.Object.ID, "cs_") {
		return nil
	}
	return []string{ev.Data.Object.ID}
}

// safeRef allows only the characters Stripe ids and keys use.
func safeRef(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

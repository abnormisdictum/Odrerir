// Package paypal is the PayPal payment provider plug-in: PayPal Checkout
// (Orders v2). The listener approves on PayPal's site; Confirm then
// captures the order, which is when the money moves.
package paypal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/abnormisdictum/odrerir/internal/money"
	"github.com/abnormisdictum/odrerir/internal/payments"
)

const (
	liveBase    = "https://api-m.paypal.com"
	sandboxBase = "https://api-m.sandbox.paypal.com"
)

// Provider talks to the PayPal REST API.
type Provider struct {
	client payments.Doer
	base   string // overrides both environments, for tests
}

// New returns the plug-in. base is "" to use PayPal's own addresses.
func New(client payments.Doer, base string) *Provider { return &Provider{client: client, base: base} }

func (p *Provider) ID() string   { return "paypal" }
func (p *Provider) Name() string { return "PayPal" }

func (p *Provider) Fields() []payments.Field {
	return []payments.Field{
		{ID: "environment", Label: "Environment", Choice: []string{"live", "sandbox"},
			Help: "Live takes real money. Sandbox is PayPal's test environment."},
		{ID: "client_id", Label: "Client ID", Help: "From the PayPal Developer Dashboard, Apps & Credentials, your REST API app."},
		{ID: "client_secret", Label: "Secret", Secret: true, Help: "The secret of the same app."},
	}
}

// Currencies are those PayPal takes whose decimals match ISO 4217.
func (p *Provider) Currencies() []string {
	return strings.Fields("AUD BRL CAD CHF CNY CZK DKK EUR GBP HKD ILS JPY MXN NOK NZD PHP PLN SEK SGD THB USD")
}

func (p *Provider) Check(c payments.Credentials) error { return payments.CheckFields(p.Fields(), c) }

func (p *Provider) Live(c payments.Credentials) bool { return c["environment"] == "live" }

func (p *Provider) baseFor(c payments.Credentials) string {
	switch {
	case p.base != "":
		return p.base
	case p.Live(c):
		return liveBase
	}
	return sandboxBase
}

// token gets a short-lived access token for the app.
func (p *Provider) token(ctx context.Context, c payments.Credentials) (string, error) {
	h := http.Header{}
	h.Set("Content-Type", "application/x-www-form-urlencoded")
	h.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(c["client_id"]+":"+c["client_secret"])))
	var out struct {
		AccessToken string `json:"access_token"`
	}
	err := payments.Call(ctx, p.client, "POST", p.baseFor(c)+"/v1/oauth2/token", h, strings.NewReader("grant_type=client_credentials"), &out)
	if err == nil && out.AccessToken == "" {
		err = payments.ErrProvider
	}
	return out.AccessToken, err
}

func (p *Provider) call(ctx context.Context, c payments.Credentials, method, path, idem string, body, out any) error {
	tok, err := p.token(ctx, c)
	if err != nil {
		return err
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer "+tok)
	h.Set("Content-Type", "application/json")
	if idem != "" {
		h.Set("PayPal-Request-Id", idem)
	}
	if body == nil {
		return payments.Call(ctx, p.client, method, p.baseFor(c)+path, h, nil, out)
	}
	return payments.Call(ctx, p.client, method, p.baseFor(c)+path, h, payments.JSONBody(body), out)
}

type amount struct {
	CurrencyCode string `json:"currency_code"`
	Value        string `json:"value"`
}

type order struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	PurchaseUnits []struct {
		Payments struct {
			Captures []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Amount amount `json:"amount"`
			} `json:"captures"`
		} `json:"payments"`
	} `json:"purchase_units"`
	Links []struct {
		Href string `json:"href"`
		Rel  string `json:"rel"`
	} `json:"links"`
}

func (p *Provider) Start(ctx context.Context, c payments.Credentials, co payments.Checkout) (payments.Session, error) {
	desc := co.Description
	if len(desc) > 127 {
		desc = desc[:127]
	}
	body := map[string]any{
		"intent": "CAPTURE",
		"purchase_units": []any{map[string]any{
			"reference_id": co.OrderID, "custom_id": co.OrderID, "description": desc,
			"amount": amount{CurrencyCode: co.Currency, Value: money.Format(co.Amount, co.Currency)},
		}},
		"payment_source": map[string]any{"paypal": map[string]any{"experience_context": map[string]any{
			"return_url": co.ReturnURL, "cancel_url": co.CancelURL, "user_action": "PAY_NOW", "shipping_preference": "NO_SHIPPING",
		}}},
	}
	var o order
	if err := p.call(ctx, c, "POST", "/v2/checkout/orders", "checkout-"+co.OrderID, body, &o); err != nil {
		return payments.Session{}, err
	}
	for _, l := range o.Links {
		if (l.Rel == "payer-action" || l.Rel == "approve") && strings.HasPrefix(l.Href, "https://") && safeRef(o.ID) {
			return payments.Session{Ref: o.ID, RedirectURL: l.Href}, nil
		}
	}
	return payments.Session{}, payments.ErrProvider
}

func (p *Provider) Confirm(ctx context.Context, c payments.Credentials, ref string) (payments.Payment, error) {
	if !safeRef(ref) {
		return payments.Payment{}, payments.ErrProvider
	}
	path := "/v2/checkout/orders/" + url.PathEscape(ref)
	var o order
	if err := p.call(ctx, c, "GET", path, "", nil, &o); err != nil {
		return payments.Payment{}, err
	}
	if o.Status == "APPROVED" {
		if err := p.call(ctx, c, "POST", path+"/capture", "capture-"+ref, map[string]any{}, &o); err != nil {
			return payments.Payment{}, err
		}
	}
	out := payments.Payment{Status: payments.Pending, Live: p.Live(c)}
	if o.Status == "VOIDED" {
		out.Status = payments.Failed
	}
	if len(o.PurchaseUnits) == 0 || len(o.PurchaseUnits[0].Payments.Captures) == 0 {
		return out, nil
	}
	cp := o.PurchaseUnits[0].Payments.Captures[0]
	n, err := money.Parse(cp.Amount.Value, cp.Amount.CurrencyCode)
	if err != nil {
		return payments.Payment{}, payments.ErrProvider
	}
	out.Ref, out.Currency, out.Amount = cp.ID, cp.Amount.CurrencyCode, n
	switch {
	case o.Status == "COMPLETED" && cp.Status == "COMPLETED" && safeRef(cp.ID):
		out.Status = payments.Paid
	case cp.Status == "DECLINED" || cp.Status == "FAILED":
		out.Status = payments.Failed
	}
	return out, nil
}

func (p *Provider) Refund(ctx context.Context, c payments.Credentials, pay payments.Payment, idem string) error {
	if !safeRef(pay.Ref) {
		return payments.ErrProvider
	}
	body := map[string]any{"amount": amount{CurrencyCode: pay.Currency, Value: money.Format(pay.Amount, pay.Currency)}}
	return p.call(ctx, c, "POST", "/v2/payments/captures/"+url.PathEscape(pay.Ref)+"/refund", idem, body, nil)
}

// NotificationRefs reads a PayPal webhook event: the order itself, or the
// order a capture belongs to.
func (p *Provider) NotificationRefs(_ string, body []byte) []string {
	var ev struct {
		Resource struct {
			ID                string `json:"id"`
			SupplementaryData struct {
				RelatedIDs struct {
					OrderID string `json:"order_id"`
				} `json:"related_ids"`
			} `json:"supplementary_data"`
		} `json:"resource"`
	}
	if json.Unmarshal(body, &ev) != nil {
		return nil
	}
	out := []string{}
	for _, id := range []string{ev.Resource.SupplementaryData.RelatedIDs.OrderID, ev.Resource.ID} {
		if safeRef(id) {
			out = append(out, id)
		}
	}
	return out
}

// safeRef allows only the characters PayPal ids use.
func safeRef(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

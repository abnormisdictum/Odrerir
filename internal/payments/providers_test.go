package payments_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/abnormisdictum/odrerir/internal/payments"
	"github.com/abnormisdictum/odrerir/internal/payments/mollie"
	"github.com/abnormisdictum/odrerir/internal/payments/paypal"
	"github.com/abnormisdictum/odrerir/internal/payments/stripe"
)

var co = payments.Checkout{OrderID: "11111111-2222-4333-8444-555555555555", Description: "Song by Artist", Currency: "EUR", Amount: 1089,
	ReturnURL: "https://music.example.org/pay/return/1", CancelURL: "https://music.example.org/pay/return/1", NotifyURL: "https://music.example.org/api/v1/pay/notify/a"}

// fake is a provider API: routes map "METHOD /path" to a handler.
func fake(t *testing.T, routes map[string]func(w http.ResponseWriter, r *http.Request, body string)) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.Error(w, "no", 404)
			return
		}
		h(w, r, string(b))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestStripe(t *testing.T) {
	var refunded string
	srv := fake(t, map[string]func(http.ResponseWriter, *http.Request, string){
		"POST /v1/checkout/sessions": func(w http.ResponseWriter, r *http.Request, body string) {
			f, _ := url.ParseQuery(body)
			if r.Header.Get("Authorization") != "Bearer sk_test_abc" || r.Header.Get("Idempotency-Key") != "checkout-"+co.OrderID ||
				f.Get("line_items[0][price_data][unit_amount]") != "1089" || f.Get("line_items[0][price_data][currency]") != "eur" {
				t.Errorf("bad checkout request %v %v", r.Header, f)
			}
			io.WriteString(w, `{"id":"cs_test_1","url":"https://checkout.stripe.com/c/pay/cs_test_1"}`)
		},
		"GET /v1/checkout/sessions/cs_test_1": func(w http.ResponseWriter, r *http.Request, _ string) {
			io.WriteString(w, `{"id":"cs_test_1","status":"complete","payment_status":"paid","amount_total":1089,"currency":"eur","livemode":false,"payment_intent":"pi_1"}`)
		},
		"POST /v1/refunds": func(w http.ResponseWriter, r *http.Request, body string) {
			refunded = body
			io.WriteString(w, `{"id":"re_1"}`)
		},
	})
	p := stripe.New(srv.Client(), srv.URL)
	c := payments.Credentials{"secret_key": "sk_test_abc"}
	if p.Check(c) != nil || p.Live(c) || p.Check(payments.Credentials{"secret_key": "pk_live_x"}) == nil {
		t.Fatal("check")
	}
	s, err := p.Start(context.Background(), c, co)
	if err != nil || s.Ref != "cs_test_1" {
		t.Fatal(s, err)
	}
	pay, err := p.Confirm(context.Background(), c, s.Ref)
	if err != nil || pay.Status != payments.Paid || pay.Amount != 1089 || pay.Currency != "EUR" || pay.Ref != "pi_1" || pay.Live {
		t.Fatalf("%+v %v", pay, err)
	}
	if _, err := p.Confirm(context.Background(), c, "cs_../../x"); err == nil {
		t.Fatal("unsafe ref used")
	}
	if err := p.Refund(context.Background(), c, pay, "refund-1"); err != nil || !strings.Contains(refunded, "payment_intent=pi_1") {
		t.Fatal(err, refunded)
	}
	if refs := p.NotificationRefs("application/json", []byte(`{"type":"checkout.session.completed","data":{"object":{"id":"cs_test_1"}}}`)); len(refs) != 1 || refs[0] != "cs_test_1" {
		t.Fatal(refs)
	}
}

func TestPayPal(t *testing.T) {
	captured := false
	order := func(status, capture string) string {
		o := map[string]any{"id": "ORDER1", "status": status}
		if capture != "" {
			o["purchase_units"] = []any{map[string]any{"payments": map[string]any{"captures": []any{map[string]any{
				"id": "CAP1", "status": capture, "amount": map[string]string{"currency_code": "EUR", "value": "10.89"}}}}}}
		}
		b, _ := json.Marshal(o)
		return string(b)
	}
	srv := fake(t, map[string]func(http.ResponseWriter, *http.Request, string){
		"POST /v1/oauth2/token": func(w http.ResponseWriter, r *http.Request, _ string) {
			if u, p, ok := r.BasicAuth(); !ok || u != "cid" || p != "sec" {
				t.Error("basic auth")
			}
			io.WriteString(w, `{"access_token":"tok"}`)
		},
		"POST /v2/checkout/orders": func(w http.ResponseWriter, r *http.Request, body string) {
			if !strings.Contains(body, `"value":"10.89"`) || r.Header.Get("PayPal-Request-Id") == "" {
				t.Error(body)
			}
			io.WriteString(w, `{"id":"ORDER1","links":[{"rel":"payer-action","href":"https://www.sandbox.paypal.com/checkoutnow?token=ORDER1"}]}`)
		},
		"GET /v2/checkout/orders/ORDER1": func(w http.ResponseWriter, r *http.Request, _ string) {
			if captured {
				io.WriteString(w, order("COMPLETED", "COMPLETED"))
			} else {
				io.WriteString(w, order("APPROVED", ""))
			}
		},
		"POST /v2/checkout/orders/ORDER1/capture": func(w http.ResponseWriter, r *http.Request, _ string) {
			captured = true
			io.WriteString(w, order("COMPLETED", "COMPLETED"))
		},
		"POST /v2/payments/captures/CAP1/refund": func(w http.ResponseWriter, r *http.Request, body string) { io.WriteString(w, `{}`) },
	})
	p := paypal.New(srv.Client(), srv.URL)
	c := payments.Credentials{"environment": "sandbox", "client_id": "cid", "client_secret": "sec"}
	if p.Check(c) != nil || p.Live(c) || p.Check(payments.Credentials{"environment": "prod", "client_id": "a", "client_secret": "b"}) == nil {
		t.Fatal("check")
	}
	s, err := p.Start(context.Background(), c, co)
	if err != nil || s.Ref != "ORDER1" {
		t.Fatal(s, err)
	}
	for range 2 { // the second call finds it already captured
		pay, err := p.Confirm(context.Background(), c, s.Ref)
		if err != nil || pay.Status != payments.Paid || pay.Amount != 1089 || pay.Ref != "CAP1" {
			t.Fatalf("%+v %v", pay, err)
		}
	}
	if err := p.Refund(context.Background(), c, payments.Payment{Ref: "CAP1", Currency: "EUR", Amount: 1089}, "r"); err != nil {
		t.Fatal(err)
	}
	refs := p.NotificationRefs("", []byte(`{"resource":{"id":"CAP1","supplementary_data":{"related_ids":{"order_id":"ORDER1"}}}}`))
	if len(refs) != 2 || refs[0] != "ORDER1" {
		t.Fatal(refs)
	}
}

func TestMollie(t *testing.T) {
	status := "open"
	srv := fake(t, map[string]func(http.ResponseWriter, *http.Request, string){
		"POST /v2/payments": func(w http.ResponseWriter, r *http.Request, body string) {
			if !strings.Contains(body, `"value":"10.89"`) || !strings.Contains(body, `"webhookUrl"`) {
				t.Error(body)
			}
			io.WriteString(w, `{"id":"tr_abc","_links":{"checkout":{"href":"https://www.mollie.com/checkout/tr_abc"}}}`)
		},
		"GET /v2/payments/tr_abc": func(w http.ResponseWriter, r *http.Request, _ string) {
			io.WriteString(w, `{"id":"tr_abc","status":"`+status+`","mode":"test","amount":{"currency":"EUR","value":"10.89"}}`)
		},
	})
	p := mollie.New(srv.Client(), srv.URL)
	c := payments.Credentials{"api_key": "test_abc"}
	s, err := p.Start(context.Background(), c, co)
	if err != nil || s.Ref != "tr_abc" {
		t.Fatal(s, err)
	}
	for st, want := range map[string]string{"open": payments.Pending, "paid": payments.Paid, "expired": payments.Failed} {
		status = st
		pay, err := p.Confirm(context.Background(), c, s.Ref)
		if err != nil || pay.Status != want || pay.Amount != 1089 || pay.Live {
			t.Fatalf("%s: %+v %v", st, pay, err)
		}
	}
	if refs := p.NotificationRefs("application/x-www-form-urlencoded", []byte("id=tr_abc")); len(refs) != 1 {
		t.Fatal(refs)
	}
	if refs := p.NotificationRefs("", []byte("id=../x")); len(refs) != 0 {
		t.Fatal(refs)
	}
}

func TestProviderErrorIsGeneric(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"Invalid API Key provided: sk_test_***abc"}}`, 401)
	}))
	defer srv.Close()
	_, err := stripe.New(srv.Client(), srv.URL).Start(context.Background(), payments.Credentials{"secret_key": "sk_test_abc"}, co)
	if err != payments.ErrProvider {
		t.Fatal(err)
	}
}

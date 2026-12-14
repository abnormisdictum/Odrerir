// Package testpay is a payment provider that moves no money. Its checkout
// page is part of Odrerir and lets the listener choose "pay" or "decline",
// so an organization can try the whole purchase flow, books included.
// Every payment it reports is a test payment.
package testpay

import (
	"context"
	"errors"

	"github.com/abnormisdictum/odrerir/internal/money"
	"github.com/abnormisdictum/odrerir/internal/payments"
)

// State keeps test payments (in the database).
type State interface {
	CreateTestPayment(ctx context.Context, orderID, currency string, amount int64) error
	TestPayment(ctx context.Context, orderID string) (status, currency string, amount int64, err error)
	RefundTestPayment(ctx context.Context, orderID string) error
}

// Provider is the test payment provider.
type Provider struct {
	state State
	site  func() string // this server's public address
}

// ID is the provider's id.
const ID = "test"

// New returns the plug-in.
func New(state State, site func() string) *Provider { return &Provider{state: state, site: site} }

func (p *Provider) ID() string                         { return ID }
func (p *Provider) Name() string                       { return "Test payments (no real money)" }
func (p *Provider) Fields() []payments.Field           { return []payments.Field{} }
func (p *Provider) Currencies() []string               { return money.Codes() }
func (p *Provider) Live(payments.Credentials) bool     { return false }
func (p *Provider) Check(c payments.Credentials) error { return payments.CheckFields(nil, c) }

func (p *Provider) Start(ctx context.Context, _ payments.Credentials, co payments.Checkout) (payments.Session, error) {
	if err := p.state.CreateTestPayment(ctx, co.OrderID, co.Currency, co.Amount); err != nil {
		return payments.Session{}, err
	}
	return payments.Session{Ref: co.OrderID, RedirectURL: p.site() + "/#/test-checkout/" + co.OrderID}, nil
}

func (p *Provider) Confirm(ctx context.Context, _ payments.Credentials, ref string) (payments.Payment, error) {
	status, currency, amount, err := p.state.TestPayment(ctx, ref)
	if err != nil {
		return payments.Payment{}, err
	}
	out := payments.Payment{Status: payments.Pending, Ref: ref, Currency: currency, Amount: amount}
	switch status {
	case "paid", "refunded":
		out.Status = payments.Paid
	case "declined":
		out.Status = payments.Failed
	}
	return out, nil
}

func (p *Provider) Refund(ctx context.Context, _ payments.Credentials, pay payments.Payment, _ string) error {
	if pay.Ref == "" {
		return errors.New("testpay: no payment")
	}
	return p.state.RefundTestPayment(ctx, pay.Ref)
}

func (p *Provider) NotificationRefs(string, []byte) []string { return nil }

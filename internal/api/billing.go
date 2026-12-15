package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/abnormisdictum/odrerir/internal/billing"
	"github.com/abnormisdictum/odrerir/internal/money"
	"github.com/abnormisdictum/odrerir/internal/payments"
	"github.com/abnormisdictum/odrerir/internal/payments/testpay"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// feature allows signed-in members of an organization who may use a feature.
func (a *API) feature(feature string, h handler) http.Handler {
	return a.full(func(w http.ResponseWriter, r *http.Request, c *store.Context) {
		if !can(c, feature) {
			fail(w, http.StatusNotFound, "Not found.")
			return
		}
		h(w, r, c)
	})
}

// billingOf loads an organization's store settings.
func (a *API) billingOf(r *http.Request, orgID string) (billing.Settings, error) {
	data, err := a.store.OrgBilling(r.Context(), orgID)
	if err != nil {
		return billing.Default(), err
	}
	s, err := billing.Parse(data)
	if err != nil {
		return billing.Default(), nil
	}
	return s, nil
}

// providerUsable says whether artists of an organization may take
// payments through a provider, in live or test mode.
func providerUsable(s billing.Settings, provider string, live bool) error {
	if !s.AllowsProvider(provider) {
		return userError("This organization does not use that payment provider.")
	}
	if (!live || provider == testpay.ID) && !s.TestPayments {
		return userError("This organization does not allow test payments. Use a live account.")
	}
	return nil
}

func (a *API) getBilling(w http.ResponseWriter, r *http.Request, c *store.Context) {
	s, err := a.billingOf(r, r.PathValue("org"))
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": s, "currencies": money.Codes(), "providers": a.pay.List(),
	})
}

func (a *API) putBilling(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in billing.Settings
	if !decode(w, r, &in) {
		return
	}
	if err := a.saveBilling(r, c, r.PathValue("org"), in); err != nil {
		failErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// saveBilling checks and saves store settings (shared with backups).
func (a *API) saveBilling(r *http.Request, c *store.Context, orgID string, in billing.Settings) error {
	if in.Providers == nil {
		in.Providers = []string{}
	}
	if err := in.Validate(a.pay.Has); err != nil {
		return userError(err.Error())
	}
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	if err := a.store.SetOrgBilling(r.Context(), orgID, data); err != nil {
		return err
	}
	a.audit(r, &orgID, &c.User.ID, "billing.settings", in.Currency+" fee "+in.Fee.Mode)
	return nil
}

// listProviders lists the providers an artist may connect, with the
// store currency so the page can say which ones take it.
func (a *API) listProviders(w http.ResponseWriter, r *http.Request, c *store.Context) {
	s, err := a.billingOf(r, *c.User.OrgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	out := []payments.Info{}
	for _, p := range a.pay.List() {
		if s.AllowsProvider(p.ID) && (p.ID != testpay.ID || s.TestPayments) {
			out = append(out, p)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"providers": out, "currency": s.Currency, "test_payments": s.TestPayments, "fee": s.Fee,
	})
}

// accountView is a payment account as its owner sees it.
type accountView struct {
	store.PaymentAccount
	ProviderName string `json:"provider_name"`
	NotifyURL    string `json:"notify_url"`
}

func (a *API) notifyURL(accountID string) string { return a.publicURL() + notifyPrefix + accountID }

const notifyPrefix = "/api/v1/pay/notify/"

func (a *API) listPaymentAccounts(w http.ResponseWriter, r *http.Request, c *store.Context) {
	list, err := a.store.PaymentAccounts(r.Context(), c.User.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	out := []accountView{}
	for _, acct := range list {
		name := acct.Provider
		if p, ok := a.pay.Get(acct.Provider); ok {
			name = p.Name()
		}
		out = append(out, accountView{PaymentAccount: acct, ProviderName: name, NotifyURL: a.notifyURL(acct.ID)})
	}
	writeJSON(w, http.StatusOK, out)
}

func sealContext(accountID string) string { return "payacct:" + accountID }

// createPaymentAccount connects an artist's own provider account. The
// settings are sealed at once; the secret ones are never sent back.
func (a *API) createPaymentAccount(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Provider string               `json:"provider"`
		Label    string               `json:"label"`
		Settings payments.Credentials `json:"settings"`
	}
	if !decode(w, r, &in) {
		return
	}
	p, ok := a.pay.Get(in.Provider)
	if !ok {
		fail(w, http.StatusBadRequest, "Choose a payment provider.")
		return
	}
	if in.Label == "" {
		in.Label = p.Name()
	}
	if !validText(in.Label, 80) {
		fail(w, http.StatusBadRequest, "Give the account a name of at most 80 characters.")
		return
	}
	if in.Settings == nil {
		in.Settings = payments.Credentials{}
	}
	if err := p.Check(in.Settings); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s, err := a.billingOf(r, *c.User.OrgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	live := p.Live(in.Settings)
	if err := providerUsable(s, p.ID(), live); err != nil {
		failErr(w, r, err)
		return
	}
	plain, _ := json.Marshal(in.Settings)
	acct := store.PaymentAccount{ID: store.NewID(), OrgID: *c.User.OrgID, OwnerID: c.User.ID, Provider: p.ID(), Label: in.Label,
		Live: live, Public: payments.Public(p.Fields(), in.Settings)}
	acct.Sealed = a.box.Seal(plain, sealContext(acct.ID))
	if err := a.store.CreatePaymentAccount(r.Context(), acct); err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "payment_account.created", p.ID()+" "+acct.ID)
	writeJSON(w, http.StatusOK, accountView{PaymentAccount: acct, ProviderName: p.Name(), NotifyURL: a.notifyURL(acct.ID)})
}

func (a *API) disablePaymentAccount(w http.ResponseWriter, r *http.Request, c *store.Context) {
	id := r.PathValue("id")
	if err := a.store.DisablePaymentAccount(r.Context(), c.User.ID, id); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "payment_account.disabled", id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// openAccount loads a payment account, its provider and its settings.
func (a *API) openAccount(ctx context.Context, id string) (*store.PaymentAccount, payments.Provider, payments.Credentials, error) {
	acct, err := a.store.PaymentAccountByID(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	p, ok := a.pay.Get(acct.Provider)
	if !ok {
		return nil, nil, nil, errors.New("payment provider " + acct.Provider + " is not installed")
	}
	plain, err := a.box.Open(acct.Sealed, sealContext(acct.ID))
	if err != nil {
		return nil, nil, nil, err
	}
	var creds payments.Credentials
	if err := json.Unmarshal(plain, &creds); err != nil {
		return nil, nil, nil, err
	}
	return acct, p, creds, nil
}

// myTracks lists the artist's published tracks with their listings, and
// the store settings that apply to them.
func (a *API) myTracks(w http.ResponseWriter, r *http.Request, c *store.Context) {
	tracks, err := a.store.ArtistTracks(r.Context(), c.User.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	s, err := a.billingOf(r, *c.User.OrgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tracks": tracks, "currency": s.Currency, "fee": s.Fee})
}

// putListing puts one of the artist's published tracks on sale (or off).
// To go on sale it needs the track key wrapped to the key service, sent
// now or before, so a successful payment alone gives buyers the track.
func (a *API) putListing(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Title      string `json:"title"`
		Price      string `json:"price"`
		AccountID  string `json:"account_id"`
		OnSale     bool   `json:"on_sale"`
		ServiceKey []byte `json:"service_key"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !validText(in.Title, 200) || in.Title == "" {
		fail(w, http.StatusBadRequest, "Give the track a title of at most 200 characters.")
		return
	}
	s, err := a.billingOf(r, *c.User.OrgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	if s.Currency == "" {
		fail(w, http.StatusBadRequest, billing.ErrClosed.Error())
		return
	}
	price, err := money.Parse(in.Price, s.Currency)
	if err != nil || price == 0 {
		fail(w, http.StatusBadRequest, "Enter a price above zero, such as 0.99.")
		return
	}
	acct, err := a.store.PaymentAccountByID(r.Context(), in.AccountID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (acct.OwnerID != c.User.ID || acct.Disabled)) {
		fail(w, http.StatusBadRequest, "Choose one of your payment accounts.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	p, ok := a.pay.Get(acct.Provider)
	if !ok || !payments.Supports(p, s.Currency) {
		fail(w, http.StatusBadRequest, "That payment account cannot take "+s.Currency+". Choose another provider.")
		return
	}
	if err := providerUsable(s, acct.Provider, acct.Live); err != nil {
		failErr(w, r, err)
		return
	}
	l := store.Listing{FileID: r.PathValue("id"), ArtistID: c.User.ID, Title: in.Title, Currency: s.Currency, Price: price,
		AccountID: acct.ID, OnSale: in.OnSale}
	if in.ServiceKey != nil {
		if err := a.checkServiceKey(r, *c.User.OrgID, l.FileID, in.ServiceKey); err != nil {
			failErr(w, r, err)
			return
		}
	}
	if !a.saveListing(w, r, l, in.ServiceKey) {
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "listing.saved", l.FileID+" "+money.Format(price, s.Currency)+" "+s.Currency)
	if in.ServiceKey != nil {
		a.audit(r, c.User.OrgID, &c.User.ID, "track_key.shared", l.FileID)
		a.grantWaiting(r.Context(), "", l.FileID) // anyone who bought it before
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// saveListing stores a listing and answers its refusals.
func (a *API) saveListing(w http.ResponseWriter, r *http.Request, l store.Listing, serviceKey []byte) bool {
	err := a.store.PutListing(r.Context(), l, serviceKey)
	switch {
	case errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusBadRequest, "Only your own published tracks can be sold.")
	case errors.Is(err, store.ErrInvalid):
		fail(w, http.StatusBadRequest, "Unlock the track for buyers before putting it on sale.")
	case err != nil:
		internal(w, r, err)
	}
	return err == nil
}

// validText allows printable text up to max characters, with no control
// characters (titles and labels end up in providers' pages and the books).
func validText(s string, max int) bool {
	n := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
		n++
	}
	return n <= max
}

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/abnormisdictum/odrerir/internal/billing"
	"github.com/abnormisdictum/odrerir/internal/payments"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// A purchase: the listener asks to buy, the server opens a checkout with
// the artist's payment provider and sends the listener there. When the
// listener comes back, when the provider sends a notification, and every
// few minutes in the background, the server asks the provider whether the
// order was paid (confirm). Only that answer counts.

// listingView is a track in the store, with what the listener pays.
type listingView struct {
	store.Listing
	Fee   int64 `json:"fee"`
	Total int64 `json:"total"`
	Owned bool  `json:"owned"`
	Test  bool  `json:"test"`
}

func (a *API) storeListings(w http.ResponseWriter, r *http.Request, c *store.Context) {
	out, s, err := a.listingViews(r, c, store.ListingFilter{OrgID: *c.User.OrgID})
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"listings": out, "currency": s.Currency, "open": s.Currency != ""})
}

// listingViews lists tracks that can be bought now, with what the caller
// would pay and whether they own them already.
func (a *API) listingViews(r *http.Request, c *store.Context, f store.ListingFilter) ([]listingView, billing.Settings, error) {
	out := []listingView{}
	s, err := a.billingOf(r, f.OrgID)
	if err != nil {
		return out, s, err
	}
	list, err := a.store.StoreListings(r.Context(), f)
	if err != nil {
		return out, s, err
	}
	lib, err := a.store.Library(r.Context(), c.User.ID)
	if err != nil {
		return out, s, err
	}
	owned := map[string]bool{}
	for _, it := range lib {
		owned[it.FileID] = true
	}
	for _, l := range list {
		q, err := s.Quote(l.Price, l.Currency)
		if err != nil {
			continue // priced in an old currency: not for sale until the artist sets a new price
		}
		acct, err := a.store.PaymentAccountByID(r.Context(), l.AccountID)
		if err != nil || providerUsable(s, acct.Provider, acct.Live) != nil {
			continue
		}
		out = append(out, listingView{Listing: l, Fee: q.Fee, Total: q.Total, Owned: owned[l.FileID], Test: !acct.Live})
	}
	return out, s, nil
}

// buy starts a purchase and returns the provider's checkout address.
func (a *API) buy(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		FileID string `json:"file_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	s, err := a.saleOf(r, c, in.FileID)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "This track is not for sale.")
		return
	} else if err != nil {
		failErr(w, r, err)
		return
	}
	o, err := a.store.CreateOrder(r.Context(), s.order(c.User.ID))
	if errors.Is(err, store.ErrOwned) {
		fail(w, http.StatusConflict, "You already own this track.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	url, err := a.openCheckout(r, o, s)
	if errors.Is(err, errNoCheckout) {
		fail(w, http.StatusBadGateway, "The payment provider did not open a checkout. Please try again later.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "order.started", o.ID)
	writeJSON(w, http.StatusOK, map[string]string{"order_id": o.ID, "redirect_url": url})
}

// sale is everything needed to sell one listing to one listener.
type sale struct {
	listing *store.Listing
	quote   billing.Quote
	acct    *store.PaymentAccount
	p       payments.Provider
	creds   payments.Credentials
}

// saleOf prices a track for the caller and opens the artist's payment
// account. Problems the listener should hear about are userErrors; a
// track that is not on sale is store.ErrNotFound.
func (a *API) saleOf(r *http.Request, c *store.Context, fileID string) (*sale, error) {
	org := *c.User.OrgID
	s, err := a.billingOf(r, org)
	if err != nil {
		return nil, err
	}
	l, err := a.store.SaleListing(r.Context(), org, fileID)
	if err != nil {
		return nil, err
	}
	if l.ArtistID == c.User.ID {
		return nil, userError("This is your own track.")
	}
	q, err := s.Quote(l.Price, l.Currency)
	if err != nil {
		return nil, userError(err.Error())
	}
	acct, p, creds, err := a.openAccount(r.Context(), l.AccountID)
	if err != nil {
		return nil, err
	}
	if err := providerUsable(s, acct.Provider, acct.Live); err != nil || !payments.Supports(p, q.Currency) {
		return nil, userError("This track can't be bought right now: the artist's payment account isn't allowed here.")
	}
	return &sale{listing: l, quote: q, acct: acct, p: p, creds: creds}, nil
}

// order is the new order for listenerID.
func (s *sale) order(listenerID string) store.Order {
	l, q := s.listing, s.quote
	rule, _ := json.Marshal(q.Rule)
	return store.Order{OrgID: l.OrgID, ListenerID: listenerID, ArtistID: l.ArtistID, FileID: l.FileID,
		Title: l.Title, Currency: q.Currency, Price: q.Price, Fee: q.Fee, Total: q.Total, FeeRule: rule, AccountID: s.acct.ID,
		Provider: s.acct.Provider, Live: s.acct.Live}
}

// errNoCheckout means the payment provider did not open a checkout.
var errNoCheckout = errors.New("checkout did not open")

// openCheckout asks the provider for a checkout for o and returns its
// address. If the provider fails, the order is marked failed.
func (a *API) openCheckout(r *http.Request, o *store.Order, s *sale) (string, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	back := a.publicURL() + "/pay/return/" + o.ID
	sess, err := s.p.Start(ctx, s.creds, payments.Checkout{OrderID: o.ID, Description: s.listing.Title + " by " + s.listing.ArtistName,
		Currency: s.quote.Currency, Amount: s.quote.Total, ReturnURL: back, CancelURL: back, NotifyURL: a.notifyURL(s.acct.ID)})
	if err != nil {
		slog.Warn("checkout did not open", "order", o.ID, "provider", s.acct.Provider, "err", err)
		a.store.OrderFailed(r.Context(), o.ID, "The checkout could not open.")
		return "", errNoCheckout
	}
	if err := a.store.OrderStarted(r.Context(), o.ID, sess.Ref); err != nil {
		return "", err
	}
	return sess.RedirectURL, nil
}

// confirm asks the provider about a pending order and acts on the answer.
// It is safe to run more than once at the same time: only one caller can
// move an order on from pending.
func (a *API) confirm(ctx context.Context, o *store.Order) error {
	if o.Status != store.OrderPending {
		return nil
	}
	_, p, creds, err := a.openAccount(ctx, o.AccountID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pay, err := p.Confirm(ctx, creds, o.ProviderRef)
	a.store.OrderChecked(ctx, o.ID)
	if err != nil {
		return err
	}
	switch pay.Status {
	case payments.Failed:
		return a.store.OrderFailed(ctx, o.ID, "The payment was cancelled, declined or expired.")
	case payments.Paid:
		if pay.Amount != o.Total || pay.Currency != o.Currency || pay.Live != o.Live {
			a.auditBg(ctx, o.OrgID, "order.mismatch", o.ID)
			return a.store.OrderAttention(ctx, o.ID, "The provider reported a payment that does not match this order (amount, currency or test mode).", pay.Ref)
		}
		done, err := a.store.MarkPaid(ctx, o.ID, pay.Ref)
		if errors.Is(err, store.ErrConflict) {
			a.auditBg(ctx, o.OrgID, "order.paid_twice", o.ID)
			return a.store.OrderAttention(ctx, o.ID, "The listener paid twice for this track. Refund this payment.", pay.Ref)
		}
		if err != nil || !done {
			return err
		}
		a.auditBg(ctx, o.OrgID, "order.paid", o.ID)
		a.grantWaiting(ctx, o.ListenerID, o.FileID)
	}
	return nil
}

// auditBg records an event that has no request (background work).
func (a *API) auditBg(ctx context.Context, orgID, action, target string) {
	if err := a.store.Audit(ctx, &orgID, nil, action, target, ""); err != nil {
		slog.Error("audit write failed", "action", action, "err", err)
	}
}

// ownOrder loads one of the caller's orders.
func (a *API) ownOrder(w http.ResponseWriter, r *http.Request, c *store.Context) *store.Order {
	o, err := a.store.OrderByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && o.ListenerID != c.User.ID) {
		fail(w, http.StatusNotFound, "Not found.")
		return nil
	} else if err != nil {
		internal(w, r, err)
		return nil
	}
	return o
}

func (a *API) myOrders(w http.ResponseWriter, r *http.Request, c *store.Context) {
	list, err := a.store.Orders(r.Context(), store.OrderFilter{ListenerID: c.User.ID}, 200)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) myOrder(w http.ResponseWriter, r *http.Request, c *store.Context) {
	if o := a.ownOrder(w, r, c); o != nil {
		writeJSON(w, http.StatusOK, o)
	}
}

// checkOrder asks the provider now (the listener just came back).
func (a *API) checkOrder(w http.ResponseWriter, r *http.Request, c *store.Context) {
	o := a.ownOrder(w, r, c)
	if o == nil {
		return
	}
	if err := a.confirm(r.Context(), o); err != nil {
		slog.Warn("order check failed", "order", o.ID, "err", err)
	}
	a.myOrder(w, r, c)
}

// answerTestCheckout is the listener's choice on the test provider's page.
func (a *API) answerTestCheckout(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Pay bool `json:"pay"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.store.AnswerTestPayment(r.Context(), c.User.ID, r.PathValue("id"), in.Pay); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "This test checkout is not open.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.checkOrder(w, r, c)
}

func (a *API) myLibrary(w http.ResponseWriter, r *http.Request, c *store.Context) {
	list, err := a.store.Library(r.Context(), c.User.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

var uuidRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// paymentReturn is where providers send the listener back: it opens the
// order's page in the web interface, which then asks for a check.
func (a *API) paymentReturn(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !uuidRE.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, "/#/purchases/"+id, http.StatusSeeOther)
}

// paymentNotification takes a provider's notification. Its content is not
// trusted: it only says which order to check, and the provider is asked.
// It always answers 200 so it reveals nothing about orders.
func (a *API) paymentNotification(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	acctID := r.PathValue("account")
	if err != nil || !uuidRE.MatchString(acctID) {
		w.WriteHeader(http.StatusOK)
		return
	}
	acct, err := a.store.PaymentAccountByID(r.Context(), acctID)
	if err != nil {
		w.WriteHeader(http.StatusOK)
		return
	}
	if p, ok := a.pay.Get(acct.Provider); ok {
		refs := p.NotificationRefs(r.Header.Get("Content-Type"), body)
		for _, ref := range refs[:min(len(refs), 2)] {
			o, err := a.store.OrderByRef(r.Context(), acct.ID, ref)
			if err != nil {
				continue
			}
			if err := a.confirm(r.Context(), o); err != nil {
				slog.Warn("notification check failed", "order", o.ID, "err", err)
			}
		}
	}
	w.WriteHeader(http.StatusOK)
}

// CheckPayments runs until ctx ends: it asks providers about orders still
// waiting, in case a listener closed the page and no notification came,
// and ends checkouts left unpaid for two days.
func (a *API) CheckPayments(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		a.grantWaiting(ctx, "", "")
		if err := a.store.ExpireOrders(ctx); err != nil {
			slog.Warn("expire orders", "err", err)
		}
		list, err := a.store.OrdersToCheck(ctx, 100)
		if err != nil {
			slog.Warn("orders to check", "err", err)
			continue
		}
		for i := range list {
			if err := a.confirm(ctx, &list[i]); err != nil {
				slog.Warn("background order check failed", "order", list[i].ID, "err", err)
			}
		}
	}
}

// refund gives a sale's money back through the provider, then reverses it
// in the books and takes the track out of the listener's library.
func (a *API) refund(r *http.Request, c *store.Context, o *store.Order) error {
	from := o.Status
	if from != store.OrderPaid && from != store.OrderAttention {
		return userError("Only paid sales can be refunded.")
	}
	o, err := a.store.BeginRefund(r.Context(), o.ID, from)
	if errors.Is(err, store.ErrNotFound) {
		return userError("Only paid sales can be refunded.")
	} else if err != nil {
		return err
	}
	_, p, creds, err := a.openAccount(r.Context(), o.AccountID)
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		err = p.Refund(ctx, creds, payments.Payment{Ref: o.PaymentRef, Currency: o.Currency, Amount: o.Total, Live: o.Live}, "refund-"+o.ID)
	}
	if err != nil {
		slog.Warn("refund refused", "order", o.ID, "err", err)
		a.store.CancelRefund(r.Context(), o.ID, from)
		return userError("The payment provider did not make the refund. Nothing was changed; check the artist's provider account and try again.")
	}
	if err := a.store.FinishRefund(r.Context(), o.ID, c.User.ID); err != nil {
		return err
	}
	a.audit(r, &o.OrgID, &c.User.ID, "order.refunded", o.ID)
	return nil
}

func (a *API) mySales(w http.ResponseWriter, r *http.Request, c *store.Context) {
	list, err := a.store.Orders(r.Context(), store.OrderFilter{ArtistID: c.User.ID}, 500)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) refundOwnSale(w http.ResponseWriter, r *http.Request, c *store.Context) {
	o, err := a.store.OrderByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && o.ArtistID != c.User.ID) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	if err := a.refund(r, c, o); err != nil {
		failErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) orgOrders(w http.ResponseWriter, r *http.Request, c *store.Context) {
	status := r.URL.Query().Get("status")
	switch status {
	case "", store.OrderPending, store.OrderPaid, store.OrderFailed, store.OrderRefunding, store.OrderRefunded, store.OrderAttention:
	default:
		fail(w, http.StatusBadRequest, "Unknown status.")
		return
	}
	list, err := a.store.Orders(r.Context(), store.OrderFilter{OrgID: r.PathValue("org"), Status: status}, 500)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) refundOrgOrder(w http.ResponseWriter, r *http.Request, c *store.Context) {
	o, err := a.store.OrderByID(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && o.OrgID != r.PathValue("org")) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	if err := a.refund(r, c, o); err != nil {
		failErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

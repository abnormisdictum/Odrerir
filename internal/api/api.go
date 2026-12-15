// Package api serves the REST API under /api/v1 and the web interface.
package api

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/abnormisdictum/odrerir/internal/keyservice"
	"github.com/abnormisdictum/odrerir/internal/payments"
	"github.com/abnormisdictum/odrerir/internal/payments/mollie"
	"github.com/abnormisdictum/odrerir/internal/payments/paypal"
	"github.com/abnormisdictum/odrerir/internal/payments/stripe"
	"github.com/abnormisdictum/odrerir/internal/payments/testpay"
	"github.com/abnormisdictum/odrerir/internal/permissions"
	"github.com/abnormisdictum/odrerir/internal/ratelimit"
	"github.com/abnormisdictum/odrerir/internal/safehttp"
	"github.com/abnormisdictum/odrerir/internal/secretbox"
	"github.com/abnormisdictum/odrerir/internal/sso"
	"github.com/abnormisdictum/odrerir/internal/storage"
	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/webtls"
)

// API holds what the handlers share.
type API struct {
	store     *store.Store
	box       *secretbox.Box
	sso       *sso.Client
	storage   *storage.Storage
	tls       *webtls.Manager
	bundled   *storage.TargetConfig          // the backup store that ships with Odrerir, if any
	server    atomic.Pointer[string]         // the public address in use, e.g. https://music.example.org
	bootstrap atomic.Bool                    // true until the first sysadmin exists
	proxies   atomic.Pointer[[]netip.Prefix] // trusted reverse proxies
	pay       *payments.Registry             // payment provider plug-ins
	keys      keyservice.Service             // gives buyers their track keys

	generalLimit *ratelimit.Limiter // every request, per IP
	authLimit    *ratelimit.Limiter // sign-in attempts, per IP
	mfaLimit     *ratelimit.Limiter // second-factor attempts, per session
	chunkLimit   *ratelimit.Limiter // file chunk uploads and downloads, per IP
}

// Options are what the API is built from.
type Options struct {
	Store     *store.Store
	Box       *secretbox.Box
	Files     *storage.Storage
	TLS       *webtls.Manager
	Bundled   *storage.TargetConfig // nil when no bundled backup store is set up
	Bootstrap bool                  // true when no sysadmin exists yet
	Payments  *payments.Registry    // nil for the standard providers
	Keys      keyservice.Service    // nil for the software key service
}

// New returns the API. Call Apply with the server settings before serving.
func New(o Options) *API {
	a := &API{
		storage:      o.Files,
		store:        o.Store,
		box:          o.Box,
		tls:          o.TLS,
		bundled:      o.Bundled,
		sso:          sso.New(""),
		generalLimit: ratelimit.New(300, 200*time.Millisecond),
		authLimit:    ratelimit.New(10, 30*time.Second),
		mfaLimit:     ratelimit.New(5, time.Minute),
		chunkLimit:   ratelimit.New(2000, time.Millisecond), // about 64 MB/s
	}
	a.bootstrap.Store(o.Bootstrap)
	a.pay, a.keys = o.Payments, o.Keys
	if a.pay == nil {
		// Provider APIs are reached only at public addresses.
		client := safehttp.Client()
		a.pay = payments.NewRegistry(
			stripe.New(client, ""), paypal.New(client, ""), mollie.New(client, ""), testpay.New(o.Store, a.publicURL))
	}
	if a.keys == nil {
		a.keys = keyservice.NewSoftware(o.Store, o.Box)
	}
	none := ""
	a.server.Store(&none)
	a.proxies.Store(&[]netip.Prefix{})
	return a
}

// Handler returns the whole site: API routes plus the static web interface.
func (a *API) Handler(static fs.FS) http.Handler {
	m := http.NewServeMux()
	all := []string{store.StageMFA, store.StageEnroll, store.StageFull}

	m.HandleFunc("GET /healthz", a.health)

	// Sign-in.
	m.HandleFunc("POST /api/v1/auth/login", a.login)
	m.Handle("POST /api/v1/auth/mfa", a.session(a.verifyMFA, store.StageMFA))
	m.Handle("POST /api/v1/auth/logout", a.session(a.logout, all...))
	m.HandleFunc("POST /api/v1/auth/setup", a.setupPassword)
	m.HandleFunc("GET /api/v1/auth/bootstrap", a.bootstrapStatus)
	m.HandleFunc("POST /api/v1/auth/bootstrap", a.createFirstSysadmin)
	m.HandleFunc("GET /api/v1/auth/join/{slug}", a.joinInfo)
	m.HandleFunc("POST /api/v1/auth/join/{slug}", a.join)
	m.HandleFunc("GET /api/v1/auth/sso/{slug}/start", a.ssoStart)
	m.HandleFunc("GET /api/v1/auth/sso/callback", a.ssoCallback)
	m.HandleFunc("GET /api/v1/meta", a.meta)

	// The caller's own account.
	m.Handle("GET /api/v1/me", a.session(a.getMe, all...))
	m.Handle("PATCH /api/v1/me", a.full(a.patchMe))
	m.Handle("POST /api/v1/me/password", a.full(a.changePassword))
	m.Handle("POST /api/v1/me/mfa/totp/begin", a.session(a.totpBegin, store.StageEnroll, store.StageFull))
	m.Handle("POST /api/v1/me/mfa/totp/confirm", a.session(a.totpConfirm, store.StageEnroll, store.StageFull))
	m.Handle("POST /api/v1/me/mfa/totp/disable", a.full(a.totpDisable))
	m.Handle("POST /api/v1/me/mfa/recovery-codes", a.full(a.newRecoveryCodes))
	m.Handle("GET /api/v1/me/sessions", a.full(a.listSessions))
	m.Handle("DELETE /api/v1/me/sessions/{id}", a.full(a.deleteSession))
	m.Handle("POST /api/v1/me/setup-done/{what}", a.full(a.finishSetup))

	// The caller's encrypted folder.
	m.Handle("GET /api/v1/me/keys", a.full(a.getKeys))
	m.Handle("POST /api/v1/me/keys", a.full(a.createKeys))
	m.Handle("PUT /api/v1/me/keys/bundle", a.full(a.putBundle))
	m.Handle("GET /api/v1/me/files", a.full(a.listFiles))
	m.Handle("POST /api/v1/me/files", a.full(a.createFile))
	m.Handle("PUT /api/v1/me/files/{id}/chunks/{n}", a.full(a.putChunk))
	m.Handle("GET /api/v1/me/files/{id}/chunks/{n}", a.full(a.getChunk))
	m.Handle("POST /api/v1/me/files/{id}/finish", a.full(a.finishFile))
	m.Handle("DELETE /api/v1/me/files/{id}", a.full(a.deleteFile))
	m.Handle("GET /api/v1/me/files/{id}/runs", a.full(a.fileRuns))
	m.Handle("GET /api/v1/me/upload-rules", a.full(a.uploadRules))

	// Reviews by editors and moderators.
	m.Handle("GET /api/v1/reviews", a.full(a.listReviews))
	m.Handle("GET /api/v1/reviews/{id}/chunks/{n}", a.full(a.reviewChunk))
	m.Handle("POST /api/v1/reviews/{id}", a.full(a.decide))

	// The store: listeners buy, artists sell.
	m.Handle("GET /api/v1/store", a.feature(permissions.Buy, a.storeListings))
	m.Handle("POST /api/v1/me/orders", a.feature(permissions.Buy, a.buy))
	m.Handle("GET /api/v1/me/orders", a.full(a.myOrders))
	m.Handle("GET /api/v1/me/orders/{id}", a.full(a.myOrder))
	m.Handle("POST /api/v1/me/orders/{id}/check", a.full(a.checkOrder))
	m.Handle("POST /api/v1/me/orders/{id}/test-checkout", a.full(a.answerTestCheckout))
	m.Handle("GET /api/v1/me/library", a.full(a.myLibrary))
	m.Handle("GET /api/v1/me/library/{id}", a.feature(permissions.Listen, a.libraryTrack))
	m.Handle("GET /api/v1/me/library/{id}/chunks/{n}", a.feature(permissions.Listen, a.libraryChunk))
	m.Handle("GET /api/v1/me/service-key", a.feature(permissions.Sell, a.serviceKey))

	// Listening together: people, artists, following and search.
	m.Handle("GET /api/v1/people/{id}", a.member(a.getPerson))
	m.Handle("PUT /api/v1/people/{id}/follow", a.member(a.follow))
	m.Handle("DELETE /api/v1/people/{id}/follow", a.member(a.unfollow))
	m.Handle("GET /api/v1/me/following", a.member(a.myFollowing))
	m.Handle("GET /api/v1/search", a.member(a.search))
	m.Handle("GET /api/v1/payment-providers", a.feature(permissions.Sell, a.listProviders))
	m.Handle("GET /api/v1/me/payment-accounts", a.feature(permissions.Sell, a.listPaymentAccounts))
	m.Handle("POST /api/v1/me/payment-accounts", a.feature(permissions.Sell, a.createPaymentAccount))
	m.Handle("DELETE /api/v1/me/payment-accounts/{id}", a.feature(permissions.Sell, a.disablePaymentAccount))
	m.Handle("GET /api/v1/me/tracks", a.feature(permissions.Sell, a.myTracks))
	m.Handle("PUT /api/v1/me/tracks/{id}", a.feature(permissions.Sell, a.putListing))
	m.Handle("GET /api/v1/me/sales", a.feature(permissions.Sell, a.mySales))
	m.Handle("POST /api/v1/me/sales/{id}/refund", a.feature(permissions.Sell, a.refundOwnSale))
	// Payment providers call this; it carries no session and is not trusted.
	m.HandleFunc("POST /api/v1/pay/notify/{account}", a.paymentNotification)
	m.HandleFunc("GET /pay/return/{id}", a.paymentReturn)

	// Organization administration (org admins for their own org, and sysadmins).
	m.Handle("GET /api/v1/orgs/{org}", a.orgAdmin(a.getOrg))
	m.Handle("PATCH /api/v1/orgs/{org}", a.orgAdmin(a.patchOrg))
	m.Handle("GET /api/v1/orgs/{org}/users", a.orgAdmin(a.listUsers))
	m.Handle("POST /api/v1/orgs/{org}/users", a.orgAdmin(a.createUser))
	m.Handle("PATCH /api/v1/orgs/{org}/users/{id}", a.orgAdmin(a.patchUser))
	m.Handle("POST /api/v1/orgs/{org}/users/{id}/reset-password", a.orgAdmin(a.resetPassword))
	m.Handle("POST /api/v1/orgs/{org}/users/{id}/reset-mfa", a.orgAdmin(a.resetMFA))
	m.Handle("GET /api/v1/orgs/{org}/sso", a.orgAdmin(a.getSSO))
	m.Handle("PUT /api/v1/orgs/{org}/sso", a.orgAdmin(a.putSSO))
	m.Handle("GET /api/v1/orgs/{org}/audit", a.orgAdmin(a.orgAudit))
	m.Handle("GET /api/v1/orgs/{org}/workflow", a.orgAdmin(a.getWorkflow))
	m.Handle("PUT /api/v1/orgs/{org}/workflow", a.orgAdmin(a.putWorkflow))
	m.Handle("GET /api/v1/orgs/{org}/permissions", a.orgAdmin(a.getPermissions))
	m.Handle("PUT /api/v1/orgs/{org}/permissions", a.orgAdmin(a.putPermissions))
	m.Handle("POST /api/v1/orgs/{org}/groups", a.orgAdmin(a.createGroup))
	m.Handle("PATCH /api/v1/orgs/{org}/groups/{id}", a.orgAdmin(a.patchGroup))
	m.Handle("DELETE /api/v1/orgs/{org}/groups/{id}", a.orgAdmin(a.deleteGroup))
	m.Handle("GET /api/v1/orgs/{org}/users/{id}/access", a.orgAdmin(a.userAccess))
	m.Handle("GET /api/v1/orgs/{org}/runs", a.orgFeature(permissions.RunsView, a.listRuns))
	m.Handle("POST /api/v1/orgs/{org}/runs/{id}/rerun", a.orgFeature(permissions.RunsRerun, a.rerun))
	m.Handle("GET /api/v1/orgs/{org}/billing", a.orgAdmin(a.getBilling))
	m.Handle("PUT /api/v1/orgs/{org}/billing", a.orgAdmin(a.putBilling))
	m.Handle("GET /api/v1/orgs/{org}/orders", a.orgFeature(permissions.Books, a.orgOrders))
	m.Handle("POST /api/v1/orgs/{org}/orders/{id}/refund", a.orgFeature(permissions.Books, a.refundOrgOrder))
	m.Handle("GET /api/v1/orgs/{org}/books", a.orgFeature(permissions.Books, a.books))
	m.Handle("GET /api/v1/orgs/{org}/books/journal", a.orgFeature(permissions.Books, a.journal))
	m.Handle("GET /api/v1/orgs/{org}/books/export", a.orgFeature(permissions.Books, a.exportJournal))
	m.Handle("POST /api/v1/orgs/{org}/books/fee-payments", a.orgFeature(permissions.Books, a.recordFeePayment))
	m.Handle("POST /api/v1/orgs/{org}/books/entries/{id}/reverse", a.orgFeature(permissions.Books, a.reverseEntry))
	m.Handle("POST /api/v1/orgs/{org}/books/verify", a.orgFeature(permissions.Books, a.verifyBooks))
	m.Handle("POST /api/v1/orgs/{org}/backup/export", a.orgAdmin(a.exportOrg))
	m.Handle("POST /api/v1/orgs/{org}/backup/import", a.orgAdmin(a.importOrg))

	// System administration.
	m.Handle("GET /api/v1/orgs", a.sysadmin(a.listOrgs))
	m.Handle("POST /api/v1/orgs", a.sysadmin(a.createOrg))
	m.Handle("POST /api/v1/orgs/{org}/disabled", a.sysadmin(a.setOrgDisabled))
	m.Handle("GET /api/v1/system/settings", a.sysadmin(a.getSystemSettings))
	m.Handle("PUT /api/v1/system/settings", a.sysadmin(a.putSystemSettings))
	m.Handle("GET /api/v1/system/admins", a.sysadmin(a.listSysadmins))
	m.Handle("POST /api/v1/system/admins", a.sysadmin(a.createSysadmin))
	m.Handle("PATCH /api/v1/system/admins/{id}", a.sysadmin(a.patchSysadmin))
	m.Handle("PUT /api/v1/system/admins/{id}/membership", a.sysadmin(a.setMembership))
	m.Handle("GET /api/v1/system/audit", a.sysadmin(a.systemAudit))
	m.Handle("GET /api/v1/system/storage", a.sysadmin(a.storageStatus))
	m.Handle("POST /api/v1/system/storage/test", a.sysadmin(a.storageTest))
	m.Handle("GET /api/v1/system/server", a.sysadmin(a.getServer))
	m.Handle("PUT /api/v1/system/server", a.sysadmin(a.putServer))
	m.Handle("POST /api/v1/system/backup/export", a.sysadmin(a.exportSystem))
	m.Handle("POST /api/v1/system/backup/import", a.sysadmin(a.importSystem))

	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, http.StatusNotFound, "Not found.") })
	m.Handle("/", staticFiles(static))

	return a.realIP(logRequests(securityHeaders(a.limitByIP(a.sameOrigin(apiNoStore(m))))))
}

// apiNoStore keeps API responses out of every cache.
func apiNoStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// staticFiles serves the web interface, without directory listings.
// Browsers must check every file with the server before using a cached
// copy (an ETag from the file's contents makes that a quick "not
// modified"), so an update reaches everyone at their next page load
// instead of after an hour of mixing old and new scripts.
func staticFiles(static fs.FS) http.Handler {
	files := http.FileServerFS(static)
	var tags sync.Map // path -> ETag
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		info, err := fs.Stat(static, name)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		tag, ok := tags.Load(name)
		if !ok {
			data, err := fs.ReadFile(static, name)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			sum := sha256.Sum256(data)
			tag = `"` + hex.EncodeToString(sum[:16]) + `"`
			tags.Store(name, tag)
		}
		w.Header().Set("ETag", tag.(string))
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}

func (a *API) health(w http.ResponseWriter, r *http.Request) {
	if err := a.store.Ping(r.Context()); err != nil {
		fail(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	w.Write([]byte("ok"))
}

// meta tells the sign-in page what it needs before anyone signs in.
func (a *API) meta(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":    "Odrerir",
		"tagline": "By the people, for the listeners, of the artists.",
		"accents": Accents,
	})
}

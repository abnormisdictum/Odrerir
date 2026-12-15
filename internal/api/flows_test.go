package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/abnormisdictum/odrerir/internal/billing"
	"github.com/abnormisdictum/odrerir/internal/db"
	"github.com/abnormisdictum/odrerir/internal/password"
	"github.com/abnormisdictum/odrerir/internal/ratelimit"
	"github.com/abnormisdictum/odrerir/internal/secretbox"
	"github.com/abnormisdictum/odrerir/internal/settings"
	"github.com/abnormisdictum/odrerir/internal/storage"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// The tests in this file run the real handlers against a database named by
// ODRERIR_TEST_DATABASE_URL (as its owner); without it they are skipped.

const site = "https://odrerir.test"

type env struct {
	t     *testing.T
	a     *API
	h     http.Handler
	st    *store.Store
	pool  *pgxpool.Pool
	box   *secretbox.Box
	ctx   context.Context
	first bool // no system administrator existed when the test started
}

func newEnv(t *testing.T) *env {
	url := os.Getenv("ODRERIR_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set ODRERIR_TEST_DATABASE_URL to an empty PostgreSQL database to run")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(ctx, pool, "test-app-password"); err != nil {
		t.Fatal(err)
	}
	st := store.New(&db.DB{Write: pool, Read: pool})
	box, err := secretbox.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	n, err := st.CountSysadmins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a := New(Options{Store: st, Box: box, Files: &storage.Storage{}, Bootstrap: n == 0})
	if err := a.Apply(ctx, settings.Defaults(site)); err != nil {
		t.Fatal(err)
	}
	static := fstest.MapFS{"index.html": {Data: []byte("<!DOCTYPE html>")}}
	return &env{t: t, a: a, h: a.Handler(static), st: st, pool: pool, box: box, ctx: ctx, first: n == 0}
}

// call sends a same-site JSON request, signed in with cookie when it is
// not empty.
func (e *env) call(method, path, cookie, body string) *httptest.ResponseRecorder {
	return e.callFrom("", method, path, cookie, body)
}

// callFrom is call as passed on by a reverse proxy for the visitor at
// forwardedFor (empty: a direct request).
func (e *env) callFrom(forwardedFor, method, path, cookie, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if forwardedFor != "" {
		r.Header.Set("X-Forwarded-For", forwardedFor)
	}
	r.Header.Set("Origin", site)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func uniq() string { return store.NewID()[:8] }

// org makes an organization; it returns the organization and its admin.
func (e *env) org() (*store.Org, *store.User) {
	org, admin, err := e.st.CreateOrgWithAdmin(e.ctx, "org-"+uniq(), "Org", uniq()+"@example.org", "Admin")
	if err != nil {
		e.t.Fatal(err)
	}
	return org, admin
}

func (e *env) member(orgID, name string) *store.User {
	u, err := e.st.CreateUser(e.ctx, orgID, store.RoleUser, uniq()+"@example.org", name)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

// listener makes a member who may also buy and listen.
func (e *env) listener(orgID, name string) *store.User {
	u := e.member(orgID, name)
	if err := e.st.SetRoles(e.ctx, u.ID, []string{"artist", "listener"}); err != nil {
		e.t.Fatal(err)
	}
	return u
}

// sysadmin makes u a system administrator (with 2FA set up, which they
// always need).
func (e *env) sysadmin(u *store.User) *store.User {
	if _, err := e.pool.Exec(e.ctx, "UPDATE users SET is_sysadmin=true, totp_secret_enc='\\x01' WHERE id=$1", u.ID); err != nil {
		e.t.Fatal(err)
	}
	return u
}

// signIn gives u a fully signed-in session and returns its cookie value.
func (e *env) signIn(u *store.User) string {
	tok, err := e.st.CreateSession(e.ctx, u.ID, store.StageFull, false, "192.0.2.1", "test")
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

func want(t *testing.T, w *httptest.ResponseRecorder, code int, what string) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("%s: got %d %s, want %d", what, w.Code, strings.TrimSpace(w.Body.String()), code)
	}
}

func TestSignIn(t *testing.T) {
	e := newEnv(t)
	org, _ := e.org()
	u := e.member(org.ID, "Listener")
	if err := e.st.SetPassword(e.ctx, u.ID, password.Hash("correct horse battery")); err != nil {
		t.Fatal(err)
	}
	login := func(email, pw string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]string{"email": email, "password": pw})
		return e.call("POST", "/api/v1/auth/login", "", string(b))
	}

	want(t, login("nobody-"+uniq()+"@example.org", "correct horse battery"), 401, "unknown email")
	want(t, login(u.Email, "wrong password here"), 401, "wrong password")

	w := login(strings.ToUpper(u.Email), "correct horse battery")
	want(t, w, 200, "right password")
	if !strings.Contains(w.Body.String(), `"stage":"full"`) {
		t.Fatalf("stage: %s", w.Body.String())
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != cookieName || !cookies[0].HttpOnly || !cookies[0].Secure {
		t.Fatalf("cookie: %+v", cookies)
	}
	want(t, e.call("GET", "/api/v1/me", cookies[0].Value, ""), 200, "session works")

	if _, err := e.pool.Exec(e.ctx, "UPDATE organizations SET require_mfa=true WHERE id=$1", org.ID); err != nil {
		t.Fatal(err)
	}
	w = login(u.Email, "correct horse battery")
	want(t, w, 200, "org requires 2FA")
	if !strings.Contains(w.Body.String(), `"stage":"enroll"`) {
		t.Fatalf("stage with 2FA required: %s", w.Body.String())
	}

	if _, err := e.pool.Exec(e.ctx, "UPDATE organizations SET require_sso=true WHERE id=$1", org.ID); err != nil {
		t.Fatal(err)
	}
	w = login(u.Email, "correct horse battery")
	want(t, w, 403, "org requires SSO")
	if !strings.Contains(w.Body.String(), `"sso":"`+org.Slug+`"`) {
		t.Fatalf("SSO answer: %s", w.Body.String())
	}

	if _, err := e.pool.Exec(e.ctx, "UPDATE organizations SET disabled=true WHERE id=$1", org.ID); err != nil {
		t.Fatal(err)
	}
	want(t, login(u.Email, "correct horse battery"), 401, "disabled organization")

	if _, err := e.pool.Exec(e.ctx, "UPDATE organizations SET disabled=false, require_sso=false WHERE id=$1", org.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, "UPDATE users SET disabled=true WHERE id=$1", u.ID); err != nil {
		t.Fatal(err)
	}
	want(t, login(u.Email, "correct horse battery"), 401, "disabled account")
}

func TestLockoutIsPerVisitor(t *testing.T) {
	e := newEnv(t)
	e.a.authLimit = ratelimit.New(1000, time.Millisecond) // this test is about the lockout, not the rate limit
	// Every test request comes from 192.0.2.1: make it the reverse proxy.
	s := settings.Defaults(site)
	s.Proxies = []string{"192.0.2.1"}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := e.a.Apply(e.ctx, s); err != nil {
		t.Fatal(err)
	}
	org, admin := e.org()
	u := e.member(org.ID, "Listener")
	if err := e.st.SetPassword(e.ctx, u.ID, password.Hash("correct horse battery")); err != nil {
		t.Fatal(err)
	}
	login := func(from, pw string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]string{"email": u.Email, "password": pw})
		return e.callFrom(from, "POST", "/api/v1/auth/login", "", string(b))
	}
	const stranger, owner = "198.51.100.66", "203.0.113.7"
	for i := 0; i < 10; i++ {
		want(t, login(stranger, "a wrong guess here"), 401, "wrong guess")
	}
	want(t, login(stranger, "correct horse battery"), 401, "the guesser is locked out")
	want(t, login(owner, "correct horse battery"), 200, "the owner, from elsewhere, is not")
	// A stranger writing their own X-Forwarded-For entry gains nothing: the
	// proxy appends the real address, and that is the one that counts.
	want(t, login("203.0.113.7, "+stranger, "correct horse battery"), 401, "spoofed forwarded address")

	// The settings page shows what a request looks like, to help set this up.
	w := e.callFrom(owner, "GET", "/api/v1/system/server", e.signIn(e.sysadmin(admin)), "")
	want(t, w, 200, "server settings")
	if !strings.Contains(w.Body.String(), `"seen_as":"`+owner+`"`) || !strings.Contains(w.Body.String(), `"request_from":"192.0.2.1"`) {
		t.Fatalf("addresses: %s", w.Body.String())
	}

	// A new password clears every lockout.
	if err := e.st.SetPassword(e.ctx, u.ID, password.Hash("correct horse battery")); err != nil {
		t.Fatal(err)
	}
	want(t, login(stranger, "correct horse battery"), 200, "after a password reset")
}

func TestFirstSysadmin(t *testing.T) {
	e := newEnv(t)
	post := func(in map[string]string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(in)
		return e.call("POST", "/api/v1/auth/bootstrap", "", string(b))
	}
	good := map[string]string{"base_url": site, "email": uniq() + "@example.org", "name": "Root", "password": "a long enough password"}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for a, b := range good {
			m[a] = b
		}
		m[k] = v
		return m
	}
	if !e.first {
		want(t, post(good), 409, "a sysadmin already exists")
		return
	}
	want(t, post(with("base_url", "ftp://x")), 400, "bad base URL")
	want(t, post(with("email", "")), 400, "no email")
	want(t, post(with("password", "short")), 400, "short password")
	want(t, post(good), 200, "first sysadmin")
	want(t, post(with("email", uniq()+"@example.org")), 409, "second first sysadmin")
}

func TestPatchUser(t *testing.T) {
	e := newEnv(t)
	org, admin := e.org()
	u := e.member(org.ID, "Member")
	ck := e.signIn(admin)
	path := "/api/v1/orgs/" + org.ID + "/users/"

	want(t, e.call("PATCH", path+admin.ID, ck, `{"disabled":true}`), 400, "disable yourself")
	want(t, e.call("PATCH", path+u.ID, ck, `{"role":"emperor"}`), 400, "unknown admin role")
	want(t, e.call("PATCH", path+u.ID, ck, `{"roles":["emperor"]}`), 400, "unknown role")
	want(t, e.call("PATCH", path+u.ID, ck, `{"groups":["`+store.NewID()+`"]}`), 400, "unknown group")
	want(t, e.call("PATCH", path+store.NewID(), ck, `{"disabled":true}`), 404, "someone not in the org")

	w := e.call("PATCH", path+u.ID, ck, `{"roles":["listener","artist"]}`)
	want(t, w, 200, "set roles")
	if !strings.Contains(w.Body.String(), `"roles":["artist","listener"]`) {
		t.Fatalf("roles: %s", w.Body.String())
	}

	member := e.signIn(u)
	want(t, e.call("GET", "/api/v1/me", member, ""), 200, "member signed in")
	want(t, e.call("PATCH", path+u.ID, ck, `{"disabled":true}`), 200, "disable member")
	want(t, e.call("GET", "/api/v1/me", member, ""), 401, "disabled member's session")
}

func TestBuy(t *testing.T) {
	e := newEnv(t)
	org, buyer := e.org() // an org admin may use every feature
	artist := e.listener(org.ID, "Artist")
	s := billing.Default()
	s.Currency, s.TestPayments = "EUR", true
	data, _ := json.Marshal(s)
	if err := e.st.SetOrgBilling(e.ctx, org.ID, data); err != nil {
		t.Fatal(err)
	}
	var fileID string
	if err := e.pool.QueryRow(e.ctx, "INSERT INTO files (org_id, owner_id, outcome) VALUES ($1,$2,'published') RETURNING id",
		org.ID, artist.ID).Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	acct := store.PaymentAccount{ID: store.NewID(), OrgID: org.ID, OwnerID: artist.ID, Provider: "test", Label: "Test", Public: map[string]string{}}
	acct.Sealed = e.box.Seal([]byte(`{}`), sealContext(acct.ID))
	if err := e.st.CreatePaymentAccount(e.ctx, acct); err != nil {
		t.Fatal(err)
	}
	order := func(who *store.User, file string) *httptest.ResponseRecorder {
		return e.call("POST", "/api/v1/me/orders", e.signIn(who), `{"file_id":"`+file+`"}`)
	}

	want(t, order(buyer, fileID), 404, "not listed yet")
	if err := e.st.PutListing(e.ctx, store.Listing{FileID: fileID, ArtistID: artist.ID, Title: "Song", Currency: "EUR",
		Price: 100, AccountID: acct.ID, OnSale: true}, []byte{9}); err != nil {
		t.Fatal(err)
	}
	want(t, order(artist, fileID), 400, "own track")

	w := order(buyer, fileID)
	want(t, w, 200, "buy")
	var out struct{ OrderID, RedirectURL string }
	if err := json.Unmarshal(w.Body.Bytes(), &struct {
		OrderID     *string `json:"order_id"`
		RedirectURL *string `json:"redirect_url"`
	}{&out.OrderID, &out.RedirectURL}); err != nil {
		t.Fatal(err)
	}
	if out.RedirectURL != site+"/#/test-checkout/"+out.OrderID {
		t.Fatalf("checkout address: %+v", out)
	}

	s.TestPayments = false
	data, _ = json.Marshal(s)
	if err := e.st.SetOrgBilling(e.ctx, org.ID, data); err != nil {
		t.Fatal(err)
	}
	want(t, order(e.listener(org.ID, "Late"), fileID), 400, "test payments turned off")
}

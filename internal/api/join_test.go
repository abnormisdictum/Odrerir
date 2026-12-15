package api

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/abnormisdictum/odrerir/internal/billing"
	"github.com/abnormisdictum/odrerir/internal/store"
)

func TestJoin(t *testing.T) {
	e := newEnv(t)
	org, admin := e.org()
	path := "/api/v1/auth/join/" + org.Slug
	email := uniq() + "@example.org"
	form := `{"email":"` + email + `","name":"Lis","password":"correct horse battery"}`

	want(t, e.call("GET", path, "", ""), 404, "closed by default")
	want(t, e.call("POST", path, "", form), 404, "sign-up while closed")
	want(t, e.call("PATCH", "/api/v1/orgs/"+org.ID, e.signIn(admin), `{"open_registration":true}`), 200, "admin opens sign-ups")
	want(t, e.call("GET", path, "", ""), 200, "open")
	want(t, e.call("POST", path, "", `{"email":"`+email+`","name":"Lis","password":"short"}`), 400, "short password")
	want(t, e.call("POST", path, "", form), 200, "sign up")

	u, err := e.st.UserByEmail(e.ctx, email)
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != store.RoleUser || u.OrgID == nil || *u.OrgID != org.ID || !slices.Equal(u.Roles, []string{"listener"}) {
		t.Fatalf("new account: role %q roles %v", u.Role, u.Roles)
	}
	want(t, e.call("POST", "/api/v1/auth/login", "", `{"email":"`+email+`","password":"correct horse battery"}`), 200, "sign in")

	// Signing up again with a taken email says nothing and changes nothing.
	want(t, e.call("POST", path, "", `{"email":"`+email+`","name":"Eve","password":"another long password"}`), 200, "taken email")
	want(t, e.call("POST", "/api/v1/auth/login", "", `{"email":"`+email+`","password":"another long password"}`), 401, "taken email's password unchanged")

	want(t, e.call("PATCH", "/api/v1/orgs/"+org.ID, e.signIn(admin), `{"open_registration":false}`), 200, "admin closes sign-ups")
	want(t, e.call("GET", path, "", ""), 404, "closed again")
}

func TestOnSaleNeedsTrackKey(t *testing.T) {
	e := newEnv(t)
	org, _ := e.org()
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
	ck := e.signIn(artist)
	listing := func(onSale, key string) string {
		return `{"title":"Song","price":"1.00","account_id":"` + acct.ID + `","on_sale":` + onSale + key + `}`
	}
	want(t, e.call("PUT", "/api/v1/me/tracks/"+fileID, ck, listing("true", "")), 400, "on sale with no key for buyers")
	want(t, e.call("PUT", "/api/v1/me/tracks/"+fileID, ck, listing("false", "")), 200, "off sale with no key")
	want(t, e.call("PUT", "/api/v1/me/tracks/"+fileID, ck, listing("true", `,"service_key":"AQID"`)), 400, "a key that does not open")
	want(t, e.call("PUT", "/api/v1/me/tracks/"+fileID+"/service-key", ck, `{"service_key":"AQID"}`), 404, "old separate route")
}

package sso

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// fakeIdP is a minimal OpenID Connect provider for tests.
func fakeIdP(t *testing.T, nonce *string) *httptest.Server {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	signer, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": srv.URL, "authorization_endpoint": srv.URL + "/auth", "token_endpoint": srv.URL + "/token",
			"jwks_uri": srv.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("code") != "good-code" || r.Form.Get("code_verifier") == "" {
			http.Error(w, `{"error":"invalid_grant"}`, 400)
			return
		}
		claims := map[string]any{
			"iss": srv.URL, "sub": "user-123", "aud": "client-1", "exp": time.Now().Add(time.Minute).Unix(),
			"iat": time.Now().Unix(), "nonce": *nonce, "email": "ann@example.org", "email_verified": true, "name": "Ann",
		}
		idt, _ := jwt.Signed(signer).Claims(claims).Serialize()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": idt, "expires_in": 60})
	})
	srv = httptest.NewTLSServer(mux)
	return srv
}

func TestFlow(t *testing.T) {
	nonce := "n-1"
	idp := fakeIdP(t, &nonce)
	defer idp.Close()
	c := New("https://odrerir.test/api/v1/auth/sso/callback")
	c.http = idp.Client() // the real client refuses loopback addresses
	cfg := Config{Issuer: idp.URL, ClientID: "client-1", ClientSecret: "s"}
	ctx := context.Background()

	to, err := c.AuthURL(ctx, cfg, "state-1", nonce, "verifier-verifier-verifier-verifier-1234567")
	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.Parse(to)
	if q.Query().Get("code_challenge_method") != "S256" || q.Query().Get("nonce") != nonce || q.Query().Get("state") != "state-1" {
		t.Fatalf("auth URL missing PKCE, nonce or state: %s", to)
	}

	id, err := c.Exchange(ctx, cfg, "good-code", nonce, "verifier-verifier-verifier-verifier-1234567")
	if err != nil {
		t.Fatal(err)
	}
	if id.Subject != "user-123" || id.Email != "ann@example.org" || !id.EmailVerified {
		t.Fatalf("identity %+v", id)
	}

	if _, err := c.Exchange(ctx, cfg, "good-code", "other-nonce", "verifier-verifier-verifier-verifier-1234567"); err == nil {
		t.Fatal("nonce mismatch accepted")
	}
	if _, err := c.Exchange(ctx, Config{Issuer: idp.URL, ClientID: "other-client"}, "good-code", nonce, "v"); err == nil {
		t.Fatal("token for another client accepted")
	}
}

func TestRealClientRefusesLoopback(t *testing.T) {
	nonce := ""
	idp := fakeIdP(t, &nonce)
	defer idp.Close()
	if err := New("https://x/cb").Check(context.Background(), idp.URL); err == nil {
		t.Fatal("discovery on a loopback address was allowed")
	}
}

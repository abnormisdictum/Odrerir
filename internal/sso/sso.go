// Package sso signs users in through an organization's OpenID Connect
// identity provider (Microsoft Entra ID, Google Workspace, Okta, Keycloak...),
// using the authorization code flow with PKCE, state and nonce.
//
// The identity provider signs its ID tokens with RSA or ECDSA keys we do not
// control; there is no post-quantum option for this yet.
package sso

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/abnormisdictum/odrerir/internal/safehttp"
)

// Config is one identity provider.
type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
}

// Identity is what the provider tells us about the user.
type Identity struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
}

// Client talks to identity providers.
type Client struct {
	redirectURL atomic.Pointer[string]
	http        *http.Client

	mu        sync.Mutex
	providers map[string]cached // by issuer
}

type cached struct {
	p  *oidc.Provider
	at time.Time
}

// New returns a client; redirectURL is this server's callback address.
func New(redirectURL string) *Client {
	c := &Client{http: safehttp.Client(), providers: map[string]cached{}}
	c.SetRedirectURL(redirectURL)
	return c
}

// SetRedirectURL changes the callback address (when the server's web
// address changes).
func (c *Client) SetRedirectURL(u string) { c.redirectURL.Store(&u) }

func (c *Client) ctx(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, c.http)
}

// provider fetches (and caches for an hour) the provider's discovery document.
func (c *Client) provider(ctx context.Context, issuer string) (*oidc.Provider, error) {
	c.mu.Lock()
	e, ok := c.providers[issuer]
	c.mu.Unlock()
	if ok && time.Since(e.at) < time.Hour {
		return e.p, nil
	}
	p, err := oidc.NewProvider(c.ctx(ctx), issuer)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.providers[issuer] = cached{p: p, at: time.Now()}
	c.mu.Unlock()
	return p, nil
}

func (c *Client) oauth(p *oidc.Provider, cfg Config) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  *c.redirectURL.Load(),
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}
}

// Check confirms the issuer answers with a valid discovery document.
func (c *Client) Check(ctx context.Context, issuer string) error {
	_, err := c.provider(ctx, issuer)
	return err
}

// AuthURL returns the provider address to send the browser to.
func (c *Client) AuthURL(ctx context.Context, cfg Config, state, nonce, verifier string) (string, error) {
	p, err := c.provider(ctx, cfg.Issuer)
	if err != nil {
		return "", err
	}
	return c.oauth(p, cfg).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), nil
}

// Exchange trades the code for tokens and verifies the ID token's
// signature, issuer, audience, expiry and nonce.
func (c *Client) Exchange(ctx context.Context, cfg Config, code, nonce, verifier string) (*Identity, error) {
	p, err := c.provider(ctx, cfg.Issuer)
	if err != nil {
		return nil, err
	}
	tok, err := c.oauth(p, cfg).Exchange(c.ctx(ctx), code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, err
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return nil, errors.New("sso: no id_token in response")
	}
	idt, err := p.Verifier(&oidc.Config{ClientID: cfg.ClientID}).Verify(c.ctx(ctx), raw)
	if err != nil {
		return nil, err
	}
	if idt.Nonce != nonce {
		return nil, errors.New("sso: nonce mismatch")
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified any    `json:"email_verified"` // some providers send "true"
		Name          string `json:"name"`
	}
	if err := idt.Claims(&claims); err != nil {
		return nil, err
	}
	return &Identity{
		Subject:       idt.Subject,
		Email:         claims.Email,
		EmailVerified: claims.EmailVerified == true || claims.EmailVerified == "true",
		Name:          claims.Name,
	}, nil
}

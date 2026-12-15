package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/abnormisdictum/odrerir/internal/sso"
	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/token"
)

// stateCookie ties the SSO round trip to the browser that started it. It
// must be SameSite=Lax: the provider redirects back from another site.
const stateCookie = "__Host-odrerir-sso"

func ssoContext(orgID string) string { return "sso-secret:" + orgID }

// ssoFail sends the browser back to the sign-in page with a generic error.
func (a *API) ssoFail(w http.ResponseWriter, r *http.Request, why string, err error) {
	slog.Warn("sso sign-in failed", "why", why, "err", err)
	http.Redirect(w, r, "/#/login?error=sso", http.StatusSeeOther)
}

// providerConfig loads and unseals an organization's enabled provider.
func (a *API) providerConfig(ctx context.Context, orgID string) (*sso.Config, error) {
	p, err := a.store.SSOProviderFor(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if !p.Enabled {
		return nil, store.ErrNotFound
	}
	secret, err := a.box.Open(p.ClientSecretEnc, ssoContext(orgID))
	if err != nil {
		return nil, err
	}
	return &sso.Config{Issuer: p.Issuer, ClientID: p.ClientID, ClientSecret: string(secret)}, nil
}

// ssoStart sends the browser to the organization's identity provider.
func (a *API) ssoStart(w http.ResponseWriter, r *http.Request) {
	if !a.authLimit.Allow(clientKey(r)) {
		fail(w, http.StatusTooManyRequests, "Too many sign-in attempts. Please wait a minute.")
		return
	}
	org, err := a.store.OrgBySlug(r.Context(), r.PathValue("slug"))
	if err != nil || org.Disabled {
		a.ssoFail(w, r, "unknown org", err)
		return
	}
	cfg, err := a.providerConfig(r.Context(), org.ID)
	if err != nil {
		a.ssoFail(w, r, "no provider", err)
		return
	}
	state, nonce, verifier := token.New(), token.New(), oauth2.GenerateVerifier()
	if err := a.store.CreateSSOState(r.Context(), state, store.SSOState{OrgID: org.ID, Nonce: nonce, Verifier: verifier}); err != nil {
		a.ssoFail(w, r, "store state", err)
		return
	}
	to, err := a.sso.AuthURL(r.Context(), *cfg, state, nonce, verifier)
	if err != nil {
		a.ssoFail(w, r, "discovery", err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: state, Path: "/", Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// ssoCallback finishes an SSO sign-in.
func (a *API) ssoCallback(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: "", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	q := r.URL.Query()
	ck, err := r.Cookie(stateCookie)
	if err != nil || q.Get("state") == "" || ck.Value != q.Get("state") {
		a.ssoFail(w, r, "state mismatch", err)
		return
	}
	st, err := a.store.ConsumeSSOState(r.Context(), q.Get("state"))
	if err != nil {
		a.ssoFail(w, r, "unknown state", err)
		return
	}
	cfg, err := a.providerConfig(r.Context(), st.OrgID)
	if err != nil {
		a.ssoFail(w, r, "no provider", err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	id, err := a.sso.Exchange(ctx, *cfg, q.Get("code"), st.Nonce, st.Verifier)
	if err != nil {
		a.ssoFail(w, r, "exchange", err)
		return
	}
	u, err := a.ssoUser(r.Context(), st.OrgID, id)
	if err != nil {
		a.ssoFail(w, r, "account", err)
		return
	}
	org, err := a.store.OrgByID(r.Context(), st.OrgID)
	if err != nil || org.Disabled || u.Disabled {
		a.ssoFail(w, r, "disabled", err)
		return
	}
	if !a.startSession(w, r, u, store.StageFull, true) {
		return
	}
	http.Redirect(w, r, "/#/", http.StatusSeeOther)
}

// ssoUser finds the account for an identity: first by the provider's
// subject, then by verified email within the same organization (linking
// it), and otherwise creates a new member account.
func (a *API) ssoUser(ctx context.Context, orgID string, id *sso.Identity) (*store.User, error) {
	u, err := a.store.UserBySSO(ctx, orgID, id.Subject)
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		return u, err // LinkSSO never links a system administrator
	}
	email := normEmail(id.Email)
	if email == "" || !id.EmailVerified {
		return nil, errors.New("sso: provider gave no verified email")
	}
	u, err = a.store.UserByEmail(ctx, email)
	switch {
	case err == nil && u.Sysadmin:
		return nil, errors.New("sso: system administrators sign in with a password and 2FA")
	case err == nil && u.OrgID != nil && *u.OrgID == orgID:
		if err := a.store.LinkSSO(ctx, orgID, u.ID, id.Subject); err != nil {
			return nil, err
		}
		return u, nil
	case err == nil:
		return nil, errors.New("sso: email belongs to an account outside this organization")
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	name, _ := cleanName(id.Name, false)
	u, err = a.store.CreateUser(ctx, orgID, store.RoleUser, email, name)
	if err != nil {
		return nil, err
	}
	return u, a.store.LinkSSO(ctx, orgID, u.ID, id.Subject)
}

func (a *API) getSSO(w http.ResponseWriter, r *http.Request, c *store.Context) {
	p, err := a.store.SSOProviderFor(r.Context(), r.PathValue("org"))
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false, "redirect_url": a.ssoRedirectURL()})
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": true, "provider": p,
		"redirect_url": a.ssoRedirectURL()})
}

// putSSO saves the identity provider. The client secret is write-only:
// it is sealed at rest and never sent back.
func (a *API) putSSO(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in ssoInput
	if !decode(w, r, &in) {
		return
	}
	if err := a.saveSSO(r, c, r.PathValue("org"), in); err != nil {
		failErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ssoInput is an organization's identity provider settings.
type ssoInput struct {
	Issuer       string `json:"issuer" yaml:"issuer"`
	ClientID     string `json:"client_id" yaml:"client_id"`
	ClientSecret string `json:"client_secret" yaml:"-"` // empty keeps the stored one
	Enabled      bool   `json:"enabled" yaml:"enabled"`
}

// saveSSO checks and saves an organization's identity provider.
func (a *API) saveSSO(r *http.Request, c *store.Context, orgID string, in ssoInput) error {
	in.Issuer = strings.TrimRight(strings.TrimSpace(in.Issuer), "/")
	u, err := url.Parse(in.Issuer)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(in.Issuer) > 500 ||
		in.ClientID == "" || len(in.ClientID) > 500 || len(in.ClientSecret) > 2000 {
		return userError("Enter the provider's https:// issuer address, client ID and client secret.")
	}
	var sealed []byte
	if in.ClientSecret != "" {
		sealed = a.box.Seal([]byte(in.ClientSecret), ssoContext(orgID))
	} else if _, err := a.store.SSOProviderFor(r.Context(), orgID); err != nil {
		return userError("Enter the client secret.")
	}
	if in.Enabled {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := a.sso.Check(ctx, in.Issuer); err != nil {
			slog.Warn("sso discovery failed", "issuer", in.Issuer, "err", err)
			return userError("Could not reach the provider's discovery document at that issuer address.")
		}
	}
	if !in.Enabled {
		org, err := a.store.OrgByID(r.Context(), orgID)
		if err == nil && org.RequireSSO {
			return userError("Turn off \"require single sign-on\" before disabling the provider.")
		}
	}
	if err := a.store.PutSSOProvider(r.Context(), orgID, in.Issuer, in.ClientID, sealed, in.Enabled); err != nil {
		return err
	}
	a.audit(r, &orgID, &c.User.ID, "sso.updated", in.Issuer)
	return nil
}

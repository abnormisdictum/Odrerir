package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/abnormisdictum/odrerir/internal/auth"
	"github.com/abnormisdictum/odrerir/internal/password"
	"github.com/abnormisdictum/odrerir/internal/settings"
	"github.com/abnormisdictum/odrerir/internal/store"
)

const badLogin = "The email or password is wrong, or the account is locked for a while."

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !a.authLimit.Allow(clientIP(r)) {
		fail(w, http.StatusTooManyRequests, "Too many sign-in attempts. Please wait a minute.")
		return
	}
	var in struct{ Email, Password string }
	if !decode(w, r, &in) {
		return
	}
	email := normEmail(in.Email)
	u, err := a.store.UserByEmail(r.Context(), email)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !u.HasPassword) {
		password.VerifyDummy(in.Password) // same timing as a real check
		fail(w, http.StatusUnauthorized, badLogin)
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	if u.LockedUntil != nil && u.LockedUntil.After(time.Now()) {
		password.VerifyDummy(in.Password)
		a.audit(r, u.OrgID, &u.ID, "login.locked", u.Email)
		fail(w, http.StatusUnauthorized, badLogin)
		return
	}
	ok, err := password.Verify(in.Password, u.PasswordHash)
	if err != nil || !ok {
		a.store.RecordLoginFailure(r.Context(), u.ID)
		a.audit(r, u.OrgID, &u.ID, "login.failure", u.Email)
		fail(w, http.StatusUnauthorized, badLogin)
		return
	}
	a.store.ResetLoginFailures(r.Context(), u.ID)
	if u.Disabled {
		fail(w, http.StatusUnauthorized, badLogin)
		return
	}

	// Policies come from the organization and system settings.
	pc := &store.Context{User: *u}
	if u.OrgID != nil {
		org, err := a.store.OrgByID(r.Context(), *u.OrgID)
		if err != nil {
			internal(w, r, err)
			return
		}
		if org.Disabled && !u.Sysadmin {
			fail(w, http.StatusUnauthorized, badLogin)
			return
		}
		pc.OrgRequireMFA, pc.OrgRequireSSO = org.RequireMFA, org.RequireSSO
		if auth.SSORequired(pc) {
			// The password was right, so saying this reveals nothing new.
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "Your organization requires single sign-on.", "sso": org.Slug})
			return
		}
	}
	sys, err := a.store.GetSystemSettings(r.Context())
	if err != nil {
		internal(w, r, err)
		return
	}
	pc.SysRequireMFA = sys.RequireMFA
	stage := auth.StageAfterPassword(u.HasMFA, auth.MFARequired(pc))
	a.startSession(w, r, u, stage, false)
}

// startSession creates a session in stage and sets the cookie.
func (a *API) startSession(w http.ResponseWriter, r *http.Request, u *store.User, stage string, viaSSO bool) bool {
	tok, err := a.store.CreateSession(r.Context(), u.ID, stage, viaSSO, clientIP(r), r.UserAgent())
	if err != nil {
		internal(w, r, err)
		return false
	}
	a.setCookie(w, tok)
	if stage == store.StageFull {
		a.audit(r, u.OrgID, &u.ID, "login.success", "")
	}
	if !viaSSO {
		writeJSON(w, http.StatusOK, map[string]string{"stage": stage})
	}
	return true
}

// promote moves the caller's session to stage under a new cookie.
func (a *API) promote(w http.ResponseWriter, r *http.Request, c *store.Context, stage string) bool {
	tok, err := a.store.PromoteSession(r.Context(), c.Session.ID, stage)
	if err != nil {
		internal(w, r, err)
		return false
	}
	a.setCookie(w, tok)
	return true
}

func (a *API) logout(w http.ResponseWriter, r *http.Request, c *store.Context) {
	a.store.DeleteSession(r.Context(), c.User.ID, c.Session.ID)
	a.clearCookie(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// setupPassword sets a password from a one-time link.
func (a *API) setupPassword(w http.ResponseWriter, r *http.Request) {
	if !a.authLimit.Allow(clientIP(r)) {
		fail(w, http.StatusTooManyRequests, "Too many attempts. Please wait a minute.")
		return
	}
	var in struct{ Token, Password string }
	if !decode(w, r, &in) {
		return
	}
	if err := password.CheckPolicy(in.Password); err != nil {
		fail(w, http.StatusBadRequest, "The password must be 12 to 256 characters long.")
		return
	}
	id, err := a.store.ConsumeSetupToken(r.Context(), in.Token)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusBadRequest, "This link has expired or was already used. Ask your administrator for a new one.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	if err := a.store.SetPassword(r.Context(), id, password.Hash(in.Password)); err != nil {
		internal(w, r, err)
		return
	}
	a.store.DeleteUserSessions(r.Context(), id, "")
	u, _ := a.store.UserByID(r.Context(), id)
	if u != nil {
		a.audit(r, u.OrgID, &u.ID, "password.set", "")
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) bootstrapStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"needed": a.bootstrap.Load()})
}

// createFirstSysadmin sets a new server's base URL and creates its first
// system administrator.
func (a *API) createFirstSysadmin(w http.ResponseWriter, r *http.Request) {
	if !a.authLimit.Allow(clientIP(r)) {
		fail(w, http.StatusTooManyRequests, "Too many attempts. Please wait a minute.")
		return
	}
	var in struct {
		BaseURL               string `json:"base_url"`
		Email, Name, Password string
	}
	if !decode(w, r, &in) {
		return
	}
	// The person chose: whoever opens a new server first creates the first
	// system administrator, with no setup code. The database allows only one
	// first administrator, so two people racing cannot both get one.
	if !a.bootstrap.Load() {
		fail(w, http.StatusConflict, "A system administrator already exists.")
		return
	}
	server := settings.Defaults(in.BaseURL)
	if err := server.Validate(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	email := normEmail(in.Email)
	name, okName := cleanName(in.Name, true)
	if email == "" || !okName {
		fail(w, http.StatusBadRequest, "Enter a valid email address and name.")
		return
	}
	if password.CheckPolicy(in.Password) != nil {
		fail(w, http.StatusBadRequest, "The password must be 12 to 256 characters long.")
		return
	}
	u, err := a.store.CreateFirstSysadmin(r.Context(), email, name, password.Hash(in.Password))
	if errors.Is(err, store.ErrConflict) {
		a.endBootstrap()
		fail(w, http.StatusConflict, "A system administrator already exists.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.endBootstrap()
	a.audit(r, nil, &u.ID, "bootstrap.sysadmin", u.Email)
	// Only the person who created the administrator sets the base URL.
	if err := a.store.SetServerSettings(r.Context(), a.box, server); err != nil {
		internal(w, r, err)
		return
	}
	if err := a.Apply(r.Context(), server); err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, nil, &u.ID, "server.settings", server.PublicURL)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) endBootstrap() {
	a.bootstrap.Store(false)
}

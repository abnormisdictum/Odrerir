package api

import (
	"errors"
	"net/http"

	"github.com/abnormisdictum/odrerir/internal/auth"
	"github.com/abnormisdictum/odrerir/internal/password"
	"github.com/abnormisdictum/odrerir/internal/settings"
	"github.com/abnormisdictum/odrerir/internal/store"
)

const badLogin = "The email or password is wrong, or the account is locked for a while."

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !a.authLimit.Allow(clientKey(r)) {
		fail(w, http.StatusTooManyRequests, "Too many sign-in attempts. Please wait a minute.")
		return
	}
	var in struct{ Email, Password string }
	if !decode(w, r, &in) {
		return
	}
	u, err := a.checkPassword(r, normEmail(in.Email), in.Password)
	if err != nil {
		failLogin(w, r, err)
		return
	}
	stage, ssoSlug, err := a.stageAfterPassword(r, u)
	if err != nil {
		failLogin(w, r, err)
		return
	}
	if ssoSlug != "" {
		// The password was right, so saying this reveals nothing new.
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "Your organization requires single sign-on.", "sso": ssoSlug})
		return
	}
	a.startSession(w, r, u, stage, false)
}

// errBadLogin is any sign-in refusal that must not say why.
var errBadLogin = errors.New("bad login")

// failLogin answers errBadLogin with the one vague message, and anything
// else as an internal error.
func failLogin(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errBadLogin) {
		fail(w, http.StatusUnauthorized, badLogin)
		return
	}
	internal(w, r, err)
}

// checkPassword returns the account if the password is right and the
// account may sign in. Ten wrong passwords lock out only the visitor who
// typed them (their address, or IPv6 /64), so nobody else can lock
// someone out by guessing. Every refusal is errBadLogin and takes about as
// long as a real password check, so it reveals nothing.
func (a *API) checkPassword(r *http.Request, email, pw string) (*store.User, error) {
	u, err := a.store.UserByEmail(r.Context(), email)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !u.HasPassword) {
		password.VerifyDummy(pw) // same timing as a real check
		return nil, errBadLogin
	} else if err != nil {
		return nil, err
	}
	source := clientKey(r)
	locked, err := a.store.LoginLocked(r.Context(), u.ID, source)
	if err != nil {
		return nil, err
	}
	if locked {
		password.VerifyDummy(pw)
		a.audit(r, u.OrgID, &u.ID, "login.locked", u.Email)
		return nil, errBadLogin
	}
	if ok, err := password.Verify(pw, u.PasswordHash); err != nil || !ok {
		a.store.RecordLoginFailure(r.Context(), u.ID, source)
		a.audit(r, u.OrgID, &u.ID, "login.failure", u.Email)
		return nil, errBadLogin
	}
	a.store.ResetLoginFailures(r.Context(), u.ID, source)
	if u.Disabled {
		return nil, errBadLogin
	}
	return u, nil
}

// stageAfterPassword applies the organization's and the system's sign-in
// policies to someone whose password was right. It returns the stage the
// new session starts in, or the organization's short name when it
// requires single sign-on instead.
func (a *API) stageAfterPassword(r *http.Request, u *store.User) (stage, ssoSlug string, err error) {
	pc := &store.Context{User: *u}
	if u.OrgID != nil {
		org, err := a.store.OrgByID(r.Context(), *u.OrgID)
		if err != nil {
			return "", "", err
		}
		if org.Disabled && !u.Sysadmin {
			return "", "", errBadLogin
		}
		pc.OrgRequireMFA, pc.OrgRequireSSO = org.RequireMFA, org.RequireSSO
		if auth.SSORequired(pc) {
			return "", org.Slug, nil
		}
	}
	sys, err := a.store.GetSystemSettings(r.Context())
	if err != nil {
		return "", "", err
	}
	pc.SysRequireMFA = sys.RequireMFA
	return auth.StageAfterPassword(u.HasMFA, auth.MFARequired(pc)), "", nil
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
	if !a.authLimit.Allow(clientKey(r)) {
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

// firstSysadmin is what the welcome page sends.
type firstSysadmin struct {
	BaseURL               string `json:"base_url"`
	Email, Name, Password string
}

// check validates the welcome page's answers and returns the server
// settings for the base URL. The email and name come back cleaned.
func (in *firstSysadmin) check() (settings.Server, error) {
	server := settings.Defaults(in.BaseURL)
	if err := server.Validate(); err != nil {
		return server, userError(err.Error())
	}
	in.Email = normEmail(in.Email)
	name, ok := cleanName(in.Name, true)
	if in.Email == "" || !ok {
		return server, userError("Enter a valid email address and name.")
	}
	in.Name = name
	if password.CheckPolicy(in.Password) != nil {
		return server, userError("The password must be 12 to 256 characters long.")
	}
	return server, nil
}

// createFirstSysadmin sets a new server's base URL and creates its first
// system administrator.
func (a *API) createFirstSysadmin(w http.ResponseWriter, r *http.Request) {
	if !a.authLimit.Allow(clientKey(r)) {
		fail(w, http.StatusTooManyRequests, "Too many attempts. Please wait a minute.")
		return
	}
	var in firstSysadmin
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
	server, err := in.check()
	if err != nil {
		failErr(w, r, err)
		return
	}
	u, err := a.store.CreateFirstSysadmin(r.Context(), in.Email, in.Name, password.Hash(in.Password))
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
	if err := a.applyServer(r, server); err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, nil, &u.ID, "server.settings", server.PublicURL)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) endBootstrap() {
	a.bootstrap.Store(false)
}

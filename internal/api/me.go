package api

import (
	"errors"
	"net/http"

	"github.com/abnormisdictum/odrerir/internal/auth"
	"github.com/abnormisdictum/odrerir/internal/password"
	"github.com/abnormisdictum/odrerir/internal/store"
)

func (a *API) getMe(w http.ResponseWriter, r *http.Request, c *store.Context) {
	writeJSON(w, http.StatusOK, map[string]any{
		"user":         c.User,
		"org_name":     c.OrgName,
		"stage":        c.Session.Stage,
		"mfa_required": auth.MFARequired(c),
		"via_sso":      c.Session.ViaSSO,
		"features":     features(c), // what the caller may use in their organization
		// Which guided setups this person still has to go through.
		"setup": map[string]bool{
			"user":   !c.User.SetupDone,
			"org":    c.User.Role == store.RoleOrgAdmin && !c.OrgSetupDone,
			"system": auth.IsSysadmin(c) && !c.SysSetupDone,
		},
	})
}

// finishSetup records that the caller finished a guided setup: their own,
// their organization's (org admins) or the platform's (system admins).
func (a *API) finishSetup(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var err error
	switch r.PathValue("what") {
	case "user":
		err = a.store.SetUserSetupDone(r.Context(), c.User.ID)
	case "org":
		if c.User.Role != store.RoleOrgAdmin || c.User.OrgID == nil {
			fail(w, http.StatusForbidden, "Only an organization admin can finish the organization's setup.")
			return
		}
		err = a.store.SetOrgSetupDone(r.Context(), *c.User.OrgID)
	case "system":
		if !auth.IsSysadmin(c) {
			fail(w, http.StatusForbidden, "Only a system administrator can finish the platform setup.")
			return
		}
		err = a.store.SetSystemSetupDone(r.Context())
	default:
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "setup.done."+r.PathValue("what"), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) patchMe(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Name   *string
		Theme  *string
		Accent *string
	}
	if !decode(w, r, &in) {
		return
	}
	name, theme, accent := c.User.Name, c.User.Theme, c.User.Accent
	if in.Name != nil {
		var ok bool
		if name, ok = cleanName(*in.Name, false); !ok {
			fail(w, http.StatusBadRequest, "The name is too long.")
			return
		}
	}
	if in.Theme != nil {
		theme = *in.Theme
	}
	if in.Accent != nil {
		accent = *in.Accent
	}
	if !validTheme(theme) || !validAccent(accent) {
		fail(w, http.StatusBadRequest, "Unknown theme or accent colour.")
		return
	}
	if err := a.store.SetProfile(r.Context(), c.User.ID, name, theme, accent); err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "theme": theme, "accent": accent})
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request, c *store.Context) {
	if !a.authLimit.Allow(clientKey(r)) {
		fail(w, http.StatusTooManyRequests, "Too many attempts. Please wait a minute.")
		return
	}
	var in struct{ Current, New string }
	if !decode(w, r, &in) {
		return
	}
	u, err := a.store.UserByID(r.Context(), c.User.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	if !u.HasPassword {
		fail(w, http.StatusBadRequest, "Your account signs in with single sign-on and has no password here.")
		return
	}
	if ok, _ := password.Verify(in.Current, u.PasswordHash); !ok {
		fail(w, http.StatusUnauthorized, "The current password is wrong.")
		return
	}
	if password.CheckPolicy(in.New) != nil {
		fail(w, http.StatusBadRequest, "The new password must be 12 to 256 characters long.")
		return
	}
	if err := a.store.SetPassword(r.Context(), u.ID, password.Hash(in.New)); err != nil {
		internal(w, r, err)
		return
	}
	a.store.DeleteUserSessions(r.Context(), u.ID, c.Session.ID)
	a.audit(r, u.OrgID, &u.ID, "password.changed", "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) listSessions(w http.ResponseWriter, r *http.Request, c *store.Context) {
	list, err := a.store.ListSessions(r.Context(), c.User.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list, "current": c.Session.ID})
}

func (a *API) deleteSession(w http.ResponseWriter, r *http.Request, c *store.Context) {
	err := a.store.DeleteSession(r.Context(), c.User.ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, c.User.OrgID, &c.User.ID, "session.revoked", "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

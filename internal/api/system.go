package api

import (
	"errors"
	"net/http"

	"github.com/abnormisdictum/odrerir/internal/auth"
	"github.com/abnormisdictum/odrerir/internal/store"
)

func (a *API) listOrgs(w http.ResponseWriter, r *http.Request, c *store.Context) {
	orgs, err := a.store.ListOrgs(r.Context())
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"orgs": orgs})
}

// createOrg adds an organization with its first administrator.
func (a *API) createOrg(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Slug, Name string
		AdminEmail string `json:"admin_email"`
		AdminName  string `json:"admin_name"`
	}
	if !decode(w, r, &in) {
		return
	}
	name, okName := cleanName(in.Name, true)
	adminName, okAdmin := cleanName(in.AdminName, false)
	email := normEmail(in.AdminEmail)
	if !validSlug(in.Slug) || !okName || !okAdmin || email == "" {
		fail(w, http.StatusBadRequest, "Enter a short name (2 to 63 lower-case letters, digits or dashes), a name and the admin's email.")
		return
	}
	org, admin, err := a.store.CreateOrgWithAdmin(r.Context(), in.Slug, name, email, adminName)
	if errors.Is(err, store.ErrConflict) {
		fail(w, http.StatusConflict, "That short name or admin email is already in use.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &org.ID, &c.User.ID, "org.created", org.Slug)
	a.ensureBuckets(r, org.ID)
	tok, err := a.store.CreateSetupToken(r.Context(), admin.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"org": org, "admin": admin, "setup_url": a.setupURL(tok)})
}

func (a *API) setOrgDisabled(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct{ Disabled bool }
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("org")
	if err := a.store.SetOrgDisabled(r.Context(), id, in.Disabled); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &id, &c.User.ID, map[bool]string{true: "org.disabled", false: "org.enabled"}[in.Disabled], "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) getSystemSettings(w http.ResponseWriter, r *http.Request, c *store.Context) {
	s, err := a.store.GetSystemSettings(r.Context())
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (a *API) putSystemSettings(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in store.SystemSettings
	if !decode(w, r, &in) {
		return
	}
	if err := a.saveSystemPolicy(r, c, in); err != nil {
		failErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

// saveSystemPolicy checks and saves the platform policies.
func (a *API) saveSystemPolicy(r *http.Request, c *store.Context, in store.SystemSettings) error {
	before, err := a.store.GetSystemSettings(r.Context())
	if err != nil {
		return err
	}
	if in.ReplicateAll && !before.ReplicateAll && !a.storage.HasBackup() {
		return userError("Choose a backup store (Server settings) before requiring backup copies.")
	}
	if err := a.store.SetSystemSettings(r.Context(), in); err != nil {
		return err
	}
	if in.ReplicateAll && !before.ReplicateAll {
		orgs, err := a.store.ListOrgs(r.Context())
		if err != nil {
			return err
		}
		for _, o := range orgs {
			a.queueFullSync(r, o.ID)
		}
	}
	a.audit(r, nil, &c.User.ID, "system.settings", "")
	return nil
}

func (a *API) listSysadmins(w http.ResponseWriter, r *http.Request, c *store.Context) {
	users, err := a.store.ListSysadmins(r.Context())
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (a *API) createSysadmin(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct{ Email, Name string }
	if !decode(w, r, &in) {
		return
	}
	email := normEmail(in.Email)
	name, ok := cleanName(in.Name, false)
	if email == "" || !ok {
		fail(w, http.StatusBadRequest, "Enter a valid email address and name.")
		return
	}
	u, err := a.store.CreateSysadmin(r.Context(), email, name)
	if errors.Is(err, store.ErrConflict) {
		fail(w, http.StatusConflict, "An account with this email already exists.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, nil, &c.User.ID, "sysadmin.created", email)
	a.respondWithSetupLink(w, r, u)
}

func (a *API) patchSysadmin(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct{ Disabled bool }
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if id == c.User.ID {
		fail(w, http.StatusBadRequest, "You cannot disable yourself.")
		return
	}
	if err := a.store.SetSysadminDisabled(r.Context(), id, in.Disabled); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	if in.Disabled {
		a.store.DeleteUserSessions(r.Context(), id, "")
	}
	a.audit(r, nil, &c.User.ID, "sysadmin.updated", id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) systemAudit(w http.ResponseWriter, r *http.Request, c *store.Context) {
	events, err := a.store.ListAudit(r.Context(), nil, 200)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

// setMembership puts a system administrator into an organization (with
// a role there) or, with an empty org_id, takes them out of it.
func (a *API) setMembership(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		OrgID string `json:"org_id"`
		Role  string
	}
	if !decode(w, r, &in) {
		return
	}
	var orgID *string
	target := "none"
	if in.OrgID != "" {
		if !auth.ValidOrgRole(in.Role) {
			fail(w, http.StatusBadRequest, "Choose a role in the organization.")
			return
		}
		org, err := a.store.OrgByID(r.Context(), in.OrgID)
		if err != nil {
			fail(w, http.StatusBadRequest, "That organization does not exist.")
			return
		}
		orgID, target = &org.ID, org.Slug+" as "+in.Role
	}
	id := r.PathValue("id")
	if err := a.store.SetMembership(r.Context(), id, orgID, in.Role); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, orgID, &c.User.ID, "sysadmin.membership", target)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

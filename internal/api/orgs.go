package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/abnormisdictum/odrerir/internal/auth"
	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/workflow"
)

// setupURL is the link a new user opens to choose a password. The token
// is in the fragment (#), which browsers never send to the server or in
// Referer headers, so it stays out of logs.
func (a *API) setupURL(tok string) string { return a.publicURL() + "/#/setup/" + tok }

func (a *API) getOrg(w http.ResponseWriter, r *http.Request, c *store.Context) {
	org, err := a.store.OrgByID(r.Context(), r.PathValue("org"))
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	sys, err := a.store.GetSystemSettings(r.Context())
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"org": org,
		// What the settings page needs to explain the replication choice.
		"backup_available":    a.storage.HasBackup(),
		"replicate_by_system": sys.ReplicateAll,
	})
}

// orgPolicy is a change to an organization's name and policies; nil
// fields stay as they are.
type orgPolicy struct {
	Name       *string `json:"name" yaml:"name"`
	RequireMFA *bool   `json:"require_mfa" yaml:"require_mfa"`
	RequireSSO *bool   `json:"require_sso" yaml:"require_sso"`
	Replicate  *bool   `json:"replicate" yaml:"replicate"`
	OpenJoin   *bool   `json:"open_registration" yaml:"open_registration"`
}

// patchOrg changes the name and the force-2FA / force-SSO policies.
func (a *API) patchOrg(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in orgPolicy
	if !decode(w, r, &in) {
		return
	}
	org, err := a.store.OrgByID(r.Context(), r.PathValue("org"))
	if err != nil {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	if err := a.saveOrgPolicy(r, c, org, in); err != nil {
		failErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, org)
}

// saveOrgPolicy checks and saves an organization policy change.
func (a *API) saveOrgPolicy(r *http.Request, c *store.Context, org *store.Org, in orgPolicy) error {
	if in.Name != nil {
		var ok bool
		if org.Name, ok = cleanName(*in.Name, true); !ok {
			return userError("Enter a name of up to 200 characters.")
		}
	}
	if in.RequireMFA != nil {
		org.RequireMFA = *in.RequireMFA
	}
	if in.RequireSSO != nil {
		org.RequireSSO = *in.RequireSSO
	}
	if in.OpenJoin != nil {
		org.OpenJoin = *in.OpenJoin
	}
	wasReplicated := org.Replicate
	if in.Replicate != nil {
		org.Replicate = *in.Replicate
	}
	if org.Replicate && !wasReplicated && !a.storage.HasBackup() {
		return userError("No backup store is set up yet. Ask a system administrator.")
	}
	if org.RequireSSO {
		p, err := a.store.SSOProviderFor(r.Context(), org.ID)
		if err != nil || !p.Enabled {
			return userError("Set up and enable single sign-on before requiring it.")
		}
		if !auth.IsSysadmin(c) && !c.Session.ViaSSO {
			// Prove SSO works for you before locking passwords out.
			return userError("Sign in once with single sign-on before requiring it, so you know it works.")
		}
	}
	if err := a.store.UpdateOrg(r.Context(), org); err != nil {
		return err
	}
	if org.Replicate && !wasReplicated {
		a.queueFullSync(r, org.ID)
	}
	a.audit(r, &org.ID, &c.User.ID, "org.updated", org.Slug)
	return nil
}

func (a *API) listUsers(w http.ResponseWriter, r *http.Request, c *store.Context) {
	users, err := a.store.ListUsers(r.Context(), r.PathValue("org"))
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

// createUser adds an account to the organization and returns a set-password link.
func (a *API) createUser(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Email, Name, Role string
		Roles             []string
	}
	if !decode(w, r, &in) {
		return
	}
	orgID := r.PathValue("org")
	email := normEmail(in.Email)
	name, okName := cleanName(in.Name, false)
	if email == "" || !okName || !auth.ValidOrgRole(in.Role) || !validRoles(in.Roles) {
		fail(w, http.StatusBadRequest, "Enter a valid email address, name and role.")
		return
	}
	u, err := a.store.CreateUser(r.Context(), orgID, in.Role, email, name)
	if errors.Is(err, store.ErrConflict) {
		fail(w, http.StatusConflict, "An account with this email already exists.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	if in.Roles != nil { // otherwise the member starts as a listener
		if err := a.store.SetRoles(r.Context(), u.ID, in.Roles); err != nil {
			internal(w, r, err)
			return
		}
		u.Roles = slices.Sorted(slices.Values(in.Roles))
	}
	a.audit(r, &orgID, &c.User.ID, "user.created", email+" as "+in.Role+" "+strings.Join(in.Roles, ","))
	a.respondWithSetupLink(w, r, u)
}

func (a *API) respondWithSetupLink(w http.ResponseWriter, r *http.Request, u *store.User) {
	tok, err := a.store.CreateSetupToken(r.Context(), u.ID)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "setup_url": a.setupURL(tok)})
}

// userPatch is a change to a member; nil fields stay as they are.
type userPatch struct {
	Role     *string
	Roles    *[]string
	Groups   *[]string
	Disabled *bool
}

// patchUser changes a member's role or disables them.
func (a *API) patchUser(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in userPatch
	if !decode(w, r, &in) {
		return
	}
	orgID, id := r.PathValue("org"), r.PathValue("id")
	if id == c.User.ID && (in.Role != nil || in.Disabled != nil) {
		fail(w, http.StatusBadRequest, "You cannot change your own admin role or disable yourself.")
		return
	}
	u, err := a.store.UserInOrg(r.Context(), orgID, id)
	if err != nil {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	if !auth.CanManageUser(c, u) {
		fail(w, http.StatusForbidden, "Only a system administrator can change a system administrator.")
		return
	}
	if err := a.checkUserPatch(r, orgID, in); err != nil {
		failErr(w, r, err)
		return
	}
	if err := a.applyUserPatch(r, u, in); err != nil {
		internal(w, r, err)
		return
	}
	if u.Disabled {
		a.store.DeleteUserSessions(r.Context(), id, "")
	}
	a.audit(r, &orgID, &c.User.ID, "user.updated", u.Email)
	writeJSON(w, http.StatusOK, u)
}

// checkUserPatch refuses unknown roles and groups.
func (a *API) checkUserPatch(r *http.Request, orgID string, in userPatch) error {
	if in.Role != nil && !auth.ValidOrgRole(*in.Role) {
		return userError("Unknown role.")
	}
	if in.Roles != nil && !validRoles(*in.Roles) {
		return userError("Unknown role.")
	}
	if in.Groups != nil && !a.validGroupIDs(r, orgID, *in.Groups) {
		return userError("Unknown group.")
	}
	return nil
}

// applyUserPatch saves a checked change and updates u to match.
func (a *API) applyUserPatch(r *http.Request, u *store.User, in userPatch) error {
	if in.Role != nil {
		u.Role = *in.Role
	}
	if in.Disabled != nil {
		u.Disabled = *in.Disabled
	}
	if err := a.store.UpdateUser(r.Context(), *u.OrgID, u.ID, u.Role, u.Disabled); err != nil {
		return err
	}
	if in.Roles != nil {
		if err := a.store.SetRoles(r.Context(), u.ID, *in.Roles); err != nil {
			return err
		}
		u.Roles = slices.Sorted(slices.Values(*in.Roles))
	}
	if in.Groups != nil {
		if err := a.store.SetGroups(r.Context(), u.ID, *in.Groups); err != nil {
			return err
		}
		u.Groups = slices.Sorted(slices.Values(*in.Groups))
	}
	return nil
}

// resetPassword signs the user out everywhere and makes a new set-password link.
func (a *API) resetPassword(w http.ResponseWriter, r *http.Request, c *store.Context) {
	orgID := r.PathValue("org")
	u, err := a.store.UserInOrg(r.Context(), orgID, r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	if !auth.CanManageUser(c, u) {
		fail(w, http.StatusForbidden, "Only a system administrator can change a system administrator.")
		return
	}
	a.store.DeleteUserSessions(r.Context(), u.ID, "")
	a.audit(r, &orgID, &c.User.ID, "user.reset_password", u.Email)
	a.respondWithSetupLink(w, r, u)
}

// resetMFA removes a member's two-factor authentication (lost phone).
func (a *API) resetMFA(w http.ResponseWriter, r *http.Request, c *store.Context) {
	orgID := r.PathValue("org")
	u, err := a.store.UserInOrg(r.Context(), orgID, r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	if !auth.CanManageUser(c, u) {
		fail(w, http.StatusForbidden, "Only a system administrator can change a system administrator.")
		return
	}
	if err := a.store.ClearTOTP(r.Context(), u.ID); err != nil {
		internal(w, r, err)
		return
	}
	a.store.DeleteUserSessions(r.Context(), u.ID, "")
	a.audit(r, &orgID, &c.User.ID, "user.reset_mfa", u.Email)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) orgAudit(w http.ResponseWriter, r *http.Request, c *store.Context) {
	org := r.PathValue("org")
	events, err := a.store.ListAudit(r.Context(), &org, 200)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

// validRoles checks a list of member roles: known, each at most once.
func validRoles(roles []string) bool {
	seen := map[string]bool{}
	for _, r := range roles {
		if !workflow.ValidRole(r) || seen[r] {
			return false
		}
		seen[r] = true
	}
	return true
}

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/abnormisdictum/odrerir/internal/auth"
	"github.com/abnormisdictum/odrerir/internal/permissions"
	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/workflow"
)

// grantsOf returns the caller's organization's permissions.
func grantsOf(c *store.Context) permissions.Grants {
	g, err := permissions.Parse(c.OrgGrants)
	if err != nil {
		return permissions.Default()
	}
	return g
}

// groupsOf is everything a member is in: their roles and own groups.
func groupsOf(u *store.User) []string { return permissions.Groups(u.Roles, u.Groups) }

// can reports whether the caller may use a feature in their organization:
// one of their groups allows it and none denies it. Admins may use every
// feature.
func can(c *store.Context, feature string) bool {
	if c.User.OrgID == nil {
		return false
	}
	return c.User.Role == store.RoleOrgAdmin || grantsOf(c).Has(groupsOf(&c.User), feature)
}

// features lists what the caller may use, for the interface.
func features(c *store.Context) []string {
	out := []string{}
	for _, f := range permissions.Features {
		if can(c, f.ID) {
			out = append(out, f.ID)
		}
	}
	return out
}

// orgFeature allows the {org} in the path to those who manage it, and to
// its members who may use the feature.
func (a *API) orgFeature(feature string, h handler) http.Handler {
	return a.full(func(w http.ResponseWriter, r *http.Request, c *store.Context) {
		org := r.PathValue("org")
		member := c.User.OrgID != nil && *c.User.OrgID == org
		if !auth.CanManageOrg(c, org) && !(member && can(c, feature)) {
			fail(w, http.StatusNotFound, "Not found.")
			return
		}
		h(w, r, c)
	})
}

// orgGrants loads an organization's permissions.
func (a *API) orgGrants(r *http.Request, orgID string) (permissions.Grants, error) {
	data, err := a.store.OrgGrants(r.Context(), orgID)
	if err != nil {
		return nil, err
	}
	g, err := permissions.Parse(data)
	if err != nil {
		return permissions.Default(), nil
	}
	return g, nil
}

// groupInfo is a group as the permissions page shows it.
type groupInfo struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Members     int    `json:"members"`
	BuiltIn     bool   `json:"built_in"`
	ID          string `json:"id,omitempty"`
}

var roleNames = map[string][2]string{
	workflow.RoleArtist:    {"Artists", "Upload music."},
	workflow.RoleEditor:    {"Editors", "Review uploads at editor steps of the workflow."},
	workflow.RoleModerator: {"Moderators", "Review uploads at moderation steps of the workflow."},
	workflow.RoleListener:  {"Listeners", "Buy and listen to published music."},
	workflow.RoleBot:       {"Bots", "Automated accounts (coming later)."},
}

// allGroups lists the built-in roles, then the organization's own groups.
func (a *API) allGroups(r *http.Request, orgID string) ([]groupInfo, error) {
	counts, err := a.store.RoleCounts(r.Context(), orgID)
	if err != nil {
		return nil, err
	}
	own, err := a.store.ListGroups(r.Context(), orgID)
	if err != nil {
		return nil, err
	}
	out := []groupInfo{}
	for _, role := range workflow.Roles {
		out = append(out, groupInfo{Key: role, Name: roleNames[role][0], Description: roleNames[role][1], Members: counts[role], BuiltIn: true})
	}
	for _, g := range own {
		out = append(out, groupInfo{Key: permissions.GroupKey(g.ID), ID: g.ID, Name: g.Name, Description: g.Description, Members: g.Members})
	}
	return out, nil
}

func (a *API) getPermissions(w http.ResponseWriter, r *http.Request, c *store.Context) {
	orgID := r.PathValue("org")
	g, err := a.orgGrants(r, orgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	groups, err := a.allGroups(r, orgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"grants": g.Clean(), "features": permissions.Features, "groups": groups, "defaults": permissions.Default().Clean(),
	})
}

func (a *API) putPermissions(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in struct {
		Grants permissions.Grants `json:"grants"`
	}
	if !decodeMax(w, r, &in, 64<<10) {
		return
	}
	if err := a.savePermissions(r, c, r.PathValue("org"), in.Grants); err != nil {
		failErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": in.Grants.Clean()})
}

// savePermissions checks the groups exist and stores the permissions.
func (a *API) savePermissions(r *http.Request, c *store.Context, orgID string, g permissions.Grants) error {
	groups, err := a.allGroups(r, orgID)
	if err != nil {
		return err
	}
	known := func(key string) bool {
		return slices.ContainsFunc(groups, func(x groupInfo) bool { return x.Key == key })
	}
	if err := g.Validate(known); err != nil {
		return userError(err.Error())
	}
	data, _ := json.Marshal(g.Clean())
	if err := a.store.SetOrgGrants(r.Context(), orgID, data); err != nil {
		return err
	}
	a.audit(r, &orgID, &c.User.ID, "permissions.saved", "")
	return nil
}

// --- The organization's own groups ---

type groupInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (in *groupInput) clean() error {
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if in.Name == "" || len([]rune(in.Name)) > 60 || len([]rune(in.Description)) > 300 {
		return userError("A group needs a name of up to 60 characters, and a description of up to 300.")
	}
	if _, clash := roleNames[strings.ToLower(in.Name)]; clash || slices.ContainsFunc(workflow.Roles, func(r string) bool {
		return strings.EqualFold(roleNames[r][0], in.Name)
	}) {
		return userError("That name is taken by a built-in group.")
	}
	return nil
}

func (a *API) createGroup(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in groupInput
	if !decode(w, r, &in) {
		return
	}
	if err := in.clean(); err != nil {
		failErr(w, r, err)
		return
	}
	orgID := r.PathValue("org")
	g, err := a.store.CreateGroup(r.Context(), orgID, in.Name, in.Description)
	if errors.Is(err, store.ErrConflict) {
		fail(w, http.StatusConflict, "A group with this name already exists.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &orgID, &c.User.ID, "group.created", g.Name)
	writeJSON(w, http.StatusOK, g)
}

func (a *API) patchGroup(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in groupInput
	if !decode(w, r, &in) {
		return
	}
	if err := in.clean(); err != nil {
		failErr(w, r, err)
		return
	}
	orgID := r.PathValue("org")
	err := a.store.UpdateGroup(r.Context(), orgID, r.PathValue("id"), in.Name, in.Description)
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if errors.Is(err, store.ErrConflict) {
		fail(w, http.StatusConflict, "A group with this name already exists.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &orgID, &c.User.ID, "group.updated", in.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// deleteGroup removes a group, its memberships and its permissions.
func (a *API) deleteGroup(w http.ResponseWriter, r *http.Request, c *store.Context) {
	orgID, id := r.PathValue("org"), r.PathValue("id")
	g, err := a.orgGrants(r, orgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	if err := a.store.DeleteGroup(r.Context(), orgID, id); errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "Not found.")
		return
	} else if err != nil {
		internal(w, r, err)
		return
	}
	data, _ := json.Marshal(g.Without(permissions.GroupKey(id)))
	if err := a.store.SetOrgGrants(r.Context(), orgID, data); err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &orgID, &c.User.ID, "group.deleted", id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// validGroupIDs checks a member's own groups all belong to the organization.
func (a *API) validGroupIDs(r *http.Request, orgID string, ids []string) bool {
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return false
		}
		seen[id] = true
	}
	n, err := a.store.GroupsExist(r.Context(), orgID, ids)
	return err == nil && n == len(ids)
}

// --- What a member may do, and why not ---

// accessLine is one feature for one member, with where a denial comes from.
type accessLine struct {
	permissions.Decision
	Name     string   `json:"name"`
	Admin    bool     `json:"admin"`     // allowed because they are an admin
	DeniedIn []string `json:"denied_in"` // names of the groups that deny it
	Reason   string   `json:"reason"`    // for those who manage members: where to fix it
}

// userAccess explains, feature by feature, what a member may use. Only
// those who manage the organization's members can call it, because the
// reasons name groups and settings.
func (a *API) userAccess(w http.ResponseWriter, r *http.Request, c *store.Context) {
	orgID := r.PathValue("org")
	u, err := a.store.UserInOrg(r.Context(), orgID, r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	g, err := a.orgGrants(r, orgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	groups, err := a.allGroups(r, orgID)
	if err != nil {
		internal(w, r, err)
		return
	}
	out := make([]accessLine, 0, len(permissions.Features))
	for _, f := range permissions.Features {
		out = append(out, explain(g.Decide(groupsOf(u), f.ID), f.Name, u.Role == store.RoleOrgAdmin, groups))
	}
	writeJSON(w, http.StatusOK, map[string]any{"access": out})
}

func explain(d permissions.Decision, name string, admin bool, groups []groupInfo) accessLine {
	line := accessLine{Decision: d, Name: name, Admin: admin, DeniedIn: []string{}}
	nameOf := func(key string) string {
		if i := slices.IndexFunc(groups, func(x groupInfo) bool { return x.Key == key }); i >= 0 {
			return groups[i].Name
		}
		return key
	}
	for _, k := range d.DeniedBy {
		line.DeniedIn = append(line.DeniedIn, nameOf(k))
	}
	switch {
	case admin:
		line.Allowed = true
		line.Reason = "Allowed because they are an admin of this organization."
	case len(d.DeniedBy) > 0 && len(d.AllowedBy) > 0:
		line.Reason = "Restricted by the group " + strings.Join(line.DeniedIn, ", ") + ", which denies it even though another of their groups allows it. Change it on the Permissions page, or take them out of that group."
	case len(d.DeniedBy) > 0:
		line.Reason = "Denied by the group " + strings.Join(line.DeniedIn, ", ") + ". Change it on the Permissions page, or take them out of that group."
	case !d.Allowed:
		line.Reason = "None of their groups allows it. Add them to a group that does (People page), or allow it for one of their groups (Permissions page)."
	}
	return line
}

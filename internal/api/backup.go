package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/abnormisdictum/odrerir/internal/backup"
	"github.com/abnormisdictum/odrerir/internal/billing"
	"github.com/abnormisdictum/odrerir/internal/permissions"
	"github.com/abnormisdictum/odrerir/internal/settings"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// exportRequest asks for a settings backup; secrets are included, sealed,
// only when a passphrase is given.
type exportRequest struct {
	Passphrase string `json:"passphrase"`
}

// importRequest carries a backup file and its passphrase, if any.
type importRequest struct {
	File       string `json:"file"`
	Passphrase string `json:"passphrase"`
}

func checkPassphrase(p string) error {
	if p != "" && len(p) < backup.MinPassphrase {
		return userError(fmt.Sprintf("Use a passphrase of at least %d characters, or none.", backup.MinPassphrase))
	}
	return nil
}

// sendBackup sends a backup file as a download.
func sendBackup(w http.ResponseWriter, name string, data []byte) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.yaml"`, name, time.Now().UTC().Format("2006-01-02")))
	w.Write(data)
}

// orgBackup describes one organization, collecting its SSO secret.
func (a *API) orgBackup(r *http.Request, o store.Org, sec *backup.Secrets) (backup.Organization, error) {
	out := backup.Organization{Slug: o.Slug, Name: o.Name, RequireMFA: o.RequireMFA, RequireSSO: o.RequireSSO, Replicate: o.Replicate, OpenJoin: o.OpenJoin}
	if g, v, err := a.currentWorkflow(r.Context(), o.ID, false); err != nil {
		return out, err
	} else if v > 0 {
		out.Workflow = &g
	}
	if err := a.groupsBackup(r, o.ID, &out); err != nil {
		return out, err
	}
	if data, err := a.store.OrgBilling(r.Context(), o.ID); err != nil {
		return out, err
	} else if data != nil {
		b, _ := billing.Parse(data)
		out.Billing = &b
	}
	p, err := a.store.SSOProviderFor(r.Context(), o.ID)
	if errors.Is(err, store.ErrNotFound) {
		return out, nil
	} else if err != nil {
		return out, err
	}
	out.SSO = &backup.SSO{Issuer: p.Issuer, ClientID: p.ClientID, Enabled: p.Enabled}
	secret, err := a.box.Open(p.ClientSecretEnc, ssoContext(o.ID))
	if err != nil {
		return out, err
	}
	if sec.SSOSecrets == nil {
		sec.SSOSecrets = map[string]string{}
	}
	sec.SSOSecrets[o.Slug] = string(secret)
	return out, nil
}

// exportSystem makes a backup of all settings: server, platform policy and
// every organization's policy and single sign-on.
func (a *API) exportSystem(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in exportRequest
	if !decode(w, r, &in) {
		return
	}
	if err := checkPassphrase(in.Passphrase); err != nil {
		failErr(w, r, err)
		return
	}
	server, err := a.currentServer(r.Context())
	if err != nil {
		internal(w, r, err)
		return
	}
	policy, err := a.store.GetSystemSettings(r.Context())
	if err != nil {
		internal(w, r, err)
		return
	}
	orgs, err := a.store.ListOrgs(r.Context())
	if err != nil {
		internal(w, r, err)
		return
	}
	sec := backup.Secrets{TLSKeyPEM: server.TLS.KeyPEM, BackupSecretKey: server.Backup.SecretKey}
	f := backup.File{Server: server, Policy: policy}
	for _, o := range orgs {
		ob, err := a.orgBackup(r, o, &sec)
		if err != nil {
			internal(w, r, err)
			return
		}
		f.Organizations = append(f.Organizations, ob)
	}
	data, err := backup.Write(f, sec, in.Passphrase)
	if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, nil, &c.User.ID, "backup.export", fmt.Sprintf("secrets=%t", in.Passphrase != ""))
	sendBackup(w, "odrerir-settings", data)
}

// exportOrg makes a backup of one organization's settings.
func (a *API) exportOrg(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in exportRequest
	if !decode(w, r, &in) {
		return
	}
	if err := checkPassphrase(in.Passphrase); err != nil {
		failErr(w, r, err)
		return
	}
	org, err := a.store.OrgByID(r.Context(), r.PathValue("org"))
	if err != nil {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	var sec backup.Secrets
	ob, err := a.orgBackup(r, *org, &sec)
	if err != nil {
		internal(w, r, err)
		return
	}
	data, err := backup.Write(backup.File{Organizations: []backup.Organization{ob}}, sec, in.Passphrase)
	if err != nil {
		internal(w, r, err)
		return
	}
	a.audit(r, &org.ID, &c.User.ID, "backup.export", fmt.Sprintf("secrets=%t", in.Passphrase != ""))
	sendBackup(w, org.Slug+"-settings", data)
}

// groupsBackup adds an organization's own groups and its permissions, with
// own groups named by name, since their ids differ on another server.
func (a *API) groupsBackup(r *http.Request, orgID string, out *backup.Organization) error {
	groups, err := a.store.ListGroups(r.Context(), orgID)
	if err != nil {
		return err
	}
	byID := map[string]string{}
	for _, g := range groups {
		out.Groups = append(out.Groups, backup.Group{Name: g.Name, Description: g.Description})
		byID[g.ID] = g.Name
	}
	data, err := a.store.OrgGrants(r.Context(), orgID)
	if err != nil || data == nil {
		return err
	}
	g, err := permissions.Parse(data)
	if err != nil {
		return err
	}
	out.Permissions = g.Rekey(func(k string) (string, bool) {
		if id := permissions.OwnGroupID(k); id != "" {
			name, ok := byID[id]
			return backupGroupPrefix + name, ok
		}
		return k, true
	})
	return nil
}

const backupGroupPrefix = "group:"

// restoreGroups creates the backup's own groups that are missing, and
// returns its permissions with own groups named by id again.
func (a *API) restoreGroups(r *http.Request, orgID string, b backup.Organization) (permissions.Grants, error) {
	have, err := a.store.ListGroups(r.Context(), orgID)
	if err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for _, g := range have {
		ids[g.Name] = g.ID
	}
	for _, bg := range b.Groups {
		if _, ok := ids[bg.Name]; ok {
			continue
		}
		in := groupInput{Name: bg.Name, Description: bg.Description}
		if err := in.clean(); err != nil {
			return nil, err
		}
		g, err := a.store.CreateGroup(r.Context(), orgID, in.Name, in.Description)
		if err != nil {
			return nil, err
		}
		ids[g.Name] = g.ID
	}
	if b.Permissions == nil {
		return nil, nil
	}
	return b.Permissions.Rekey(func(k string) (string, bool) {
		if name, ok := strings.CutPrefix(k, backupGroupPrefix); ok {
			id, found := ids[name]
			return permissions.GroupKey(id), found
		}
		return k, true
	}), nil
}

// restoreOrg applies one organization's settings from a backup: single
// sign-on first, so a policy that requires it can be applied.
func (a *API) restoreOrg(r *http.Request, c *store.Context, org *store.Org, b backup.Organization, sec *backup.Secrets) error {
	if b.SSO != nil {
		in := ssoInput{Issuer: b.SSO.Issuer, ClientID: b.SSO.ClientID, ClientSecret: sec.SSOSecrets[b.Slug], Enabled: b.SSO.Enabled}
		if err := a.saveSSO(r, c, org.ID, in); err != nil {
			return err
		}
	}
	if err := a.saveOrgPolicy(r, c, org, orgPolicy{Name: &b.Name, RequireMFA: &b.RequireMFA, RequireSSO: &b.RequireSSO, Replicate: &b.Replicate, OpenJoin: &b.OpenJoin}); err != nil {
		return err
	}
	grants, err := a.restoreGroups(r, org.ID, b)
	if err != nil {
		return err
	}
	if grants != nil {
		if err := a.savePermissions(r, c, org.ID, grants); err != nil {
			return err
		}
	}
	if b.Billing != nil {
		if err := a.saveBilling(r, c, org.ID, *b.Billing); err != nil {
			return err
		}
	}
	if b.Workflow == nil {
		return nil
	}
	data, _ := json.Marshal(b.Workflow)
	if cur, _, err := a.currentWorkflow(r.Context(), org.ID, false); err == nil {
		if same, _ := json.Marshal(cur); string(same) == string(data) {
			return nil // unchanged: no new version
		}
	}
	_, err = a.saveWorkflow(r, c, org.ID, data, nil)
	return err
}

// importSystem restores settings from a system backup. Parts are applied in
// order (server, policy, organizations) with the same checks as the
// settings pages; it stops at the first problem and says what was applied.
// Organizations are matched by short name; ones that do not exist here are
// listed, not created, because a backup holds no accounts.
func (a *API) importSystem(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in importRequest
	if !decodeMax(w, r, &in, 2*backup.MaxSize) {
		return
	}
	var server settings.Server
	var policy store.SystemSettings
	f, sec, err := backup.Read([]byte(in.File), &server, &policy, in.Passphrase)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	applied, skipped := []string{}, []string{}
	stop := func(part string, err error) {
		var ue userError
		if errors.As(err, &ue) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": part + ": " + string(ue), "applied": applied})
			return
		}
		internal(w, r, err)
	}
	if f.Server != nil {
		server.TLS.KeyPEM, server.Backup.SecretKey = sec.TLSKeyPEM, sec.BackupSecretKey
		old, err := a.currentServer(r.Context())
		if err == nil {
			err = a.saveServer(r, c, old, server)
		}
		if err != nil {
			stop("Server settings", err)
			return
		}
		applied = append(applied, "Server settings")
	}
	if f.Policy != nil {
		if err := a.saveSystemPolicy(r, c, policy); err != nil {
			stop("Security policy", err)
			return
		}
		applied = append(applied, "Security policy")
	}
	for _, b := range f.Organizations {
		org, err := a.store.OrgBySlug(r.Context(), b.Slug)
		if errors.Is(err, store.ErrNotFound) {
			skipped = append(skipped, b.Slug)
			continue
		} else if err != nil {
			internal(w, r, err)
			return
		}
		if err := a.restoreOrg(r, c, org, b, sec); err != nil {
			stop("Organization "+b.Slug, err)
			return
		}
		applied = append(applied, "Organization "+b.Slug)
	}
	a.audit(r, nil, &c.User.ID, "backup.import", fmt.Sprintf("%d parts", len(applied)))
	writeJSON(w, http.StatusOK, map[string]any{"applied": applied, "skipped": skipped})
}

// importOrg restores one organization's settings, from an organization
// backup (or the matching part of a system backup).
func (a *API) importOrg(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in importRequest
	if !decodeMax(w, r, &in, 2*backup.MaxSize) {
		return
	}
	f, sec, err := backup.Read([]byte(in.File), nil, nil, in.Passphrase)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	org, err := a.store.OrgByID(r.Context(), r.PathValue("org"))
	if err != nil {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	var b *backup.Organization
	for i := range f.Organizations {
		if len(f.Organizations) == 1 || f.Organizations[i].Slug == org.Slug {
			b = &f.Organizations[i]
		}
	}
	if b == nil {
		fail(w, http.StatusBadRequest, "The backup has no settings for this organization.")
		return
	}
	if b.Slug != org.Slug && sec.SSOSecrets[b.Slug] != "" {
		sec.SSOSecrets[org.Slug] = sec.SSOSecrets[b.Slug]
	}
	b.Slug = org.Slug
	if err := a.restoreOrg(r, c, org, *b, sec); err != nil {
		failErr(w, r, err)
		return
	}
	a.audit(r, &org.ID, &c.User.ID, "backup.import", org.Slug)
	writeJSON(w, http.StatusOK, map[string]any{"applied": []string{"Organization " + org.Slug}})
}

// Package permissions says which groups may use which features in an
// organization. Groups are the built-in roles (artist, editor, moderator,
// listener, bot) and the organization's own groups. For each feature a
// group allows it, denies it, or has no say.
//
// Least privilege: a person may use a feature only if at least one of
// their groups allows it and none denies it. A deny anywhere wins.
// Admins may always use every feature (they can change the rules anyway).
package permissions

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/abnormisdictum/odrerir/internal/workflow"
)

// Features.
const (
	Upload    = "upload"     // upload music into one's own folder
	RunsView  = "runs_view"  // see every workflow run of the organization
	RunsRerun = "runs_rerun" // rerun failed or returned workflow runs
	Listen    = "listen"     // listen to published music (with the store)
	Buy       = "buy"        // buy music in the organization's store
	Sell      = "sell"       // sell one's own published music
	Books     = "books"      // see all sales and the books, record fee payments, refund
)

// A group's say on a feature.
const (
	Allow = "allow"
	Deny  = "deny"
)

// Feature describes one feature for the settings page.
type Feature struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Features lists every feature, in the order the page shows them.
var Features = []Feature{
	{Upload, "Upload music", "Upload files into their own encrypted folder. They then go through the upload workflow."},
	{RunsView, "See workflow runs", "See every upload's workflow run in this organization, with each step's result and reason."},
	{RunsRerun, "Rerun workflows", "Rerun a failed or returned workflow run, after its problem is fixed."},
	{Listen, "Listen to published music", "Play the tracks they bought, streamed and decrypted on their own device."},
	{Buy, "Buy music", "Buy tracks in the store. They pay on their payment provider's own page."},
	{Sell, "Sell music", "Connect their own payment provider account and put their published tracks on sale."},
	{Books, "Sales and books", "See every sale and the books, record platform fees artists paid, and refund sales."},
}

// FeatureName is a feature's display name.
func FeatureName(id string) string {
	for _, f := range Features {
		if f.ID == id {
			return f.Name
		}
	}
	return id
}

// GroupPrefix marks an organization's own group in a group key; built-in
// roles are their own keys ("artist").
const GroupPrefix = "g:"

// GroupKey is the key of an organization's own group.
func GroupKey(id string) string { return GroupPrefix + id }

// Grants maps feature -> group key -> allow or deny. A missing group has
// no say.
type Grants map[string]map[string]string

// Default is what an organization starts with.
func Default() Grants {
	return Grants{
		Upload:    {workflow.RoleArtist: Allow},
		RunsView:  {workflow.RoleEditor: Allow, workflow.RoleModerator: Allow},
		RunsRerun: {workflow.RoleModerator: Allow},
		Listen:    {workflow.RoleListener: Allow},
		Buy:       {workflow.RoleListener: Allow},
		Sell:      {workflow.RoleArtist: Allow},
		Books:     {},
	}
}

// Parse reads saved grants; nil or empty data means the defaults. Group
// keys are checked by Validate.
func Parse(data []byte) (Grants, error) {
	if len(data) == 0 {
		return Default(), nil
	}
	var g Grants
	if err := json.Unmarshal(data, &g); err != nil {
		return nil, errors.New("The permissions are not valid.")
	}
	return g, nil
}

// Validate checks every feature, group and value. knownGroup says whether
// a group key exists in the organization.
func (g Grants) Validate(knownGroup func(string) bool) error {
	for f, says := range g {
		if !slices.ContainsFunc(Features, func(x Feature) bool { return x.ID == f }) {
			return errors.New("Unknown feature.")
		}
		for key, v := range says {
			if !knownGroup(key) {
				return errors.New("Unknown group.")
			}
			if v != Allow && v != Deny {
				return errors.New("Each group allows, denies or has no say.")
			}
		}
	}
	return nil
}

// IsRoleKey reports whether a group key is a built-in role.
func IsRoleKey(key string) bool { return workflow.ValidRole(key) }

// Clean returns the grants with every feature present, so saved settings
// compare and read well.
func (g Grants) Clean() Grants {
	out := Grants{}
	for _, f := range Features {
		out[f.ID] = map[string]string{}
		maps.Copy(out[f.ID], g[f.ID])
	}
	return out
}

// Without drops a group from every feature (when the group is deleted).
func (g Grants) Without(key string) Grants {
	out := g.Clean()
	for _, says := range out {
		delete(says, key)
	}
	return out
}

// Rekey renames every group key with rename; keys it rejects are dropped.
// Backups use it to name own groups by name instead of by id.
func (g Grants) Rekey(rename func(key string) (string, bool)) Grants {
	out := Grants{}
	for f, says := range g.Clean() {
		out[f] = map[string]string{}
		for k, v := range says {
			if nk, ok := rename(k); ok {
				out[f][nk] = v
			}
		}
	}
	return out
}

// Decision is whether someone may use a feature, and if not, why.
type Decision struct {
	Feature   string   `json:"feature"`
	Allowed   bool     `json:"allowed"`
	AllowedBy []string `json:"allowed_by"` // group keys that allow it
	DeniedBy  []string `json:"denied_by"`  // group keys that deny it
}

// Decide works out a feature for someone in these groups (role keys and
// own-group keys).
func (g Grants) Decide(groups []string, feature string) Decision {
	d := Decision{Feature: feature, AllowedBy: []string{}, DeniedBy: []string{}}
	for _, key := range groups {
		switch g[feature][key] {
		case Allow:
			d.AllowedBy = append(d.AllowedBy, key)
		case Deny:
			d.DeniedBy = append(d.DeniedBy, key)
		}
	}
	d.Allowed = len(d.AllowedBy) > 0 && len(d.DeniedBy) == 0
	return d
}

// Has reports whether someone in these groups may use a feature.
func (g Grants) Has(groups []string, feature string) bool { return g.Decide(groups, feature).Allowed }

// For lists the features someone in these groups may use.
func (g Grants) For(groups []string) []string {
	out := []string{}
	for _, f := range Features {
		if g.Has(groups, f.ID) {
			out = append(out, f.ID)
		}
	}
	return out
}

// Groups returns a member's group keys: their roles and their own groups.
func Groups(roles, ownGroups []string) []string {
	out := slices.Clone(roles)
	for _, id := range ownGroups {
		out = append(out, GroupKey(id))
	}
	return out
}

// OwnGroupID returns the id inside an own-group key, or "".
func OwnGroupID(key string) string {
	id, ok := strings.CutPrefix(key, GroupPrefix)
	if !ok {
		return ""
	}
	return id
}

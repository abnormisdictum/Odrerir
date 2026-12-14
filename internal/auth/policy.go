// Package auth holds the sign-in rules: who must use two-factor
// authentication, who must use SSO, and who may manage what.
package auth

import (
	"github.com/abnormisdictum/odrerir/internal/store"
)

// MFARequired reports whether the caller must have two-factor
// authentication. System administrators always must.
func MFARequired(c *store.Context) bool {
	return c.User.Sysadmin || c.SysRequireMFA || c.OrgRequireMFA
}

// SSORequired reports whether the caller must sign in through their
// organization's identity provider. It never applies to system
// administrators, so they can always repair a broken SSO setup.
func SSORequired(c *store.Context) bool {
	return !c.User.Sysadmin && c.OrgRequireSSO
}

// EffectiveStage returns the stage a session really has, applying policies
// that may have changed since sign-in. It returns "" when the session must
// end (account or organization disabled, or SSO now required). A disabled
// organization does not lock out a system administrator who belongs to it.
func EffectiveStage(c *store.Context) string {
	if c.User.Disabled || (c.OrgDisabled && !c.User.Sysadmin) {
		return ""
	}
	if SSORequired(c) && !c.Session.ViaSSO {
		return ""
	}
	if c.Session.Stage == store.StageFull && !c.Session.ViaSSO && MFARequired(c) && !c.User.HasMFA {
		return store.StageEnroll
	}
	return c.Session.Stage
}

// StageAfterPassword returns the stage a password sign-in starts in.
func StageAfterPassword(hasMFA, mfaRequired bool) string {
	switch {
	case hasMFA:
		return store.StageMFA
	case mfaRequired:
		return store.StageEnroll
	default:
		return store.StageFull
	}
}

// IsSysadmin reports whether the caller is a system administrator.
func IsSysadmin(c *store.Context) bool { return c.User.Sysadmin }

// CanManageOrg reports whether the caller may administer orgID.
func CanManageOrg(c *store.Context, orgID string) bool {
	if IsSysadmin(c) {
		return true
	}
	return c.User.Role == store.RoleOrgAdmin && c.User.OrgID != nil && *c.User.OrgID == orgID
}

// ValidOrgRole reports whether role can be given to an organization member.
func ValidOrgRole(role string) bool { return role == store.RoleOrgAdmin || role == store.RoleUser }

// CanManageUser reports whether the caller may change target, a member of
// an organization the caller manages. Only system administrators may change
// another system administrator, so an organization admin cannot take over
// a platform account by resetting its password.
func CanManageUser(c *store.Context, target *store.User) bool {
	return IsSysadmin(c) || !target.Sysadmin
}

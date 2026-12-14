package auth

import (
	"testing"

	"github.com/abnormisdictum/odrerir/internal/store"
)

func ctx(role string, mut func(*store.Context)) *store.Context {
	org := "org-1"
	c := &store.Context{}
	if role == "sysadmin" {
		c.User.Sysadmin = true
	} else {
		c.User.Role = role
		c.User.OrgID = &org
	}
	c.Session.Stage = store.StageFull
	if mut != nil {
		mut(c)
	}
	return c
}

func TestSysadminAlwaysNeedsMFA(t *testing.T) {
	if !MFARequired(ctx("sysadmin", nil)) {
		t.Fatal("sysadmin without MFA requirement")
	}
	if MFARequired(ctx(store.RoleUser, nil)) {
		t.Fatal("user needs MFA with no policy")
	}
}

func TestForcedMFAMovesSessionToEnroll(t *testing.T) {
	c := ctx(store.RoleUser, func(c *store.Context) { c.OrgRequireMFA = true })
	if got := EffectiveStage(c); got != store.StageEnroll {
		t.Fatalf("got %q", got)
	}
	c.User.HasMFA = true
	if got := EffectiveStage(c); got != store.StageFull {
		t.Fatalf("got %q", got)
	}
}

func TestForcedSSOEndsPasswordSessions(t *testing.T) {
	c := ctx(store.RoleOrgAdmin, func(c *store.Context) { c.OrgRequireSSO = true })
	if EffectiveStage(c) != "" {
		t.Fatal("password session survived forced SSO")
	}
	c.Session.ViaSSO = true
	if EffectiveStage(c) != store.StageFull {
		t.Fatal("SSO session refused")
	}
	if SSORequired(ctx("sysadmin", func(c *store.Context) { c.OrgRequireSSO = true })) {
		t.Fatal("sysadmin forced to SSO")
	}
}

func TestDisabledEndsSession(t *testing.T) {
	if EffectiveStage(ctx(store.RoleUser, func(c *store.Context) { c.User.Disabled = true })) != "" {
		t.Fatal("disabled user kept session")
	}
	if EffectiveStage(ctx(store.RoleUser, func(c *store.Context) { c.OrgDisabled = true })) != "" {
		t.Fatal("disabled org kept session")
	}
}

func TestCanManageOrg(t *testing.T) {
	if !CanManageOrg(ctx(store.RoleOrgAdmin, nil), "org-1") {
		t.Fatal("org admin refused own org")
	}
	if CanManageOrg(ctx(store.RoleOrgAdmin, nil), "org-2") {
		t.Fatal("org admin allowed other org")
	}
	if CanManageOrg(ctx(store.RoleUser, nil), "org-1") {
		t.Fatal("plain user allowed")
	}
	if !CanManageOrg(ctx("sysadmin", nil), "org-2") {
		t.Fatal("sysadmin refused")
	}
}

func TestSysadminMemberKeepsPlatformRights(t *testing.T) {
	c := ctx(store.RoleUser, func(c *store.Context) { c.User.Sysadmin = true; c.OrgRequireSSO = true })
	if !IsSysadmin(c) || !MFARequired(c) || SSORequired(c) {
		t.Fatal("sysadmin who is an org member lost platform rules")
	}
	if !CanManageOrg(c, "org-2") {
		t.Fatal("sysadmin member cannot manage other orgs")
	}
}

func TestOrgAdminCannotManageSysadmin(t *testing.T) {
	admin := ctx(store.RoleOrgAdmin, nil)
	if CanManageUser(admin, &store.User{Sysadmin: true}) {
		t.Fatal("org admin may change a system administrator")
	}
	if !CanManageUser(admin, &store.User{}) {
		t.Fatal("org admin may not change a member")
	}
}

func TestDisabledOrgKeepsSysadmin(t *testing.T) {
	c := ctx(store.RoleUser, func(c *store.Context) { c.User.Sysadmin = true; c.User.HasMFA = true; c.OrgDisabled = true })
	if EffectiveStage(c) != store.StageFull {
		t.Fatal("sysadmin locked out by a disabled organization")
	}
}

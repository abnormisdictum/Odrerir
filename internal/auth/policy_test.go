package auth

import (
	"testing"

	"github.com/abnormisdictum/odrerir/internal/store"
)

func ctx(role string, mut func(*store.Context)) *store.Context {
	org := "org-1"
	c := &store.Context{}
	c.User.Role = role
	if role != store.RoleSysadmin {
		c.User.OrgID = &org
	}
	c.Session.Stage = store.StageFull
	if mut != nil {
		mut(c)
	}
	return c
}

func TestSysadminAlwaysNeedsMFA(t *testing.T) {
	if !MFARequired(ctx(store.RoleSysadmin, nil)) {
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
	if SSORequired(ctx(store.RoleSysadmin, func(c *store.Context) { c.OrgRequireSSO = true })) {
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
	if !CanManageOrg(ctx(store.RoleSysadmin, nil), "org-2") {
		t.Fatal("sysadmin refused")
	}
}

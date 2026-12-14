package permissions

import "testing"

func TestDefaults(t *testing.T) {
	g := Default()
	if !g.Has([]string{"artist"}, Upload) || g.Has([]string{"listener"}, Upload) {
		t.Fatal("upload defaults")
	}
	if !g.Has([]string{"editor", "artist"}, RunsView) || g.Has([]string{"editor"}, RunsRerun) {
		t.Fatal("runs defaults")
	}
	if got := g.For([]string{"moderator"}); len(got) != 2 {
		t.Fatalf("moderator features %v", got)
	}
}

func TestDenyWins(t *testing.T) {
	g := Default()
	interns := GroupKey("1111")
	g[RunsRerun][interns] = Deny
	d := g.Decide([]string{"moderator", interns}, RunsRerun)
	if d.Allowed || len(d.DeniedBy) != 1 || d.DeniedBy[0] != interns || d.AllowedBy[0] != "moderator" {
		t.Fatalf("deny should win: %+v", d)
	}
	if !g.Has([]string{"moderator"}, RunsRerun) {
		t.Fatal("moderators outside the group keep it")
	}
	if g.Has([]string{interns}, RunsRerun) {
		t.Fatal("no allow, no feature")
	}
}

func TestValidate(t *testing.T) {
	known := func(k string) bool { return IsRoleKey(k) || k == GroupKey("1111") }
	ok := Grants{Upload: {"artist": Allow, GroupKey("1111"): Deny}}
	if err := ok.Validate(known); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]Grants{
		"feature": {"teleport": {"artist": Allow}},
		"group":   {Upload: {GroupKey("2222"): Allow}},
		"value":   {Upload: {"artist": "maybe"}},
	} {
		if bad.Validate(known) == nil {
			t.Errorf("bad %s accepted", name)
		}
	}
}

func TestParseAndClean(t *testing.T) {
	if g, err := Parse(nil); err != nil || !g.Has([]string{"artist"}, Upload) {
		t.Fatal("empty means defaults")
	}
	if _, err := Parse([]byte("[")); err == nil {
		t.Fatal("broken JSON accepted")
	}
	c := Grants{Upload: {"artist": Allow, GroupKey("x"): Deny}}.Without(GroupKey("x"))
	if len(c) != len(Features) || len(c[Upload]) != 1 {
		t.Fatalf("without/clean: %v", c)
	}
	if OwnGroupID(GroupKey("abc")) != "abc" || OwnGroupID("artist") != "" {
		t.Fatal("own group id")
	}
}

func TestRekey(t *testing.T) {
	g := Grants{RunsRerun: {"moderator": Allow, GroupKey("abc"): Deny, GroupKey("gone"): Allow}}
	out := g.Rekey(func(k string) (string, bool) {
		if id := OwnGroupID(k); id != "" {
			return "group:Interns", id == "abc"
		}
		return k, true
	})
	want := map[string]string{"moderator": Allow, "group:Interns": Deny}
	if len(out[RunsRerun]) != 2 || out[RunsRerun]["moderator"] != want["moderator"] || out[RunsRerun]["group:Interns"] != Deny {
		t.Fatalf("rekey = %v", out[RunsRerun])
	}
}

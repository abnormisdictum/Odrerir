package api

import "testing"

func TestNormEmail(t *testing.T) {
	if normEmail(" Ann@Example.org ") != "ann@example.org" {
		t.Fatal("not normalised")
	}
	for _, bad := range []string{"", "ann", "Ann <ann@example.org>", "a@b@c"} {
		if normEmail(bad) != "" {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAccents(t *testing.T) {
	if len(Accents) != 20 {
		t.Fatalf("%d accents", len(Accents))
	}
	if !validAccent("mead") || validAccent("neon") {
		t.Fatal("accent check wrong")
	}
}

func TestSlug(t *testing.T) {
	if !validSlug("my-label") || validSlug("-x") || validSlug("UPPER") || validSlug("a") {
		t.Fatal("slug check wrong")
	}
}

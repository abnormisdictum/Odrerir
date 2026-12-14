package password

import "testing"

func TestHashVerify(t *testing.T) {
	h := Hash("correct horse battery")
	if ok, err := Verify("correct horse battery", h); !ok || err != nil {
		t.Fatalf("valid password refused: %v", err)
	}
	if ok, _ := Verify("wrong horse battery", h); ok {
		t.Fatal("wrong password accepted")
	}
	if CheckPolicy("short") == nil {
		t.Fatal("short password allowed")
	}
}

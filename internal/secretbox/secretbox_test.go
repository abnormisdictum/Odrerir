package secretbox

import "testing"

func TestSealOpen(t *testing.T) {
	b, err := New(make([]byte, KeySize))
	if err != nil {
		t.Fatal(err)
	}
	s := b.Seal([]byte("hello"), "ctx:1")
	if p, err := b.Open(s, "ctx:1"); err != nil || string(p) != "hello" {
		t.Fatalf("open: %v %q", err, p)
	}
	if _, err := b.Open(s, "ctx:2"); err == nil {
		t.Fatal("opened under wrong context")
	}
	s[len(s)-1] ^= 1
	if _, err := b.Open(s, "ctx:1"); err == nil {
		t.Fatal("opened tampered value")
	}
}

package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLibraryChunksUseTheChunkLimit(t *testing.T) {
	if !isChunkPath("/api/v1/me/library/abc/chunks/3") || isChunkPath("/api/v1/me/library/abc") {
		t.Fatal("library chunk paths are not recognised")
	}
}

func TestSearchQuery(t *testing.T) {
	for q, ok := range map[string]bool{"raven": true, "  a ": true, "": false, "   ": false,
		strings.Repeat("x", 100): true, strings.Repeat("x", 101): false, "a\x00b": false} {
		r := httptest.NewRequest("GET", "/api/v1/search?q="+urlEncode(q), nil)
		if _, got := searchQuery(r); got != ok {
			t.Errorf("%q: got %v", q, got)
		}
	}
}

func urlEncode(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		b.WriteString("%")
		b.WriteString(strings.ToUpper(string("0123456789abcdef"[c>>4]) + string("0123456789abcdef"[c&15])))
	}
	return b.String()
}

func TestPlayerPolicy(t *testing.T) {
	csp := do(testHandler(t), "GET", "/", "", "").Header().Get("Content-Security-Policy")
	for _, want := range []string{"worker-src 'self'", "media-src 'self' blob:", "trusted-types odrerir-sw;", "require-trusted-types-for 'script'"} {
		if !strings.Contains(csp+";", want) {
			t.Errorf("policy lacks %q: %s", want, csp)
		}
	}
}

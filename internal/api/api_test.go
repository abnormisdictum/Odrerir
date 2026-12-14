package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/abnormisdictum/odrerir/internal/settings"
	"github.com/abnormisdictum/odrerir/internal/storage"
)

// testHandler builds the full handler without a database; only routes
// that do not reach the database are exercised here.
func testHandler(t *testing.T) http.Handler {
	static := fstest.MapFS{"index.html": {Data: []byte("<!DOCTYPE html>")}, "css/app.css": {Data: []byte("body{}")}}
	a := New(Options{Files: &storage.Storage{}})
	if err := a.Apply(context.Background(), settings.Defaults("https://odrerir.test")); err != nil {
		t.Fatal(err)
	}
	return a.Handler(static)
}

func do(h http.Handler, method, path, origin, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestSecurityHeaders(t *testing.T) {
	w := do(testHandler(t), "GET", "/", "", "")
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	for _, h := range []string{"Content-Security-Policy", "Strict-Transport-Security", "X-Content-Type-Options", "Referrer-Policy", "Cross-Origin-Opener-Policy"} {
		if w.Header().Get(h) == "" {
			t.Errorf("missing %s", h)
		}
	}
	if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Error("page can be framed")
	}
}

func TestCrossSiteWriteRefused(t *testing.T) {
	h := testHandler(t)
	if w := do(h, "POST", "/api/v1/auth/login", "https://evil.test", `{"email":"a@b.c","password":"x"}`); w.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST got %d", w.Code)
	}
	if w := do(h, "POST", "/api/v1/auth/login", "", `{}`); w.Code != http.StatusForbidden {
		t.Fatalf("POST without Origin got %d", w.Code)
	}
}

func TestNoSessionIsUnauthorized(t *testing.T) {
	w := do(testHandler(t), "GET", "/api/v1/me", "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("got %d", w.Code)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("API response cacheable")
	}
}

func TestStaticHasNoDirectoryListing(t *testing.T) {
	if w := do(testHandler(t), "GET", "/css/", "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("directory listing returned %d", w.Code)
	}
}

func TestUnknownAPIPathIsJSON404(t *testing.T) {
	w := do(testHandler(t), "GET", "/api/v1/nope", "", "")
	if w.Code != http.StatusNotFound || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("got %d %s", w.Code, w.Header().Get("Content-Type"))
	}
}

func TestDecodeRejectsUnknownFields(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"email":"a","admin":true}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	var in struct{ Email string }
	if decode(w, r, &in) {
		t.Fatal("unknown field accepted")
	}
}

func TestAllowedOrigins(t *testing.T) {
	a := New(Options{Files: &storage.Storage{}})
	a.Apply(context.Background(), settings.Defaults("https://music.example.org"))
	cases := []struct {
		origin, host string
		want         bool
	}{
		{"https://music.example.org", "music.example.org", true},
		{"https://music.example.org", "203.0.113.5:8443", true},
		{"https://203.0.113.5:8443", "203.0.113.5:8443", true}, // new server reached by IP
		{"https://localhost:8443", "localhost:8443", true},
		{"https://evil.test", "203.0.113.5:8443", false},
		{"http://203.0.113.5:8443", "203.0.113.5:8443", false},
		{"https://203.0.113.5", "203.0.113.5:8443", false},
		{"null", "203.0.113.5:8443", false},
		{"", "203.0.113.5:8443", false},
	}
	for _, c := range cases {
		if a.allowedOrigin(c.origin, c.host) != c.want {
			t.Errorf("allowedOrigin(%q, %q) = %v", c.origin, c.host, !c.want)
		}
	}
}

// Static files are checked with the server on every load, so an update
// reaches browsers at once; unchanged files answer "not modified".
func TestStaticRevalidates(t *testing.T) {
	h := testHandler(t)
	w := do(h, "GET", "/css/app.css", "", "")
	tag := w.Header().Get("ETag")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" || tag == "" {
		t.Fatalf("%d %q %q", w.Code, w.Header().Get("Cache-Control"), tag)
	}
	r := httptest.NewRequest("GET", "/css/app.css", nil)
	r.Header.Set("If-None-Match", tag)
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, r)
	if w2.Code != http.StatusNotModified {
		t.Fatalf("revalidation: %d", w2.Code)
	}
	if w := do(h, "GET", "/", "", ""); w.Code != 200 || w.Header().Get("ETag") == "" {
		t.Fatalf("index: %d", w.Code)
	}
	if w := do(h, "GET", "/nope.js", "", ""); w.Code != 404 {
		t.Fatalf("missing: %d", w.Code)
	}
}

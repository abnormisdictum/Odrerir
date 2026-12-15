package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/abnormisdictum/odrerir/internal/auth"
	"github.com/abnormisdictum/odrerir/internal/clientip"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// cookieName uses the __Host- prefix: the browser only accepts it over
// HTTPS, for this exact host, on path /.
const cookieName = "__Host-odrerir"

// csp allows only this server's own scripts, styles, images and fonts,
// and audio the page decrypted itself: blob: URLs, or /stream/ addresses
// that its own service worker (/sw.js) answers by decrypting chunks.
// Trusted Types forbid writing HTML strings into the page, which closes
// off most cross-site scripting; the one policy allowed, "odrerir-sw",
// accepts only the address /sw.js (web/static/js/listen/stream.js).
const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; media-src 'self' blob:; font-src 'self'; " +
	"connect-src 'self'; worker-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'; " +
	"require-trusted-types-for 'script'; trusted-types odrerir-sw"

// securityHeaders sets protective headers on every response.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cross-Origin-Embedder-Policy", "require-corp")
		next.ServeHTTP(w, r)
	})
}

// sameOrigin refuses state-changing requests from other sites (CSRF).
// Browsers always send Origin on POST, PUT, PATCH and DELETE.
func (a *API) sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Payment providers' notifications come from their servers, not a
		// browser; they carry no cookie and change nothing by themselves
		// (the server asks the provider what happened).
		notify := r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, notifyPrefix)
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !notify && !a.allowedOrigin(r.Header.Get("Origin"), r.Host) {
			fail(w, http.StatusForbidden, "Cross-site request refused.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// limitByIP applies the general per-address request limit.
func (a *API) limitByIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := a.generalLimit
		if isChunkPath(r.URL.Path) {
			limit = a.chunkLimit // a large file is many small requests
		}
		if !limit.Allow(clientKey(r)) {
			fail(w, http.StatusTooManyRequests, "Too many requests. Please slow down.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) { s.status = code; s.ResponseWriter.WriteHeader(code) }

// logRequests logs method, path, status and duration. Never bodies,
// query strings or headers, which can carry secrets.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		id := make([]byte, 8)
		rand.Read(id)
		w.Header().Set("X-Request-Id", hex.EncodeToString(id))
		next.ServeHTTP(sw, r)
		if sw.status < 400 && isChunkPath(r.URL.Path) {
			return // a large file is thousands of chunk requests; log only failures
		}
		slog.Info("http", "id", hex.EncodeToString(id), "method", r.Method, "path", r.URL.Path,
			"status", sw.status, "ms", time.Since(start).Milliseconds(), "ip", clientIP(r))
	})
}

type ipKey struct{}

// realIP works out the visitor's address once, believing X-Forwarded-For
// only from the trusted reverse proxies (Server settings), and keeps it
// with the request for the limits, the log and the audit trail.
func (a *API) realIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientip.Of(r, *a.proxies.Load())
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ipKey{}, ip)))
	})
}

// clientAddr is the visitor's address as realIP found it.
func clientAddr(r *http.Request) netip.Addr {
	if ip, ok := r.Context().Value(ipKey{}).(netip.Addr); ok {
		return ip
	}
	return clientip.Of(r, nil)
}

// clientIP is the visitor's address as text, for logs and records.
func clientIP(r *http.Request) string {
	if ip := clientAddr(r); ip.IsValid() {
		return ip.String()
	}
	return r.RemoteAddr
}

// clientKey is what rate limits and sign-in lockouts count by.
func clientKey(r *http.Request) string {
	if ip := clientAddr(r); ip.IsValid() {
		return clientip.Key(ip)
	}
	return r.RemoteAddr
}

type ctxKey struct{}

func caller(r *http.Request) *store.Context { return r.Context().Value(ctxKey{}).(*store.Context) }

// handler is an endpoint that needs a signed-in caller.
type handler func(w http.ResponseWriter, r *http.Request, c *store.Context)

// session loads the caller and allows the request only in the given stages.
func (a *API) session(h handler, stages ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie(cookieName)
		if err != nil {
			fail(w, http.StatusUnauthorized, "Please sign in.")
			return
		}
		c, err := a.store.SessionContext(r.Context(), ck.Value)
		if err != nil {
			a.clearCookie(w)
			fail(w, http.StatusUnauthorized, "Please sign in.")
			return
		}
		stage := auth.EffectiveStage(c)
		if stage == "" {
			a.store.DeleteSession(r.Context(), c.User.ID, c.Session.ID)
			a.clearCookie(w)
			fail(w, http.StatusUnauthorized, "Please sign in.")
			return
		}
		c.Session.Stage = stage
		if !contains(stages, stage) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "Finish signing in first.", "stage": stage})
			return
		}
		if err := a.store.TouchSession(r.Context(), c); err != nil {
			slog.Warn("touch session", "err", err)
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, c)), c)
	})
}

// full allows only completely signed-in callers.
func (a *API) full(h handler) http.Handler { return a.session(h, store.StageFull) }

// orgAdmin allows sysadmins, and org admins acting on their own organization
// (the {org} in the path).
func (a *API) orgAdmin(h handler) http.Handler {
	return a.full(func(w http.ResponseWriter, r *http.Request, c *store.Context) {
		if !auth.CanManageOrg(c, r.PathValue("org")) {
			fail(w, http.StatusNotFound, "Not found.")
			return
		}
		h(w, r, c)
	})
}

// sysadmin allows only system administrators.
func (a *API) sysadmin(h handler) http.Handler {
	return a.full(func(w http.ResponseWriter, r *http.Request, c *store.Context) {
		if !auth.IsSysadmin(c) {
			fail(w, http.StatusNotFound, "Not found.")
			return
		}
		h(w, r, c)
	})
}

func (a *API) setCookie(w http.ResponseWriter, tok string) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

func (a *API) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// audit records an event; a failure to record is logged, never hidden.
func (a *API) audit(r *http.Request, orgID, actorID *string, action, target string) {
	if err := a.store.Audit(r.Context(), orgID, actorID, action, target, clientIP(r)); err != nil {
		slog.Error("audit write failed", "action", action, "err", err)
	}
}

func ptr(s string) *string { return &s }

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/abnormisdictum/odrerir/internal/clientip"
	"github.com/abnormisdictum/odrerir/internal/settings"
	"github.com/abnormisdictum/odrerir/internal/storage"
	"github.com/abnormisdictum/odrerir/internal/store"
)

// publicURL is the address people use, e.g. https://music.example.org.
func (a *API) publicURL() string { return *a.server.Load() }

func (a *API) ssoRedirectURL() string { return a.publicURL() + "/api/v1/auth/sso/callback" }

// allowedOrigin accepts a state-changing request only when the browser
// says it comes from a page of this same site: the public address, or the
// address the request was sent to (host is the request's Host header).
// Browsers set both themselves, so another site cannot match them. Matching
// the Host lets an administrator reach a new server by its IP address, and
// repair a wrong public address, from any computer.
func (a *API) allowedOrigin(origin, host string) bool {
	if origin == "" || origin == "null" {
		return false
	}
	return origin == a.publicURL() || (host != "" && origin == "https://"+host)
}

// Apply puts server settings into effect at once: certificate, key
// exchange, web address, trusted reverse proxies and backup store.
func (a *API) Apply(ctx context.Context, s settings.Server) error {
	backup, err := a.backupTarget(s.Backup)
	if err != nil {
		return err
	}
	if a.tls != nil {
		if err := a.tls.Apply(ctx, s); err != nil {
			return err
		}
	}
	a.storage.SetBackup(backup)
	addr := s.PublicURL
	a.server.Store(&addr)
	proxies := s.TrustedProxies()
	a.proxies.Store(&proxies)
	a.sso.SetRedirectURL(a.ssoRedirectURL())
	return nil
}

// backupTarget connects to the chosen backup store (nil for none).
func (a *API) backupTarget(b settings.Backup) (*storage.Target, error) {
	switch b.Mode {
	case settings.BackupBundled:
		if a.bundled == nil {
			return nil, errNoBundled
		}
		return storage.NewTarget(*a.bundled)
	case settings.BackupCustom:
		return storage.NewTarget(storage.TargetConfig{
			Endpoint: b.Endpoint, AccessKey: b.AccessKey, SecretKey: b.SecretKey, TrustPEM: []byte(b.CertPEM),
		})
	}
	return nil, nil
}

const errNoBundled = userError("This install has no bundled backup store.")

// currentServer reads the saved server settings, or the ones in use.
func (a *API) currentServer(ctx context.Context) (settings.Server, error) {
	s, ok, err := a.store.ServerSettings(ctx, a.box)
	if err != nil || ok {
		return s, err
	}
	return settings.Defaults(a.publicURL()), nil
}

func (a *API) getServer(w http.ResponseWriter, r *http.Request, c *store.Context) {
	s, err := a.currentServer(r.Context())
	if err != nil {
		internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":        s.Public(),
		"has_tls_key":     s.TLS.KeyPEM != "",
		"has_backup_key":  s.Backup.SecretKey != "",
		"bundled_backup":  a.bundled != nil,
		"current_address": a.publicURL(),
		// What this very request looks like, so the page can suggest the
		// reverse proxy's address.
		"request_from": clientip.Of(r, nil).String(),
		"forwarded":    r.Header.Get("X-Forwarded-For") != "",
		"seen_as":      clientIP(r),
	})
}

// putServer checks, saves and applies new server settings. A backup store
// must answer before it is saved, so a typo cannot silently stop copies.
func (a *API) putServer(w http.ResponseWriter, r *http.Request, c *store.Context) {
	var in settings.Server
	if !decode(w, r, &in) {
		return
	}
	old, err := a.currentServer(r.Context())
	if err != nil {
		internal(w, r, err)
		return
	}
	if err := a.saveServer(r, c, old, in); err != nil {
		failErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// saveServer is putServer without the HTTP parts, shared with import.
func (a *API) saveServer(r *http.Request, c *store.Context, old, in settings.Server) error {
	in.KeepSecrets(old)
	if err := in.Validate(); err != nil {
		return userError(err.Error())
	}
	target, err := a.backupTarget(in.Backup)
	if err != nil {
		if ue, ok := err.(userError); ok {
			return ue
		}
		return userError("The backup store settings are not usable: " + err.Error())
	}
	if target != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := target.Ping(ctx); err != nil {
			return userError("The backup store did not answer, or refused the keys. Nothing was changed.")
		}
	}
	if err := a.applyServer(r, in); err != nil {
		return err
	}
	if in.Backup.Mode != settings.BackupNone && old.Backup.Mode == settings.BackupNone {
		a.queueAllReplicated(r)
	}
	a.audit(r, nil, &c.User.ID, "server.settings", in.PublicURL)
	return nil
}

// applyServer saves server settings and puts them to use at once.
func (a *API) applyServer(r *http.Request, in settings.Server) error {
	if err := a.store.SetServerSettings(r.Context(), a.box, in); err != nil {
		return err
	}
	return a.Apply(r.Context(), in)
}

// queueAllReplicated asks for a full copy of every organization that wants
// backup copies (used when a backup store is added).
func (a *API) queueAllReplicated(r *http.Request) {
	ids, err := a.store.ReplicatedOrgs(r.Context())
	if err != nil {
		return
	}
	for _, id := range ids {
		a.queueFullSync(r, id)
	}
}

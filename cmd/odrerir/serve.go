package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/abnormisdictum/odrerir/internal/api"
	"github.com/abnormisdictum/odrerir/internal/config"
	"github.com/abnormisdictum/odrerir/internal/db"
	"github.com/abnormisdictum/odrerir/internal/replication"
	"github.com/abnormisdictum/odrerir/internal/secretbox"
	"github.com/abnormisdictum/odrerir/internal/settings"
	"github.com/abnormisdictum/odrerir/internal/storage"
	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/tlsconf"
	"github.com/abnormisdictum/odrerir/internal/webtls"
	"github.com/abnormisdictum/odrerir/web"
)

func serve() error {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := db.Open(ctx, cfg.DBURL, cfg.DBReadURL, cfg.DBPassword, cfg.DBCAFile)
	if err != nil {
		return err
	}
	defer database.Close()
	st := store.New(database)
	box, err := secretbox.New(cfg.MasterKey)
	if err != nil {
		return err
	}

	server, ok, err := st.ServerSettings(ctx, box)
	if err != nil {
		return err
	}
	if !ok {
		server = settings.Defaults(cfg.PublicURL)
	}

	n, err := st.CountSysadmins(ctx)
	if err != nil {
		return err
	}
	bootstrap := n == 0
	if bootstrap {
		printWelcome(server.PublicURL)
	}

	files, err := openStorage(cfg)
	if err != nil {
		return err
	}
	webTLS := webtls.New(certCache{st, box})
	a := api.New(api.Options{Store: st, Box: box, Files: files, TLS: webTLS, Bundled: bundledBackup(cfg), Bootstrap: bootstrap})
	if err := applyOrDefaults(ctx, a, server); err != nil {
		return err
	}
	startBackground(ctx, st, files, a)
	srv := newHTTPServer(cfg.Listen, a.Handler(web.Static()), webTLS.ServerConfig())
	go shutdownOnCancel(ctx, srv)
	slog.Info("listening", "addr", cfg.Listen, "url", server.PublicURL, "pq_only", server.PQOnly)
	if err := srv.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// startBackground starts the jobs that run beside the web server until
// ctx ends: backup copies, cleanup and payment checks.
func startBackground(ctx context.Context, st *store.Store, files *storage.Storage, a *api.API) {
	replication.EnsureBuckets(ctx, st, files)
	go replication.Run(ctx, st, files, 30*time.Second)
	go cleanup(ctx, st, a)
	go a.CheckPayments(ctx, time.Minute)
}

// newHTTPServer returns the HTTPS server, with time and size limits so
// slow or oversized requests cannot tie it up.
func newHTTPServer(addr string, h http.Handler, tc *tls.Config) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		TLSConfig:         tc,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(tlsErrorFilter{}, "", 0),
	}
}

// shutdownOnCancel stops srv gracefully once ctx ends.
func shutdownOnCancel(ctx context.Context, srv *http.Server) {
	<-ctx.Done()
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv.Shutdown(shut)
}

// applyOrDefaults applies the saved server settings. If they cannot be
// applied it never locks people out: it falls back to the self-made
// certificate and no backup store, so the settings can be repaired.
func applyOrDefaults(ctx context.Context, a *api.API, server settings.Server) error {
	if err := a.Apply(ctx, server); err != nil {
		slog.Error("saved server settings could not be applied; using defaults", "err", err)
		return a.Apply(ctx, settings.Defaults(server.PublicURL))
	}
	return nil
}

// tlsErrorFilter sends the HTTP server's own messages (mostly failed TLS
// handshakes from scanners) to the structured log at debug level.
type tlsErrorFilter struct{}

func (tlsErrorFilter) Write(p []byte) (int, error) {
	slog.Debug("http server", "msg", string(p))
	return len(p), nil
}

// cleanup deletes expired sessions and links, and abandoned uploads, every
// 10 minutes.
func cleanup(ctx context.Context, st *store.Store, a *api.API) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		if err := st.DeleteExpired(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("cleanup", "err", err)
		}
		a.CleanupUploads(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// healthcheck asks the local server for /healthz. It is only used inside
// the container, against itself, and sends nothing secret, so it does not
// verify the certificate (which may be issued for a public name).
func healthcheck() error {
	addr := config.Env("ODRERIR_LISTEN", ":8443")
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true,
			CurvePreferences: tlsconf.Groups(true)},
	}}
	resp, err := client.Get("https://127.0.0.1" + addr + "/healthz")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}

// openStorage connects to the main object store. The backup store is
// chosen in the web interface (see api.Apply).
func openStorage(cfg *config.Config) (*storage.Storage, error) {
	main, err := storage.NewTarget(targetConfig(cfg.S3))
	if err != nil {
		return nil, err
	}
	return &storage.Storage{Main: main}, nil
}

// bundledBackup describes the backup store that ships with Odrerir, if any.
func bundledBackup(cfg *config.Config) *storage.TargetConfig {
	if cfg.BundledBackup == nil {
		return nil
	}
	t := targetConfig(*cfg.BundledBackup)
	return &t
}

func targetConfig(t config.S3Target) storage.TargetConfig {
	return storage.TargetConfig{
		Endpoint: t.Endpoint, Region: t.Region,
		AccessKey: t.AccessKey, SecretKey: t.SecretKey, TrustFile: t.CAFile,
	}
}

// printWelcome says where to finish setting up a new server. The port is
// the one on the host (ODRERIR_PORT in .env), not the one in the container.
func printWelcome(publicURL string) {
	fmt.Printf(`
  ==============================================================
    Welcome to Odrerir. Open https://<this server's address>:%s
    (or %s) in a browser now: set the base URL and create the
    first system administrator. Until then, whoever opens the
    page first can do it, so finish this step right away.
  ==============================================================

`, config.Env("ODRERIR_PORT", "8443"), publicURL)
}

// certCache keeps the web certificates in the database, sealed.
type certCache struct {
	st  *store.Store
	box *secretbox.Box
}

func (c certCache) Get(ctx context.Context, name string) ([]byte, error) {
	b, err := c.st.CertCacheGet(ctx, c.box, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, webtls.ErrMiss
	}
	return b, err
}

func (c certCache) Put(ctx context.Context, name string, data []byte) error {
	return c.st.CertCachePut(ctx, c.box, name, data)
}

func (c certCache) Delete(ctx context.Context, name string) error {
	return c.st.CertCacheDelete(ctx, name)
}

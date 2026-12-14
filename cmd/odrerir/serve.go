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

	"golang.org/x/crypto/acme/autocert"

	"github.com/abnormisdictum/odrerir/internal/api"
	"github.com/abnormisdictum/odrerir/internal/config"
	"github.com/abnormisdictum/odrerir/internal/db"
	"github.com/abnormisdictum/odrerir/internal/replication"
	"github.com/abnormisdictum/odrerir/internal/secretbox"
	"github.com/abnormisdictum/odrerir/internal/storage"
	"github.com/abnormisdictum/odrerir/internal/store"
	"github.com/abnormisdictum/odrerir/internal/tlsconf"
	"github.com/abnormisdictum/odrerir/internal/token"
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

	bootstrap := ""
	if n, err := st.CountSysadmins(ctx); err != nil {
		return err
	} else if n == 0 {
		bootstrap = token.New()
		fmt.Printf("\n  No system administrator yet. Open this link to create one (works once):\n\n  %s/#/bootstrap/%s\n\n", cfg.PublicURL, bootstrap)
	}

	files, err := openStorage(cfg)
	if err != nil {
		return err
	}
	replication.EnsureBuckets(ctx, st, files)
	go replication.Run(ctx, st, files, 30*time.Second)

	go cleanup(ctx, st)

	tc := tlsconf.Server(cfg.PQOnly)
	if cfg.ACMEDomain != "" {
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(cfg.ACMEDomain),
			Cache:      autocert.DirCache(cfg.ACMECacheDir),
			Email:      cfg.ACMEEmail,
		}
		tc.GetCertificate = m.GetCertificate
		tc.NextProtos = append(tc.NextProtos, "acme-tls/1")
	} else {
		cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			return err
		}
		tc.Certificates = []tls.Certificate{cert}
	}

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           api.New(st, box, files, cfg.PublicURL, bootstrap).Handler(web.Static()),
		TLSConfig:         tc,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(tlsErrorFilter{}, "", 0),
	}
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(shut)
	}()
	slog.Info("listening", "addr", cfg.Listen, "url", cfg.PublicURL.String(), "pq_only", cfg.PQOnly)
	if err := srv.ListenAndServeTLS("", ""); !errors.Is(err, http.ErrServerClosed) {
		return err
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

// cleanup deletes expired sessions and links every 10 minutes.
func cleanup(ctx context.Context, st *store.Store) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		if err := st.DeleteExpired(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("cleanup", "err", err)
		}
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

// openStorage connects to the main object store and, if configured, the
// backup store.
func openStorage(cfg *config.Config) (*storage.Storage, error) {
	main, err := newTarget(cfg.S3)
	if err != nil {
		return nil, err
	}
	s := &storage.Storage{Main: main}
	if cfg.S3Backup != nil {
		if s.Backup, err = newTarget(*cfg.S3Backup); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func newTarget(t config.S3Target) (*storage.Target, error) {
	return storage.NewTarget(storage.TargetConfig{
		Endpoint: t.Endpoint, Region: t.Region,
		AccessKey: t.AccessKey, SecretKey: t.SecretKey, TrustFile: t.CAFile,
	})
}

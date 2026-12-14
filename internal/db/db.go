// Package db opens the PostgreSQL connection pools.
//
// There are two pools: Write goes to the primary, Read may go to a replica.
// Today both can point at the same server. To add replication later, set
// ODRERIR_DB_READ_URL to a replica (or a load balancer in front of several)
// and nothing else changes. Code that must read its own writes uses Write.
package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/abnormisdictum/odrerir/internal/tlsconf"
)

// DB holds the read-write and read-only pools.
type DB struct {
	Write *pgxpool.Pool
	Read  *pgxpool.Pool
}

// Pool opens one pool. TLS 1.3 with the post-quantum key exchange and a
// verified server certificate is always required; the URL cannot weaken it.
func Pool(ctx context.Context, url, password, caFile string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("db: parse url: %w", err)
	}
	tc, err := tlsconf.Client(caFile, cfg.ConnConfig.Host)
	if err != nil {
		return nil, fmt.Errorf("db: tls: %w", err)
	}
	cfg.ConnConfig.TLSConfig = tc
	cfg.ConnConfig.Fallbacks = nil
	cfg.ConnConfig.Password = password
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: connect %s: %w", cfg.ConnConfig.Host, err)
	}
	return pool, nil
}

// Open opens both pools; if readURL equals writeURL they share one pool.
func Open(ctx context.Context, writeURL, readURL, password, caFile string) (*DB, error) {
	w, err := Pool(ctx, writeURL, password, caFile)
	if err != nil {
		return nil, err
	}
	if readURL == "" || readURL == writeURL {
		return &DB{Write: w, Read: w}, nil
	}
	r, err := Pool(ctx, readURL, password, caFile)
	if err != nil {
		w.Close()
		return nil, err
	}
	return &DB{Write: w, Read: r}, nil
}

// Close closes the pools.
func (d *DB) Close() {
	if d.Read != d.Write {
		d.Read.Close()
	}
	d.Write.Close()
}

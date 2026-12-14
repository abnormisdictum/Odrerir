package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// AppRole is the least-privilege role the server runs as. It can read and
// write rows but cannot change the schema, and can only append to the audit log.
const AppRole = "odrerir_app"

// Migrate applies pending migrations in order, as the schema owner, then
// makes sure the application role exists with the given password and has
// only the privileges it needs.
func Migrate(ctx context.Context, owner *pgxpool.Pool, appPassword string) error {
	conn, err := owner.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	// One migrator at a time, even with several server instances starting.
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(7262017)"); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), "SELECT pg_advisory_unlock(7262017)")

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version int PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(files)
	for _, f := range files {
		v, err := strconv.Atoi(strings.SplitN(strings.TrimPrefix(f, "migrations/"), "_", 2)[0])
		if err != nil {
			return fmt.Errorf("migrate: bad file name %s", f)
		}
		var done bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)", v).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		sql, _ := migrations.ReadFile(f)
		if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("migrate %s: %w", f, err)
			}
			_, err := tx.Exec(ctx, "INSERT INTO schema_migrations(version) VALUES($1)", v)
			return err
		}); err != nil {
			return err
		}
	}
	return ensureAppRole(ctx, conn.Conn(), appPassword)
}

func ensureAppRole(ctx context.Context, conn *pgx.Conn, password string) error {
	var exists bool
	if err := conn.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_roles WHERE rolname=$1)", AppRole).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := conn.Exec(ctx, "CREATE ROLE "+AppRole+" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT"); err != nil {
			return err
		}
	}
	// ALTER ROLE takes no parameters, so the password goes in as an escaped
	// literal (standard_conforming_strings is on by default since 9.1).
	if _, err := conn.Exec(ctx, "ALTER ROLE "+AppRole+" PASSWORD "+quoteLiteral(password)); err != nil {
		return err
	}
	stmts := []string{
		"REVOKE ALL ON SCHEMA public FROM PUBLIC",
		"GRANT USAGE ON SCHEMA public TO " + AppRole,
		"REVOKE ALL ON ALL TABLES IN SCHEMA public FROM " + AppRole,
		"GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO " + AppRole,
		"REVOKE INSERT, UPDATE, DELETE ON schema_migrations FROM " + AppRole,
		// The audit log is append-only for the server.
		"REVOKE UPDATE, DELETE ON audit_log FROM " + AppRole,
		// So are the books (the database refuses it to anyone else too).
		"REVOKE UPDATE, DELETE ON journal_entries, journal_lines FROM " + AppRole,
		// Service keys are never replaced: track keys are wrapped to them.
		"REVOKE UPDATE, DELETE ON org_service_keys FROM " + AppRole,
		"GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO " + AppRole,
	}
	for _, s := range stmts {
		if _, err := conn.Exec(ctx, s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	return nil
}

func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// Package store reads and writes the database. Every query is
// parameterised; every query on tenant data is scoped by organization ID.
// Reads that may tolerate replica lag use the Read pool; everything on the
// sign-in path and every write uses the Write pool.
package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/abnormisdictum/odrerir/internal/db"
)

// ErrNotFound is returned when a row does not exist (or is not visible to the caller).
var ErrNotFound = errors.New("not found")

// ErrConflict is returned when a unique value (email, slug) is already taken.
var ErrConflict = errors.New("already exists")

// ErrInvalid is returned when a change breaks a rule of the data model.
var ErrInvalid = errors.New("not allowed")

// Store wraps the database pools.
type Store struct{ db *db.DB }

// New returns a Store.
func New(d *db.DB) *Store { return &Store{db: d} }

// Ping checks the primary database.
func (s *Store) Ping(ctx context.Context) error { return s.db.Write.Ping(ctx) }

// mapErr turns driver errors into the store's errors.
func mapErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "23505": // unique_violation
			return ErrConflict
		case "22P02": // invalid_text_representation: a malformed ID cannot exist
			return ErrNotFound
		case "23514": // check_violation: a rule of the data model said no
			return ErrInvalid
		}
	}
	return err
}

// one returns ErrNotFound when an update or delete touched no row.
func one(tag pgconn.CommandTag, err error) error {
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

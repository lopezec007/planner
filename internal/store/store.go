// Package store is Planner's persistence layer, over PostgreSQL.
//
// The tables are in Planner's own schema (internal/db/migrations); the users
// are the Burrow portal's, read from its Core schema through the search
// path. Timestamps are *_UTC columns and leave here as RFC 3339 UTC strings
// ("2026-12-01T18:30:00Z"); start and end dates are YYYY-MM-DD strings with
// no time zone, and what "today" is is left to the client.
//
// Concurrency. Several requests run at once, each on a connection of its
// own. Whatever reads the items and then writes by what it read (the next
// position among siblings, the cycle check of a dependency, the cascade of a
// delete, the guard on the effort options) runs in a transaction that first
// takes the schema's write lock (Store.write): those operations happen one
// at a time, as they did when the data was a SQLite file with one
// connection. Keys come from a counter whose row is locked by the UPDATE
// that takes a number. What touches only a user's own rows (preferences,
// profile, scratch pad) or adds a file relies on the constraints instead.
// Readers take no lock; one that needs several queries runs them on one
// snapshot (Store.read).
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Item types.
const (
	TypeOngoing = "ongoing"
	TypeProject = "project"
	TypeTask    = "task"
)

// Statuses (apply to projects and tasks only).
const (
	StatusIdea       = "idea"
	StatusBacklog    = "backlog"
	StatusTodo       = "todo"
	StatusInProgress = "in-progress"
	// StatusValidating is work that is finished but still being checked; it
	// is open in every respect, exactly like StatusInProgress.
	StatusValidating = "validating"
	StatusDone       = "done"
	StatusCancelled  = "cancelled"
)

// Ongoing uses "N" rather than "O" so keys cannot be misread as zeros.
var keyPrefix = map[string]string{TypeOngoing: "N", TypeProject: "P", TypeTask: "T"}

var validStatuses = map[string]bool{
	StatusIdea: true, StatusBacklog: true, StatusTodo: true,
	StatusInProgress: true, StatusValidating: true, StatusDone: true, StatusCancelled: true,
}

// IsClosed reports whether a status counts as closed for UI purposes.
func IsClosed(status string) bool { return status == StatusDone || status == StatusCancelled }

// ValidationError is returned for client-caused failures (HTTP 400/409/404).
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func verr(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// ErrNotFound is returned when a row does not exist or is soft-deleted.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned when an operation conflicts with existing data.
var ErrConflict = errors.New("conflict")

// Store is the planner's data in one schema of a PostgreSQL database.
type Store struct {
	// Pool is the connection pool; its sessions' search path is Planner's
	// schema and then the portal's Core.
	Pool *pgxpool.Pool
}

// New makes a store over a pool opened with db.Open, whose schema has been
// migrated.
func New(pool *pgxpool.Pool) *Store { return &Store{Pool: pool} }

// querier is what a query needs of a connection: the pool and a transaction
// both have it.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// writeLockClass is the first half of the advisory lock write takes ("PLNR"
// in ASCII); the second is a hash of the schema's name, so that two schemas
// in one database (the tests' throwaway ones) do not wait for each other.
const writeLockClass int32 = 0x504c4e52

// write runs fn in a transaction that holds the schema's write lock until it
// ends: at most one such transaction runs at a time. The transaction is READ
// COMMITTED, so every statement in it sees what the holders before it
// committed.
func (s *Store) write(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext(current_schema()))`, writeLockClass); err != nil {
			return err
		}
		return fn(tx)
	})
}

// read runs fn's queries on one snapshot of the data, so that what they
// return fits together whatever is written meanwhile.
func (s *Store) read(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// constraintOf is the (lower-case) name of the constraint a failed statement
// violated, or "".
func constraintOf(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.ConstraintName
	}
	return ""
}

// stamp is a *_UTC column's value as the API writes it.
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func stampPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := stamp(*t)
	return &s
}

// noNUL refuses text with a NUL character in it, which PostgreSQL cannot
// store.
func noNUL(what, s string) error {
	if strings.ContainsRune(s, 0) {
		return verr("%s must not contain NUL characters", what)
	}
	return nil
}

func validDate(d string) bool {
	_, err := parseDate(d)
	return err == nil
}

// parseDate reads a YYYY-MM-DD date. Year 0000 is refused with the rest: the
// calendar PostgreSQL keeps dates in has none.
func parseDate(d string) (time.Time, error) {
	t, err := time.Parse("2006-01-02", d)
	if err == nil && t.Year() < 1 {
		err = fmt.Errorf("year %d is out of range", t.Year())
	}
	return t, err
}

// dateArg is a date as a query argument: nil for none.
func dateArg(d *string) any {
	if d == nil {
		return nil
	}
	t, err := parseDate(*d)
	if err != nil {
		return nil
	}
	return t
}

// Package db is Planner's schema: its migrations, and how they and the
// connection pool are set up over Burrow's db package, which has the runner
// and the backup (github.com/lopezec007/burrow/db).
//
// Planner's tables live in a schema of their own ("planner") of the database
// it shares with the portal and the other apps. Its sessions run with the
// search path "planner, core": tables are created and found in its own
// schema, and Users is the portal's, in Core, which the foreign keys to it
// point at.
//
// Migrations are the numbered .sql files in migrations/, applied in order,
// each in its own transaction, and recorded in the schema's own
// Schema_Migrations table. Every migration not recorded there is applied, so
// numbers may have gaps (work on two branches that each took a number) and
// one that arrives later with a lower number is still applied; a recorded
// version this build does not have stops it.
// A released migration is never edited: schema changes are new files.
// Before a schema already in use is migrated the service dumps it to a file
// (Backup).
package db

import (
	"context"
	"embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	burrow "github.com/lopezec007/burrow/db"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// migrationLock is the advisory lock that keeps two starting processes from
// migrating at once ("PLNR" in ASCII).
const migrationLock = 0x504c4e52

// KeepBackups is how many pre-migration backups are kept in the backup
// directory; older ones are removed after a new one is written.
const KeepBackups = 5

// backupPrefix starts the name of every pre-migration backup.
const backupPrefix = "planner-pre-migration"

// SearchPath is the search path of Planner's sessions when its tables are in
// the given schema: that schema, then the portal's.
func SearchPath(schema string) string { return schema + ", core" }

// Options are how Planner's sessions are set up. searchPath, when not empty,
// replaces the session's search_path (see SearchPath).
func Options(searchPath string) burrow.Options {
	return burrow.Options{App: "planner", SearchPath: searchPath}
}

// Open connects to the database at dsn (a postgres:// URL or a key=value
// connection string) with Planner's session settings.
func Open(ctx context.Context, dsn string, searchPath string) (*pgxpool.Pool, error) {
	return burrow.Open(ctx, dsn, Options(searchPath))
}

// Migrate brings the schema up to date and returns the names of the
// migrations it applied (none when already current).
func Migrate(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	return MigrateWith(ctx, pool, nil)
}

// MigrateWith is Migrate with a step in front: when a schema that is already
// in use (version `current` > 0) is about to be migrated, before runs first,
// and an error from it stops the migration with the schema untouched. The
// service uses it to back the schema up (see Backup). It is not called for a
// new, empty schema or when there is nothing to apply.
func MigrateWith(ctx context.Context, pool *pgxpool.Pool, before func(ctx context.Context, current, target int) error) ([]string, error) {
	m := burrow.Migrator{FS: migrationFS, Dir: "migrations", App: "planner", LockKey: migrationLock, Before: before}
	return m.Run(ctx, pool)
}

// Backup dumps Planner's schema of the database at dsn into dir (pg_dump's
// custom format; the schema alone, which is all Planner's role may read)
// and returns the file written: planner-pre-migration-<time>-v<version>.dump,
// where version is the schema version being left behind. Afterwards all but
// the newest KeepBackups such files are removed.
func Backup(ctx context.Context, dsn, dir, schema string, version int) (string, error) {
	return burrow.Backup(ctx, dsn, dir, burrow.BackupOptions{
		Schema: schema,
		Prefix: backupPrefix,
		Label:  fmt.Sprintf("v%d", version),
		Keep:   KeepBackups,
	})
}

// Target is the newest migration this build has: the schema version a
// migrated schema is at.
func Target() (int, error) {
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return 0, err
	}
	target := 0
	for _, e := range entries {
		var v int
		if _, err := fmt.Sscanf(e.Name(), "%d_", &v); err == nil && v > target {
			target = v
		}
	}
	return target, nil
}

// Version is the newest migration recorded in the schema the pool's sessions
// create things in; 0 when it has never been migrated.
func Version(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	var exists bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass(format('%I.schema_migrations', current_schema())) IS NOT NULL`).Scan(&exists); err != nil {
		return 0, err
	}
	if !exists {
		return 0, nil
	}
	var schema string
	if err := pool.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		return 0, err
	}
	var v int
	err := pool.QueryRow(ctx, `SELECT COALESCE(MAX(Version), 0) FROM `+pgx.Identifier{schema, "schema_migrations"}.Sanitize()).Scan(&v)
	return v, err
}

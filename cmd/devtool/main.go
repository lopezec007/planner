// Command devtool prepares throwaway databases for development and the
// end-to-end tests. It is not part of the installed service.
//
//	go run ./cmd/devtool reset <database-url>            drop everything in the database and re-apply the migrations
//	go run ./cmd/devtool users <database-url> NAME...    add users to the Core schema (the first becomes an admin)
//
// The made-up work of `make demo` and the end-to-end tests is not loaded
// here but through the API of a running Planner, by scripts/seed.sh, after
// `users` has added the people it is for.
//
// A scratch database is laid out as the real one is: schema core with the
// portal's tables (the users), as Burrow's own migrations make it, and schema
// planner with Planner's. Here one role owns both, so users can be put
// straight into Core, which in production only the portal can.
//
// Every command refuses to touch a database whose name does not end in _dev,
// _test or _e2e, so a slip of the hand cannot wipe the real planner.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lopezec007/burrow/core"

	"planner/internal/db"
)

// The schemas of a scratch database, as the installed service has them.
const (
	coreSchema = "core"
	appSchema  = "planner"
)

func main() {
	ok := len(os.Args) >= 3
	if ok {
		switch os.Args[1] {
		case "reset":
			ok = len(os.Args) == 3
		case "users":
			ok = len(os.Args) > 3
		default:
			ok = false
		}
	}
	if !ok {
		fmt.Fprintln(os.Stderr, "usage: devtool reset <database-url>\n       devtool users <database-url> NAME...")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], os.Args[3:]); err != nil {
		fmt.Fprintln(os.Stderr, "devtool:", err)
		os.Exit(1)
	}
}

// migrate brings both schemas up to date, creating them when missing: Core
// first, as the portal does it (its schema alone in the search path), then
// Planner's over the pool given. It returns how many migrations it applied.
func migrate(ctx context.Context, dsn string, pool *pgxpool.Pool) (int, error) {
	for _, schema := range []string{coreSchema, appSchema} {
		if _, err := pool.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+schema); err != nil {
			return 0, err
		}
	}
	corePool, err := db.Open(ctx, dsn, coreSchema)
	if err != nil {
		return 0, err
	}
	defer corePool.Close()
	inCore, err := core.Migrate(ctx, corePool)
	if err != nil {
		return 0, fmt.Errorf("the Core schema: %w", err)
	}
	own, err := db.Migrate(ctx, pool)
	if err != nil {
		return 0, err
	}
	return len(inCore) + len(own), nil
}

// addUsers adds the named users to Core (those not there yet). If Core then
// has no admin, its first person becomes one.
func addUsers(ctx context.Context, pool *pgxpool.Pool, names []string) error {
	for _, name := range names {
		if _, err := pool.Exec(ctx, `INSERT INTO Users (Name) SELECT $1::varchar
			WHERE NOT EXISTS (SELECT 1 FROM Users WHERE lower(Name) = lower($1::varchar))`, name); err != nil {
			return fmt.Errorf("user %q: %w", name, err)
		}
	}
	_, err := pool.Exec(ctx, `UPDATE Users SET Is_Admin = true
		WHERE ID = (SELECT MIN(ID) FROM Users WHERE NOT Is_Virtual) AND NOT EXISTS (SELECT 1 FROM Users WHERE Is_Admin)`)
	return err
}

func run(cmd, dsn string, args []string) error {
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return err
	}
	name := cfg.ConnConfig.Database
	if !strings.HasSuffix(name, "_dev") && !strings.HasSuffix(name, "_test") && !strings.HasSuffix(name, "_e2e") {
		return fmt.Errorf("refusing to touch database %q: its name must end in _dev, _test or _e2e", name)
	}
	pool, err := db.Open(ctx, dsn, db.SearchPath(appSchema))
	if err != nil {
		return err
	}
	defer pool.Close()

	switch cmd {
	case "reset":
		for _, schema := range []string{appSchema, coreSchema, "public"} {
			if _, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
				return err
			}
		}
		if _, err := pool.Exec(ctx, "CREATE SCHEMA public"); err != nil {
			return err
		}
		applied, err := migrate(ctx, dsn, pool)
		if err != nil {
			return err
		}
		fmt.Printf("reset %s (%d migrations applied)\n", name, applied)
	case "users":
		if _, err := migrate(ctx, dsn, pool); err != nil {
			return err
		}
		if err := addUsers(ctx, pool, args); err != nil {
			return err
		}
		fmt.Printf("users of %s: %s\n", name, strings.Join(args, ", "))
	}
	return nil
}

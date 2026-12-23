// Command planner serves the Planner task planning web application.
//
// Usage:
//
//	planner [-addr unix:/run/planner/planner.sock] [-db postgres:///burrow?host=/var/run/postgresql] [-schema planner]
//	        [-backup-dir DIR] [-static DIR] [-dev-user NAME]
//	planner -version
//	planner migrate [-db URL] [-schema planner] [-backup-dir DIR]
//	planner import-sqlite -from FILE [-db URL] [-schema planner] [-backup-dir DIR]
//
// The flags default to the environment variables PLANNER_ADDR,
// PLANNER_DATABASE_URL, PLANNER_SCHEMA, PLANNER_BACKUP_DIR,
// PLANNER_STATIC_DIR and PLANNER_DEV_USER.
//
// Planner is an app behind the Burrow portal (github.com/lopezec007/burrow).
// The portal does the HTTPS and the logging in, and passes each request on
// over a unix socket, saying whom it is from; Planner serves plain HTTP on
// that socket (-addr unix:...), which only the portal can reach, and has
// neither a certificate nor users or passwords of its own.
//
// Without a portal, for development and the end-to-end tests, -addr takes a
// TCP address and -dev-user the name of a user every request is then taken
// to be from (make run: -addr 127.0.0.1:8080 -dev-user Evan). On a TCP
// address without -dev-user the portal's headers are still believed, from
// anyone who can reach the port: the log says so.
//
// The data is in a schema of its own (-schema) of the database it shares
// with the portal, whose Core schema has the users. On start the schema is
// brought up to date from the migrations embedded in the binary
// (internal/db/migrations). A schema that already holds data is first dumped
// with pg_dump into the backup directory (-backup-dir, PLANNER_BACKUP_DIR;
// default $STATE_DIRECTORY/backups under systemd, else ./backups); if the
// dump fails the schema is left alone and the service does not start.
//
// While it runs, the service moves each Backlog item to To-Do on the item's
// start date (store.StartDue). Which day it is, it reads from the machine's
// clock and time zone.
//
// The two subcommands are the installer's. `planner migrate` does what a
// start does to the schema, and exits. `planner import-sqlite` copies the
// data of a Planner 1.x SQLite file into the migrated, still empty schema,
// once, when an installation moves behind the portal (internal/importer has
// the rules); it adds the file's users to the portal, so it runs as
// PostgreSQL's superuser.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lopezec007/burrow/app"
	"github.com/lopezec007/burrow/core"
	"github.com/lopezec007/burrow/ui"
	"github.com/lopezec007/burrow/web"

	"planner/internal/api"
	"planner/internal/db"
	"planner/internal/importer"
	"planner/internal/store"
)

//go:embed static
var staticFS embed.FS

// Version is the semantic version of this release and VersionDate the day it
// was cut. build is the git description, set via -ldflags "-X main.build=...".
const (
	Version     = "2.5.0"
	VersionDate = "2026-12-22"
)

var build = "dev"

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// defaultBackupDir is where backups go when nothing says otherwise: under
// the state directory systemd gives the service (/var/lib/planner), else
// ./backups.
func defaultBackupDir() string {
	if dir, _, _ := strings.Cut(os.Getenv("STATE_DIRECTORY"), ":"); dir != "" {
		return filepath.Join(dir, "backups")
	}
	return "backups"
}

// schemaRE is what a schema name may be: it goes into the search path as it is.
var schemaRE = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// dbFlags are the flags the service and both subcommands share.
type dbFlags struct {
	dsn, schema, backupDir *string
}

func addDBFlags(fs *flag.FlagSet, backupUse string) dbFlags {
	return dbFlags{
		dsn:       fs.String("db", envOr("PLANNER_DATABASE_URL", "postgres:///burrow?host=/var/run/postgresql"), "PostgreSQL connection URL"),
		schema:    fs.String("schema", envOr("PLANNER_SCHEMA", "planner"), "the schema holding Planner's tables (the portal's users are in schema core)"),
		backupDir: fs.String("backup-dir", envOr("PLANNER_BACKUP_DIR", defaultBackupDir()), backupUse),
	}
}

// open checks the schema's name and connects.
func (f dbFlags) open(ctx context.Context) *pgxpool.Pool {
	if !schemaRE.MatchString(*f.schema) {
		log.Fatalf("-schema (PLANNER_SCHEMA) %q is not a schema name (lower-case letters, digits and _)", *f.schema)
	}
	pool, err := db.Open(ctx, *f.dsn, db.SearchPath(*f.schema))
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	return pool
}

// migrate brings the schema up to date. A schema already in use is dumped to
// a file before it is changed; without the dump there is no migration.
func (f dbFlags) migrate(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	return db.MigrateWith(ctx, pool, func(ctx context.Context, current, target int) error {
		if *f.backupDir == "off" {
			log.Printf("migrating the schema from version %d to %d WITHOUT a backup (the backup directory is \"off\")", current, target)
			return nil
		}
		log.Printf("schema version %d is behind this build's %d: backing the schema up before migrating", current, target)
		path, err := db.Backup(ctx, *f.dsn, *f.backupDir, *f.schema, current)
		if err != nil {
			return fmt.Errorf("backup before migration failed, so nothing was changed: %w (fix this, or set PLANNER_BACKUP_DIR=off to migrate without a backup)", err)
		}
		log.Printf("schema %s backed up to %s (restore with pg_restore; see README)", *f.schema, path)
		return nil
	})
}

const schemaBackupUse = `where the schema is dumped before a migration ("off" = migrate without a backup)`

// devUser finds the Core user every request is to be taken as (-dev-user).
// A name that is no one's is an error that lists who there is.
func devUser(ctx context.Context, pool *pgxpool.Pool, name string) (core.User, error) {
	u, err := core.UserByName(ctx, pool, name)
	if !errors.Is(err, core.ErrNoUser) {
		return u, err
	}
	users, err := core.Users(ctx, pool)
	if err != nil {
		return core.User{}, err
	}
	if len(users) == 0 {
		return core.User{}, fmt.Errorf("there is no user %q: the Core schema has no users yet (make demo loads some)", name)
	}
	names := make([]string, len(users))
	for i, u := range users {
		names[i] = u.Name
	}
	return core.User{}, fmt.Errorf("there is no user %q; the users are: %s", name, strings.Join(names, ", "))
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "migrate":
			migrateCmd(os.Args[2:])
			return
		case "import-sqlite":
			importCmd(os.Args[2:])
			return
		}
	}
	serve()
}

// migrateCmd is `planner migrate`: what a start does to the schema, alone.
func migrateCmd(args []string) {
	fs := flag.NewFlagSet("planner migrate", flag.ExitOnError)
	f := addDBFlags(fs, schemaBackupUse)
	fs.Parse(args)
	if fs.NArg() > 0 {
		log.Fatalf("planner migrate takes flags only, not %q", fs.Arg(0))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool := f.open(ctx)
	defer pool.Close()
	applied, err := f.migrate(ctx, pool)
	if err != nil {
		log.Fatalf("migrate database: %v", err)
	}
	for _, name := range applied {
		log.Printf("applied schema migration %s", name)
	}
	if len(applied) == 0 {
		log.Printf("schema %s is up to date", *f.schema)
	}
}

// importCmd is `planner import-sqlite`.
func importCmd(args []string) {
	fs := flag.NewFlagSet("planner import-sqlite", flag.ExitOnError)
	f := addDBFlags(fs, `where the SQLite file is copied before the import ("off" = no copy)`)
	from := fs.String("from", "", "the Planner 1.x SQLite file (planner.db); it is read, never changed")
	fs.Parse(args)
	if *from == "" || fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: planner import-sqlite -from FILE [-db URL] [-schema planner] [-backup-dir DIR]")
		os.Exit(2)
	}
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool := f.open(ctx)
	defer pool.Close()
	if _, err := os.Stat(*from); err != nil {
		log.Fatalf("import-sqlite: %v", err)
	}
	if *f.backupDir != "off" {
		copied, err := importer.BackupFile(*from, *f.backupDir)
		if err != nil {
			log.Fatalf("import-sqlite: copying %s into the backup directory failed, so nothing was imported: %v (fix this, or pass -backup-dir off)", *from, err)
		}
		fmt.Printf("Copied %s to %s.\n", *from, copied)
	}
	rep, err := importer.Run(ctx, pool, *from)
	if err != nil {
		log.Fatalf("import-sqlite: %v\nNothing was imported.", err)
	}
	fmt.Printf("Imported %s into schema %s.\n", *from, *f.schema)
	rep.Print(os.Stdout)
}

func serve() {
	f := addDBFlags(flag.CommandLine, schemaBackupUse)
	addr := flag.String("addr", envOr("PLANNER_ADDR", "unix:/run/planner/planner.sock"), `listen address: "unix:PATH" for the socket the Burrow portal reaches Planner on, or "host:port" (development)`)
	staticDir := flag.String("static", envOr("PLANNER_STATIC_DIR", ""), "serve the UI from this directory instead of the copy built into the binary (for development)")
	devName := flag.String("dev-user", envOr("PLANNER_DEV_USER", ""), "take every request to be from this user (a name in the Core schema) instead of asking the portal's headers: development and tests only")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("planner %s (%s, build %s)\n", Version, VersionDate, build)
		return
	}
	if flag.NArg() > 0 {
		log.Fatalf("unknown command %q (the commands are migrate and import-sqlite; without one Planner serves)", flag.Arg(0))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool := f.open(ctx)
	defer pool.Close()

	applied, err := f.migrate(ctx, pool)
	if err != nil {
		log.Fatalf("migrate database: %v", err)
	}
	for _, name := range applied {
		log.Printf("applied schema migration %s", name)
	}

	var dev core.User
	if *devName != "" {
		if dev, err = devUser(ctx, pool, *devName); err != nil {
			log.Fatalf("-dev-user (PLANNER_DEV_USER): %v", err)
		}
	}

	// The UI: Planner's own files, with the front end it shares with the
	// portal and the other apps under _ui/.
	var static fs.FS
	if *staticDir != "" {
		static = os.DirFS(*staticDir)
		log.Printf("serving the UI from %s", *staticDir)
	} else if static, err = fs.Sub(staticFS, "static"); err != nil {
		log.Fatal(err)
	}
	static = web.Mount(static, map[string]fs.FS{"_ui": ui.FS})

	srv := api.New(store.New(pool))
	srv.Info = api.Info{Version: Version, Date: VersionDate, Build: build}
	srv.DevUser = dev.ID
	srv.Stop = ctx.Done()
	mux := http.NewServeMux()
	// (The API compresses its own answers, all but the event stream.)
	mux.Handle("/api/", srv.Handler())
	mux.Handle("/", web.Static(static, *staticDir != ""))

	ln, err := app.Listen(*addr)
	if err != nil {
		log.Fatal(err)
	}
	switch {
	case dev.ID != 0:
		log.Printf("WARNING: -dev-user: every request is taken to be from %s, with no login at all (development and tests only)", dev.Name)
	case !app.IsUnix(ln):
		log.Printf("WARNING: listening on a TCP address without -dev-user: whatever can reach %s can claim to be any user. Behind the Burrow portal Planner listens on a unix socket (PLANNER_ADDR=unix:/run/planner/planner.sock)", ln.Addr())
	}

	// Backlog items move to To-Do on their start date, whoever is looking.
	go srv.RunStartDue(ctx)

	log.Printf("planner %s (%s) listening on %s (schema %s)", Version, build, *addr, *f.schema)
	if err := app.Serve(ctx, ln, app.SecurityHeaders(mux)); err != nil {
		log.Fatal(err)
	}
}

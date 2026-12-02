package db_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/lopezec007/burrow/core"

	"planner/internal/db"
	"planner/internal/testdb"
)

var ctx = context.Background()

func TestMigrate(t *testing.T) {
	pool := testdb.EmptyPool(t)
	if v, err := db.Version(ctx, pool); err != nil || v != 0 {
		t.Fatalf("version of an empty schema: %d %v", v, err)
	}
	applied, err := db.Migrate(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != len(entries) || applied[0] != "0001_schema.sql" {
		t.Fatalf("applied %v of %d files", applied, len(entries))
	}
	target, err := db.Target()
	if err != nil || target != len(entries) {
		t.Fatalf("target %d %v, with %d files", target, err, len(entries))
	}
	if v, err := db.Version(ctx, pool); err != nil || v != target {
		t.Fatalf("version after migrating: %d %v, want %d", v, err, target)
	}
	// Again: nothing to do, and the step in front of a migration is not run.
	applied, err = db.MigrateWith(ctx, pool, func(context.Context, int, int) error {
		t.Error("the backup step ran with nothing to migrate")
		return nil
	})
	if err != nil || len(applied) != 0 {
		t.Fatalf("a second run: %v %v", applied, err)
	}
	// Everything is in the schema the session works in (whatever its name:
	// here it is not "planner"), and the users are not.
	var users string
	if err := pool.QueryRow(ctx, `SELECT n.nspname || '.' || c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.oid = to_regclass('Users')`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	var tables int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema()`).Scan(&tables); err != nil || tables != 12 {
		t.Fatalf("%d tables in Planner's schema, want 11 and Schema_Migrations (%v)", tables, err)
	}
	if !strings.HasSuffix(users, "_core.users") {
		t.Fatalf("Users resolves to %s", users)
	}
}

// A schema with a Users table of its own is not one Planner 2.0 can use
// (its users are the portal's), and is left as it is.
func TestMigrateRefusesOwnUsers(t *testing.T) {
	pool := testdb.EmptyPool(t)
	var schema string
	if err := pool.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE `+schema+`.Users (ID int)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, pool); err == nil || !strings.Contains(err.Error(), "Users table of its own") {
		t.Fatalf("migrating a schema with its own Users: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = 'items'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the refused migration left tables behind: %d %v", n, err)
	}
}

// The suite's naming: constraints and indexes say what they are, time
// stamps their zone, flags that they are flags; and what is only a user's
// goes with the user, while work keeps its owner from being deleted.
func TestConventions(t *testing.T) {
	pool := testdb.NewPool(t)
	rows, err := pool.Query(ctx, `
		SELECT 'constraint', c.contype::text, c.conname::text, r.relname::text
		  FROM pg_constraint c JOIN pg_class r ON r.oid = c.conrelid
		 WHERE c.connamespace = current_schema()::regnamespace AND c.contype IN ('p', 'u', 'f', 'c') AND r.relname <> 'schema_migrations'
		UNION ALL
		SELECT 'index', CASE WHEN x.indisprimary THEN 'p' WHEN x.indisunique THEN 'u' ELSE 'i' END, i.relname::text, r.relname::text
		  FROM pg_index x JOIN pg_class i ON i.oid = x.indexrelid JOIN pg_class r ON r.oid = x.indrelid
		 WHERE i.relnamespace = current_schema()::regnamespace AND r.relname <> 'schema_migrations'`)
	if err != nil {
		t.Fatal(err)
	}
	prefix := map[string]string{"p": "pk_", "u": "un_", "f": "fk_", "c": "ck_", "i": "ix_"}
	seen := 0
	for rows.Next() {
		var kind, typ, name, table string
		if err := rows.Scan(&kind, &typ, &name, &table); err != nil {
			t.Fatal(err)
		}
		seen++
		if want := prefix[typ] + table; !strings.HasPrefix(name, want) {
			t.Errorf("%s %s on %s: its name should start with %s", kind, name, table, want)
		}
	}
	rows.Close()
	if seen < 40 {
		t.Fatalf("only %d constraints and indexes found", seen)
	}

	rows, err = pool.Query(ctx, `SELECT table_name::text, column_name::text, data_type::text FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name <> 'schema_migrations'`)
	if err != nil {
		t.Fatal(err)
	}
	lower := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	for rows.Next() {
		var table, col, typ string
		if err := rows.Scan(&table, &col, &typ); err != nil {
			t.Fatal(err)
		}
		isStamp, isFlag := strings.HasPrefix(typ, "timestamp"), typ == "boolean"
		if isStamp != strings.HasSuffix(col, "_utc") {
			t.Errorf("%s.%s is %s: time stamps, and only they, end in _UTC", table, col, typ)
		}
		if isStamp && typ != "timestamp without time zone" {
			t.Errorf("%s.%s is %s, not timestamp(0)", table, col, typ)
		}
		if isFlag != strings.HasPrefix(col, "is_") {
			t.Errorf("%s.%s is %s: flags, and only they, start with Is_", table, col, typ)
		}
		if !lower.MatchString(col) || !lower.MatchString(table) {
			t.Errorf("%s.%s: a quoted identifier", table, col)
		}
	}
	rows.Close()

	// The foreign keys to the portal's users, and what a deleted user does to them.
	rows, err = pool.Query(ctx, `
		SELECT c.conname::text, c.confdeltype::text
		  FROM pg_constraint c JOIN pg_class r ON r.oid = c.confrelid JOIN pg_namespace n ON n.oid = r.relnamespace
		 WHERE c.contype = 'f' AND c.connamespace = current_schema()::regnamespace AND r.relname = 'users' AND n.nspname = current_schema() || '_core'`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for rows.Next() {
		var name, action string
		if err := rows.Scan(&name, &action); err != nil {
			t.Fatal(err)
		}
		got[name] = action
	}
	rows.Close()
	want := map[string]string{
		"fk_items_owner_id": "a", "fk_items_assignee_id": "a", // work stays, and keeps its people
		"fk_user_profiles_user_id": "c", "fk_user_prefs_user_id": "c", "fk_scratch_pads_user_id": "c",
		"fk_user_bookmarks_user_id": "c",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("foreign keys to Users (a = refuse, c = cascade):\n got %v\nwant %v", got, want)
	}
}

// The backup before a migration is of Planner's schema alone.
func TestBackup(t *testing.T) {
	dsn := os.Getenv(testdb.EnvVar)
	if dsn == "" {
		t.Skip(testdb.EnvVar + " is not set; skipping database test")
	}
	pgRestore, err := exec.LookPath("pg_restore")
	if err != nil {
		t.Skip("pg_restore is not installed; skipping the backup test")
	}
	// A database of its own: other tests create and drop schemas in the shared
	// one while they run, which a dump in progress trips over.
	admin := testdb.NewPool(t)
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("planner_backup_%d_test", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Skipf("cannot create a scratch database for the dump: %v", err)
	}
	t.Cleanup(func() { admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)") })
	dsn = strings.Replace(dsn, "/"+cfg.ConnConfig.Database, "/"+name, 1)

	// Laid out as the real database is.
	scratch, err := db.Open(ctx, dsn, db.SearchPath("planner"))
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{`CREATE SCHEMA core`, `CREATE SCHEMA planner`} {
		if _, err := scratch.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	corePool, err := db.Open(ctx, dsn, "core")
	if err != nil {
		t.Fatal(err)
	}
	_, err = core.Migrate(ctx, corePool)
	corePool.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, scratch); err != nil {
		t.Fatal(err)
	}
	scratch.Close()

	dir := filepath.Join(t.TempDir(), "backups") // created on demand
	path, err := db.Backup(ctx, dsn, dir, "planner", 1)
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	info, err := os.Stat(path)
	base := filepath.Base(path)
	if err != nil || info.Mode().Perm() != 0o600 || !strings.HasPrefix(base, "planner-pre-migration-20") || !strings.HasSuffix(base, "-v1.dump") {
		t.Fatalf("backup file %s: %v, %v", path, info, err)
	}
	toc, err := exec.Command(pgRestore, "--list", path).Output()
	if err != nil {
		t.Fatalf("pg_restore --list: %v", err)
	}
	if !strings.Contains(string(toc), "TABLE planner items") || !strings.Contains(string(toc), "fk_items_owner_id") || !strings.Contains(string(toc), "TABLE DATA planner attachments") {
		t.Errorf("the dump lacks Planner's tables or its foreign key to the users:\n%s", toc)
	}
	if strings.Contains(string(toc), "TABLE core ") {
		t.Errorf("the dump holds the portal's tables:\n%s", toc)
	}
}

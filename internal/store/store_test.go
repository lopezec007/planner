package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	burrowtest "github.com/lopezec007/burrow/testdb"

	"planner/internal/db"
)

var ctx = context.Background()

// openTest returns a store over a throwaway pair of schemas: Planner's,
// migrated, and the portal's Core (see internal/testdb, which the tests of
// other packages use; it imports this one).
func openTest(t *testing.T) *Store {
	t.Helper()
	o := db.Options("")
	pool := burrowtest.New(t, burrowtest.Options{EnvVar: "PLANNER_TEST_DATABASE_URL", App: o.App, Loc: o.Loc, Params: o.Params})
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return New(pool)
}

// addUser adds a user to Core, as the portal would, and returns them as
// Planner sees them.
func addUser(t *testing.T, s *Store, name string) *User {
	t.Helper()
	u, err := s.GetUser(ctx, burrowtest.AddUser(t, s.Pool, name))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// exec runs a statement behind the store's back.
func exec(t *testing.T, s *Store, sql string, args ...any) {
	t.Helper()
	if _, err := s.Pool.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// count returns the number a query selects.
func count(t *testing.T, s *Store, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := s.Pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// violates reports whether err is PostgreSQL refusing a statement for the
// named constraint.
func violates(err error, constraint string) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.ConstraintName == constraint
}

func str(s string) *string { return &s }
func i64(i int64) *int64   { return &i }
func in(i int) *int        { return &i }
func b(v bool) *bool       { return &v }

func mustCreate(t *testing.T, s *Store, typ string, p Patch) *Item {
	t.Helper()
	it, err := s.CreateItem(ctx, NewItem{Type: typ, Patch: p})
	if err != nil {
		t.Fatalf("create %s: %v", typ, err)
	}
	return it
}

func TestKeysIncrementPerTypeAndNeverReuse(t *testing.T) {
	s := openTest(t)
	o1 := mustCreate(t, s, TypeOngoing, Patch{Title: str("Maint")})
	p1 := mustCreate(t, s, TypeProject, Patch{Title: str("Proj")})
	o2 := mustCreate(t, s, TypeOngoing, Patch{Title: str("Finance")})
	if o1.Key != "N-1" || p1.Key != "P-1" || o2.Key != "N-2" {
		t.Fatalf("keys: %s %s %s", o1.Key, p1.Key, o2.Key)
	}
	if err := s.DeleteItem(ctx, o2.ID); err != nil {
		t.Fatal(err)
	}
	o3 := mustCreate(t, s, TypeOngoing, Patch{Title: str("Again")})
	if o3.Key != "N-3" {
		t.Fatalf("expected N-3 after delete, got %s", o3.Key)
	}
}

func TestDefaultsAndValidation(t *testing.T) {
	s := openTest(t)
	o := mustCreate(t, s, TypeOngoing, Patch{Title: str("Bucket")})
	if o.Status != nil {
		t.Fatal("ongoing should have no status")
	}
	tk := mustCreate(t, s, TypeTask, Patch{Title: str("T"), ParentID: i64(o.ID)})
	if *tk.Urgency != 5 || *tk.Importance != 5 || *tk.Status != StatusTodo || tk.Blocked {
		t.Fatalf("task defaults wrong: %+v", tk)
	}
	cases := []struct {
		name string
		typ  string
		p    Patch
	}{
		{"no title", TypeOngoing, Patch{}},
		{"blank title", TypeOngoing, Patch{Title: str("  ")}},
		{"task no parent", TypeTask, Patch{Title: str("x")}},
		{"task parent is task", TypeTask, Patch{Title: str("x"), ParentID: i64(tk.ID)}},
		{"project with parent", TypeProject, Patch{Title: str("x"), ParentID: i64(o.ID)}},
		{"ongoing with status", TypeOngoing, Patch{Title: str("x"), Status: str(StatusTodo)}},
		{"ongoing with date", TypeOngoing, Patch{Title: str("x"), StartDate: str("2026-01-01")}},
		{"project with urgency", TypeProject, Patch{Title: str("x"), Urgency: in(3)}},
		{"bad status", TypeProject, Patch{Title: str("x"), Status: str("nope")}},
		{"bad date", TypeProject, Patch{Title: str("x"), EndDate: str("01/02/2026")}},
		{"urgency range", TypeTask, Patch{Title: str("x"), ParentID: i64(o.ID), Urgency: in(11)}},
		{"missing owner", TypeTask, Patch{Title: str("x"), ParentID: i64(o.ID), OwnerID: i64(999)}},
		{"task with colour", TypeTask, Patch{Title: str("x"), ParentID: i64(o.ID), Color: str("#112233")}},
		{"bad colour", TypeProject, Patch{Title: str("x"), Color: str("red")}},
	}
	for _, c := range cases {
		_, err := s.CreateItem(ctx, NewItem{Type: c.typ, Patch: c.p})
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%s: expected validation error, got %v", c.name, err)
		}
	}
}

func TestItemColor(t *testing.T) {
	s := openTest(t)
	p := mustCreate(t, s, TypeProject, Patch{Title: str("Plain")})
	if p.Color != "" {
		t.Fatalf("new items have no colour of their own, got %q", p.Color)
	}
	p2 := mustCreate(t, s, TypeProject, Patch{Title: str("Teal"), Color: str("#2a9d8f")})
	if p2.Color != "#2a9d8f" {
		t.Fatalf("colour on create: %q", p2.Color)
	}
	p2, err := s.UpdateItem(ctx, p2.ID, Patch{Color: str("#AABBCC")})
	if err != nil || p2.Color != "#AABBCC" {
		t.Fatalf("colour update: %q %v", p2.Color, err)
	}
	p2, err = s.UpdateItem(ctx, p2.ID, Patch{Color: str("")})
	if err != nil || p2.Color != "" {
		t.Fatalf("colour clear: %q %v", p2.Color, err)
	}
	var ve *ValidationError
	if _, err := s.UpdateItem(ctx, p2.ID, Patch{Color: str("#12")}); !errors.As(err, &ve) {
		t.Fatalf("bad colour: %v", err)
	}
	tk := mustCreate(t, s, TypeTask, Patch{Title: str("T"), ParentID: i64(p.ID)})
	if _, err := s.UpdateItem(ctx, tk.ID, Patch{Color: str("#112233")}); !errors.As(err, &ve) {
		t.Fatalf("task colour: %v", err)
	}
	items, _ := s.ListItems(ctx)
	if items[1].Color != "" || items[0].Title != "Plain" {
		t.Fatalf("list: %+v", items)
	}
}

func TestAssigneeSetAndClear(t *testing.T) {
	s := openTest(t)
	u := addUser(t, s, "Evan")
	p := mustCreate(t, s, TypeProject, Patch{Title: str("P"), AssigneeID: i64(u.ID)})
	if p.AssigneeID == nil || *p.AssigneeID != u.ID {
		t.Fatal("assignee should be user")
	}
	p, _ = s.UpdateItem(ctx, p.ID, Patch{ClearAssignee: true})
	if p.AssigneeID != nil {
		t.Fatal("assignee should be cleared")
	}
}

func TestStatusHistoryAndClosedAt(t *testing.T) {
	s := openTest(t)
	p := mustCreate(t, s, TypeProject, Patch{Title: str("P"), Status: str(StatusBacklog)})
	if p.ClosedAt != nil {
		t.Fatal("not closed yet")
	}
	p, _ = s.UpdateItem(ctx, p.ID, Patch{Status: str(StatusInProgress)})
	p, _ = s.UpdateItem(ctx, p.ID, Patch{Title: str("renamed")}) // no status change
	p, _ = s.UpdateItem(ctx, p.ID, Patch{Status: str(StatusDone)})
	if p.ClosedAt == nil {
		t.Fatal("expected closed_at")
	}
	h, err := s.History(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 3 || h[0].Status != StatusBacklog || h[1].Status != StatusInProgress || h[2].Status != StatusDone {
		t.Fatalf("history: %+v", h)
	}
	if h[2].ChangedAt != *p.ClosedAt {
		t.Fatal("closed_at should match last history entry")
	}
	p, _ = s.UpdateItem(ctx, p.ID, Patch{Status: str(StatusTodo)})
	if p.ClosedAt != nil {
		t.Fatal("reopened item should not have closed_at")
	}
}

func TestSoftDeleteCascadesAndHides(t *testing.T) {
	s := openTest(t)
	p := mustCreate(t, s, TypeProject, Patch{Title: str("P")})
	tk := mustCreate(t, s, TypeTask, Patch{Title: str("T"), ParentID: i64(p.ID)})
	if err := s.DeleteItem(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{p.ID, tk.ID} {
		if _, err := s.GetItem(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("item %d should be hidden, got %v", id, err)
		}
	}
	items, _ := s.ListItems(ctx)
	if len(items) != 0 {
		t.Fatalf("expected no items, got %d", len(items))
	}
	if err := s.DeleteItem(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("double delete should be not found")
	}
	// Row still exists in the DB.
	if n := count(t, s, `SELECT COUNT(*) FROM Items`); n != 2 {
		t.Fatalf("rows should remain, got %d", n)
	}
	// Cannot parent a new task under a deleted project.
	_, err := s.CreateItem(ctx, NewItem{Type: TypeTask, Patch: Patch{Title: str("x"), ParentID: i64(p.ID)}})
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestReorder(t *testing.T) {
	s := openTest(t)
	a := mustCreate(t, s, TypeOngoing, Patch{Title: str("a")})
	bb := mustCreate(t, s, TypeOngoing, Patch{Title: str("b")})
	c := mustCreate(t, s, TypeOngoing, Patch{Title: str("c")})
	p := mustCreate(t, s, TypeProject, Patch{Title: str("p")})
	t1 := mustCreate(t, s, TypeTask, Patch{Title: str("t1"), ParentID: i64(p.ID)})
	t2 := mustCreate(t, s, TypeTask, Patch{Title: str("t2"), ParentID: i64(p.ID)})

	if err := s.Reorder(ctx, []int64{c.ID, a.ID}); err != nil {
		t.Fatal(err)
	}
	items, _ := s.ListItems(ctx)
	var top []string
	for _, it := range items {
		if it.ParentID == nil {
			top = append(top, it.Title)
		}
	}
	if got := top[0] + top[1] + top[2] + top[3]; got != "cabp" {
		t.Fatalf("order: %v", top)
	}
	_ = bb
	if err := s.Reorder(ctx, []int64{t1.ID, a.ID}); err == nil {
		t.Fatal("mixed parents should fail")
	}
	if err := s.Reorder(ctx, []int64{t2.ID, t1.ID}); err != nil {
		t.Fatal(err)
	}
	items, _ = s.ListItems(ctx)
	var tasks []string
	for _, it := range items {
		if it.Type == TypeTask {
			tasks = append(tasks, it.Title)
		}
	}
	if tasks[0] != "t2" || tasks[1] != "t1" {
		t.Fatalf("task order: %v", tasks)
	}
}

func TestReparentMovesToEnd(t *testing.T) {
	s := openTest(t)
	p1 := mustCreate(t, s, TypeProject, Patch{Title: str("p1")})
	p2 := mustCreate(t, s, TypeProject, Patch{Title: str("p2")})
	x := mustCreate(t, s, TypeTask, Patch{Title: str("x"), ParentID: i64(p1.ID)})
	mustCreate(t, s, TypeTask, Patch{Title: str("y"), ParentID: i64(p2.ID)})
	x, err := s.UpdateItem(ctx, x.ID, Patch{ParentID: i64(p2.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if *x.ParentID != p2.ID || x.SortOrder != 1 {
		t.Fatalf("reparent: %+v", x)
	}
}

func TestSettings(t *testing.T) {
	s := openTest(t)
	st, err := s.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st["week_start"] != "6" || st["color_task"] != "" || st["default_status"] != StatusTodo {
		t.Fatalf("defaults: %v", st)
	}
	st, err = s.UpdateSettings(ctx, map[string]string{"week_start": "1", "color_task": "#123456"})
	if err != nil {
		t.Fatal(err)
	}
	if st["week_start"] != "1" || st["color_task"] != "#123456" || st["color_ongoing"] != SettingDefaults["color_ongoing"] {
		t.Fatalf("updated: %v", st)
	}
	for _, bad := range []map[string]string{{"week_start": "7"}, {"color_project": "blue"}, {"nope": "x"}, {"urgency_colors": `["#fff"]`}, {"importance_colors": `["x","","","","","","","","","",""]`}, {"date_alert_days": "x"}, {"hl_warn_color": ""}, {"default_status": "open"}, {"default_status": ""}, {"default_status": "Todo"}} {
		var ve *ValidationError
		if _, err := s.UpdateSettings(ctx, bad); !errors.As(err, &ve) {
			t.Fatalf("%v: expected validation error, got %v", bad, err)
		}
	}
	st, err = s.UpdateSettings(ctx, map[string]string{"urgency_colors": `["#000000","","","","","","","","","","#ffffff"]`})
	if err != nil || st["urgency_colors"] != `["#000000","","","","","","","","","","#ffffff"]` || st["importance_colors"] != DefaultRamp {
		t.Fatalf("ramps: %v %v", st, err)
	}
	// Clearing a colour restores "no tint".
	st, _ = s.UpdateSettings(ctx, map[string]string{"color_task": ""})
	if st["color_task"] != "" {
		t.Fatal("clear failed")
	}
	// How long closed items stay in the Active template: 14 days by default, 0 to 365.
	if st["closed_days"] != "14" {
		t.Fatalf("closed_days default: %q", st["closed_days"])
	}
	for _, want := range []string{"0", "7", "365"} {
		if st, err = s.UpdateSettings(ctx, map[string]string{"closed_days": want}); err != nil || st["closed_days"] != want {
			t.Fatalf("closed_days %q: %v %v", want, st["closed_days"], err)
		}
	}
	for _, bad := range []string{"", "-1", "366", "x", "1.5", "07", " 7"} {
		var ve *ValidationError
		if _, err := s.UpdateSettings(ctx, map[string]string{"closed_days": bad}); !errors.As(err, &ve) {
			t.Fatalf("closed_days %q: expected validation error, got %v", bad, err)
		}
	}
	// Every status is an acceptable default for new items.
	for _, want := range []string{StatusIdea, StatusBacklog, StatusTodo, StatusInProgress, StatusValidating, StatusDone, StatusCancelled} {
		st, err = s.UpdateSettings(ctx, map[string]string{"default_status": want})
		if err != nil || st["default_status"] != want {
			t.Fatalf("default_status %q: %v %v", want, st["default_status"], err)
		}
	}
}

func TestDependencies(t *testing.T) {
	s := openTest(t)
	o := mustCreate(t, s, TypeOngoing, Patch{Title: str("bucket")})
	p1 := mustCreate(t, s, TypeProject, Patch{Title: str("p1")})
	p2 := mustCreate(t, s, TypeProject, Patch{Title: str("p2")})
	t1 := mustCreate(t, s, TypeTask, Patch{Title: str("t1"), ParentID: i64(o.ID)})
	t2 := mustCreate(t, s, TypeTask, Patch{Title: str("t2"), ParentID: i64(p1.ID)})

	must := func(a, b int64) {
		t.Helper()
		if err := s.AddDependency(ctx, a, b); err != nil {
			t.Fatalf("add %d->%d: %v", a, b, err)
		}
	}
	must(t1.ID, p1.ID) // task blocks project
	must(p1.ID, t2.ID) // project blocks task
	must(p1.ID, p2.ID) // project blocks project
	must(t2.ID, p2.ID) // task blocks project (second blocker of p2)
	must(t1.ID, p1.ID) // duplicate is fine

	var ve *ValidationError
	bad := []struct {
		name string
		a, b int64
	}{
		{"self", t1.ID, t1.ID},
		{"ongoing", o.ID, t1.ID},
		{"mutual", p1.ID, t1.ID},
		{"cycle", p2.ID, t1.ID},
		{"missing", 999, t1.ID},
	}
	for _, c := range bad {
		if err := s.AddDependency(ctx, c.a, c.b); !errors.As(err, &ve) {
			t.Errorf("%s: expected validation error, got %v", c.name, err)
		}
	}

	got, _ := s.GetItem(ctx, p2.ID)
	if len(got.BlockedBy) != 2 || got.BlockedBy[0] != p1.ID || got.BlockedBy[1] != t2.ID || len(got.Blocks) != 0 {
		t.Fatalf("p2 deps: %+v", got)
	}
	got, _ = s.GetItem(ctx, p1.ID)
	if len(got.Blocks) != 2 || len(got.BlockedBy) != 1 {
		t.Fatalf("p1 deps: %+v", got)
	}
	items, _ := s.ListItems(ctx)
	for _, it := range items {
		if it.ID == t1.ID && (len(it.Blocks) != 1 || it.Blocks[0] != p1.ID) {
			t.Fatalf("t1 from list: %+v", it)
		}
	}

	// Deleting an item hides its edges; removing an edge is idempotent.
	if err := s.DeleteItem(ctx, t2.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetItem(ctx, p2.ID)
	if len(got.BlockedBy) != 1 {
		t.Fatalf("p2 after delete: %+v", got.BlockedBy)
	}
	if err := s.RemoveDependency(ctx, p1.ID, p2.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveDependency(ctx, p1.ID, p2.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetItem(ctx, p2.ID)
	if len(got.BlockedBy) != 0 {
		t.Fatalf("p2 after remove: %+v", got.BlockedBy)
	}
	// With the edge gone, the reverse direction is allowed.
	must(p2.ID, p1.ID)
}

func TestRestoreItem(t *testing.T) {
	s := openTest(t)
	p := mustCreate(t, s, TypeProject, Patch{Title: str("P")})
	t1 := mustCreate(t, s, TypeTask, Patch{Title: str("t1"), ParentID: i64(p.ID)})
	t2 := mustCreate(t, s, TypeTask, Patch{Title: str("t2"), ParentID: i64(p.ID)})
	// t2 deleted on its own first, then the project cascades t1.
	if err := s.DeleteItem(ctx, t2.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteItem(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	// A task under a deleted parent cannot be restored alone.
	var ve *ValidationError
	if err := s.RestoreItem(ctx, t1.ID); !errors.As(err, &ve) {
		t.Fatalf("expected validation error, got %v", err)
	}
	if err := s.RestoreItem(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetItem(ctx, p.ID); err != nil {
		t.Fatal("project should be live")
	}
	if _, err := s.GetItem(ctx, t1.ID); err != nil {
		t.Fatal("t1 (same cascade) should be live")
	}
	if _, err := s.GetItem(ctx, t2.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("t2 (deleted separately) should stay deleted")
	}
	if err := s.RestoreItem(ctx, t2.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreItem(ctx, t2.ID); err != nil {
		t.Fatal("restoring a live item is a no-op")
	}
	if err := s.RestoreItem(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing item")
	}
}

func TestUserPrefs(t *testing.T) {
	s := openTest(t)
	u := addUser(t, s, "Evan")
	prefs, err := s.UserPrefs(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(prefs) != len(PrefDefaults) || prefs["view"] != "table" || prefs["sort"] != "[]" || prefs["bar_color"] != "assignee" {
		t.Fatalf("defaults: %v", prefs)
	}
	prefs, err = s.UpdateUserPrefs(ctx, u.ID, map[string]string{
		"view": "timeline", "narrow": "1", "collapsed": "[3, 7]",
		"sort": `[{"key":"end","dir":"asc"},{"key":"effort","dir":"asc"},{"key":"title","dir":"desc"}]`, "bar_color": "combo", "hidden_cols": `["owner","urgency","effort"]`,
		"parent_colors": "type", "task_colors": "parent", "point_color": "parent",
		"filters": `{"types":["task"],"statuses":["todo","in-progress"],"recent_days":14,"hide_empty_parents":true,"owner":"3","assignee":"none","blocked":"yes","end_after":"2026-01-01","end_before":""}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if prefs["view"] != "timeline" || prefs["narrow"] != "1" || prefs["collapsed"] != "[3, 7]" || prefs["bar_color"] != "combo" || prefs["flat"] != "0" || prefs["hidden_cols"] != `["owner","urgency","effort"]` ||
		prefs["parent_colors"] != "type" || prefs["task_colors"] != "parent" || prefs["point_color"] != "parent" {
		t.Fatalf("updated: %v", prefs)
	}
	if _, err := s.UpdateUserPrefs(ctx, u.ID, map[string]string{"bar_color": "parent", "filters": ""}); err != nil {
		t.Fatalf("bar_color parent / empty filters: %v", err)
	}
	// Filters whose "closed within" window follows the closed_days setting say so.
	if _, err := s.UpdateUserPrefs(ctx, u.ID, map[string]string{"filters": `{"statuses":["todo"],"recent_days":14,"recent_auto":true}`}); err != nil {
		t.Fatalf("filters with recent_auto: %v", err)
	}
	// Tasks of the parents picked: ids, which need not (still) exist.
	if _, err := s.UpdateUserPrefs(ctx, u.ID, map[string]string{"filters": `{"parents":[3,999],"statuses":["todo"]}`}); err != nil {
		t.Fatalf("filters with parents: %v", err)
	}
	// Upsert replaces, and other keys are untouched.
	prefs, _ = s.UpdateUserPrefs(ctx, u.ID, map[string]string{"view": "matrix"})
	if prefs["view"] != "matrix" || prefs["narrow"] != "1" {
		t.Fatalf("second update: %v", prefs)
	}
	bad := []map[string]string{
		{"nope": "x"},
		{"view": "kanban"},
		{"narrow": "yes"},
		{"flat": "2"},
		{"blocked_last": ""},
		{"collapsed": "[1,"},
		{"collapsed": `["a"]`},
		{"collapsed": "[1.5]"},
		{"collapsed": "{}"},
		{"sort": "not json"},
		{"sort": `[{"key":"title"}]`},
		{"sort": `[{"key":"colour","dir":"asc"}]`},
		{"sort": `[{"key":"title","dir":"up"}]`},
		{"sort": `[{"key":"title","dir":"asc","extra":1}]`},
		{"sort": `[` + strings.Repeat(`{"key":"title","dir":"asc"},`, 12) + `{"key":"key","dir":"asc"}]`},
		{"bar_color": "red"},
		{"hidden_cols": "nope"},
		{"hidden_cols": `["title"]`},
		{"parent_colors": "own"},
		{"task_colors": "1"},
		{"point_color": "combo"},
		{"filters": "nope"},
		{"filters": `{"types":["epic"]}`},
		{"filters": `{"statuses":["open"]}`},
		{"filters": `{"recent_days":400}`},
		{"filters": `{"recent_auto":"yes"}`},
		{"filters": `{"owner":"bob"}`},
		{"filters": `{"blocked":"maybe"}`},
		{"filters": `{"end_after":"tomorrow"}`},
		{"filters": `{"text":"x"}`},
		{"filters": `{"parents":[0]}`},
		{"filters": `{"parents":["P-1"]}`},
		{"filters": `{"parents":[` + strings.Repeat("1,", MaxFilterParents) + `1]}`},
		// One bad key fails the whole batch.
		{"view": "table", "nope": "x"},
	}
	for _, c := range bad {
		var ve *ValidationError
		if _, err := s.UpdateUserPrefs(ctx, u.ID, c); !errors.As(err, &ve) {
			t.Errorf("%v: expected validation error, got %v", c, err)
		}
	}
	prefs, _ = s.UserPrefs(ctx, u.ID)
	if prefs["view"] != "matrix" {
		t.Fatalf("failed batch should not write: %v", prefs)
	}
	big := make([]string, MaxCollapsed+1)
	for i := range big {
		big[i] = "1"
	}
	var ve *ValidationError
	if _, err := s.UpdateUserPrefs(ctx, u.ID, map[string]string{"collapsed": "[" + strings.Join(big, ",") + "]"}); !errors.As(err, &ve) {
		t.Fatalf("oversized collapsed: %v", err)
	}
	if _, err := s.UserPrefs(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	if _, err := s.UpdateUserPrefs(ctx, 999, map[string]string{"view": "table"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user update: %v", err)
	}
	// Prefs go with the user, when the portal deletes them.
	exec(t, s, `DELETE FROM Users WHERE ID = $1`, u.ID)
	if n := count(t, s, `SELECT COUNT(*) FROM User_Prefs WHERE User_ID = $1`, u.ID); n != 0 {
		t.Fatalf("expected prefs to be removed with the user, %d left", n)
	}
}

func TestAttachments(t *testing.T) {
	s := openTest(t)
	p := mustCreate(t, s, TypeProject, Patch{Title: str("P")})
	png := []byte("\x89PNG\r\n\x1a\n...")
	a, err := s.AddAttachment(ctx, p.ID, "  ../../etc/passwd ", "", png)
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "passwd" || a.ContentType != "application/octet-stream" || a.Size != int64(len(png)) || a.ItemID != p.ID || a.CreatedAt == "" {
		t.Fatalf("attachment: %+v", a)
	}
	b, err := s.AddAttachment(ctx, p.ID, `C:\Users\evan\report.pdf`, "application/pdf", []byte("%PDF-1.4"))
	if err != nil {
		t.Fatal(err)
	}
	if b.Name != "report.pdf" || b.ContentType != "application/pdf" {
		t.Fatalf("attachment: %+v", b)
	}

	// Items carry the metadata, oldest first, from both GetItem and ListItems.
	got, _ := s.GetItem(ctx, p.ID)
	if len(got.Attachments) != 2 || got.Attachments[0].ID != a.ID || got.Attachments[1].ID != b.ID {
		t.Fatalf("item attachments: %+v", got.Attachments)
	}
	other := mustCreate(t, s, TypeProject, Patch{Title: str("other")})
	items, _ := s.ListItems(ctx)
	for _, it := range items {
		switch it.ID {
		case p.ID:
			if len(it.Attachments) != 2 || it.Attachments[1].Name != "report.pdf" {
				t.Fatalf("list attachments: %+v", it.Attachments)
			}
		case other.ID:
			if it.Attachments == nil || len(it.Attachments) != 0 {
				t.Fatalf("other should have an empty, non-nil slice: %#v", it.Attachments)
			}
		}
	}
	list, err := s.ListAttachments(ctx, p.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %v %v", list, err)
	}

	// Bytes come back intact.
	ga, data, err := s.GetAttachment(ctx, a.ID)
	if err != nil || ga.Name != "passwd" || string(data) != string(png) {
		t.Fatalf("get: %+v %q %v", ga, data, err)
	}

	// Validation.
	cases := []struct {
		name  string
		item  int64
		fname string
		data  []byte
	}{
		{"empty file", p.ID, "x.txt", nil},
		{"blank name", p.ID, "   ", []byte("x")},
		{"directory only", p.ID, "dir/", []byte("x")},
		{"long name", p.ID, strings.Repeat("a", 256), []byte("x")},
		{"oversize", p.ID, "big.bin", make([]byte, MaxAttachmentSize+1)},
	}
	for _, c := range cases {
		var ve *ValidationError
		if _, err := s.AddAttachment(ctx, c.item, c.fname, "", c.data); !errors.As(err, &ve) {
			t.Errorf("%s: expected validation error, got %v", c.name, err)
		}
	}
	if _, err := s.AddAttachment(ctx, 999, "x.txt", "", []byte("x")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing item: %v", err)
	}
	if _, err := s.ListAttachments(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("list missing item: %v", err)
	}

	// Delete hides; restore brings back; both idempotent in the documented way.
	if err := s.DeleteAttachment(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.GetAttachment(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted attachment should be hidden: %v", err)
	}
	if err := s.DeleteAttachment(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("double delete: %v", err)
	}
	got, _ = s.GetItem(ctx, p.ID)
	if len(got.Attachments) != 1 || got.Attachments[0].ID != b.ID {
		t.Fatalf("after delete: %+v", got.Attachments)
	}
	if err := s.RestoreAttachment(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreAttachment(ctx, a.ID); err != nil {
		t.Fatal("restoring a live attachment is a no-op")
	}
	if err := s.RestoreAttachment(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("restore missing: %v", err)
	}
	got, _ = s.GetItem(ctx, p.ID)
	if len(got.Attachments) != 2 {
		t.Fatalf("after restore: %+v", got.Attachments)
	}

	// A deleted item hides its attachments and blocks restoring them.
	if err := s.DeleteAttachment(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteItem(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.GetAttachment(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("attachment of deleted item: %v", err)
	}
	if _, err := s.ListAttachments(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("list of deleted item: %v", err)
	}
	if _, err := s.AddAttachment(ctx, p.ID, "x.txt", "", []byte("x")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("add to deleted item: %v", err)
	}
	var ve *ValidationError
	if err := s.RestoreAttachment(ctx, b.ID); !errors.As(err, &ve) {
		t.Fatalf("restore under deleted item: %v", err)
	}
	if err := s.RestoreItem(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.GetAttachment(ctx, a.ID); err != nil {
		t.Fatalf("attachment should be back with its item: %v", err)
	}
}

func TestImportanceMayBeMinusOne(t *testing.T) {
	s := openTest(t)
	o := mustCreate(t, s, TypeOngoing, Patch{Title: str("Bucket")})
	tk := mustCreate(t, s, TypeTask, Patch{Title: str("T"), ParentID: i64(o.ID), Importance: in(-1)})
	if *tk.Importance != -1 {
		t.Fatalf("importance on create: %d", *tk.Importance)
	}
	tk, err := s.UpdateItem(ctx, tk.ID, Patch{Importance: in(10)})
	if err != nil || *tk.Importance != 10 {
		t.Fatalf("importance 10: %v %v", tk, err)
	}
	tk, err = s.UpdateItem(ctx, tk.ID, Patch{Importance: in(-1)})
	if err != nil || *tk.Importance != -1 {
		t.Fatalf("importance -1: %v %v", tk, err)
	}
	var ve *ValidationError
	if _, err := s.UpdateItem(ctx, tk.ID, Patch{Importance: in(-2)}); !errors.As(err, &ve) || ve.Msg != "importance must be -1 to 10" {
		t.Fatalf("importance -2: %v", err)
	}
	// Urgency keeps its range.
	if _, err := s.UpdateItem(ctx, tk.ID, Patch{Urgency: in(-1)}); !errors.As(err, &ve) || ve.Msg != "urgency must be 0-10" {
		t.Fatalf("urgency -1: %v", err)
	}
	// The CHECK constraint agrees with the validation.
	if _, err := s.Pool.Exec(ctx, `UPDATE Items SET Importance = -2 WHERE ID = $1`, tk.ID); !violates(err, "ck_items_importance") {
		t.Fatalf("the CHECK constraint should refuse importance -2: %v", err)
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE Items SET Urgency = -1 WHERE ID = $1`, tk.ID); !violates(err, "ck_items_urgency") {
		t.Fatalf("the CHECK constraint should refuse urgency -1: %v", err)
	}
}

func TestFormatEffort(t *testing.T) {
	for m, want := range map[int]string{15: "15m", 30: "30m", 60: "1h", 90: "1h 30m", 120: "2h", 3840: "64h", 0: "0m", 61: "1h 1m"} {
		if got := FormatEffort(m); got != want {
			t.Errorf("FormatEffort(%d) = %q, want %q", m, got, want)
		}
	}
}

func TestEffort(t *testing.T) {
	s := openTest(t)
	st, _ := s.Settings(ctx)
	if st["effort_options"] != DefaultEffortOptions {
		t.Fatalf("default effort_options: %v", st["effort_options"])
	}
	o := mustCreate(t, s, TypeOngoing, Patch{Title: str("Bucket")})
	tk := mustCreate(t, s, TypeTask, Patch{Title: str("T"), ParentID: i64(o.ID)})
	if tk.Effort != nil {
		t.Fatalf("effort defaults to unset, got %v", *tk.Effort)
	}
	tk2 := mustCreate(t, s, TypeTask, Patch{Title: str("T2"), ParentID: i64(o.ID), Effort: in(60)})
	if tk2.Effort == nil || *tk2.Effort != 60 {
		t.Fatalf("effort on create: %+v", tk2)
	}
	var ve *ValidationError
	if _, err := s.CreateItem(ctx, NewItem{Type: TypeTask, Patch: Patch{Title: str("x"), ParentID: i64(o.ID), Effort: in(45)}}); !errors.As(err, &ve) || !strings.Contains(ve.Msg, "15m, 30m, 1h, 2h") {
		t.Fatalf("effort not an option: %v", err)
	}
	if _, err := s.CreateItem(ctx, NewItem{Type: TypeProject, Patch: Patch{Title: str("x"), Effort: in(60)}}); !errors.As(err, &ve) {
		t.Fatalf("project with effort: %v", err)
	}
	if _, err := s.UpdateItem(ctx, o.ID, Patch{ClearEffort: true}); !errors.As(err, &ve) {
		t.Fatalf("ongoing clearing effort: %v", err)
	}
	tk, err := s.UpdateItem(ctx, tk.ID, Patch{Effort: in(120)})
	if err != nil || tk.Effort == nil || *tk.Effort != 120 {
		t.Fatalf("effort update: %+v %v", tk, err)
	}
	if _, err := s.UpdateItem(ctx, tk.ID, Patch{Effort: in(0)}); !errors.As(err, &ve) {
		t.Fatalf("effort 0: %v", err)
	}
	tk, err = s.UpdateItem(ctx, tk.ID, Patch{ClearEffort: true})
	if err != nil || tk.Effort != nil {
		t.Fatalf("effort clear: %+v %v", tk, err)
	}
	items, _ := s.ListItems(ctx)
	if items[2].Effort == nil || *items[2].Effort != 60 || items[1].Effort != nil {
		t.Fatalf("list: %+v", items)
	}

	// effort_options validation.
	for _, bad := range []string{"", "nope", "[]", "{}", "[0]", "[-15]", "[15,15]", "[1.5]", `["15"]`, "[15,null]",
		"[" + strings.Repeat("1,", MaxEffortOptions) + "9999]"} {
		if _, err := s.UpdateSettings(ctx, map[string]string{"effort_options": bad}); !errors.As(err, &ve) {
			t.Errorf("effort_options %q: expected validation error, got %v", bad, err)
		}
	}
	// Stored sorted, and an item may then use the new values.
	st, err = s.UpdateSettings(ctx, map[string]string{"effort_options": "[60, 10, 3840, 120]"})
	if err != nil || st["effort_options"] != "[10,60,120,3840]" {
		t.Fatalf("effort_options stored: %v %v", st["effort_options"], err)
	}
	if _, err := s.UpdateItem(ctx, tk.ID, Patch{Effort: in(10)}); err != nil {
		t.Fatalf("new option: %v", err)
	}
	if _, err := s.UpdateItem(ctx, tk.ID, Patch{Effort: in(15)}); !errors.As(err, &ve) {
		t.Fatalf("removed option: %v", err)
	}

	// Removal guard: tk uses 10 (todo), tk2 uses 60 (todo), tk3 uses 120 and
	// is done, tk4 uses 3840 and is deleted.
	tk3 := mustCreate(t, s, TypeTask, Patch{Title: str("T3"), ParentID: i64(o.ID), Effort: in(120), Status: str(StatusDone)})
	tk4 := mustCreate(t, s, TypeTask, Patch{Title: str("T4"), ParentID: i64(o.ID), Effort: in(3840)})
	if err := s.DeleteItem(ctx, tk4.ID); err != nil {
		t.Fatal(err)
	}
	_, err = s.UpdateSettings(ctx, map[string]string{"effort_options": "[120]"})
	if !errors.As(err, &ve) {
		t.Fatalf("removing used options: %v", err)
	}
	if ve.Msg != "effort option 10m is used by "+tk.Key+"; effort option 1h is used by "+tk2.Key {
		t.Fatalf("guard message: %q", ve.Msg)
	}
	if st, _ = s.Settings(ctx); st["effort_options"] != "[10,60,120,3840]" {
		t.Fatalf("rejected update must not write: %v", st["effort_options"])
	}
	// Several open tasks on one option are all named, in key order.
	tk5 := mustCreate(t, s, TypeTask, Patch{Title: str("T5"), ParentID: i64(o.ID), Effort: in(60), Status: str(StatusInProgress)})
	_, err = s.UpdateSettings(ctx, map[string]string{"effort_options": "[10,120,3840]"})
	if !errors.As(err, &ve) || ve.Msg != "effort option 1h is used by "+tk2.Key+", "+tk5.Key {
		t.Fatalf("guard message with two tasks: %v", err)
	}
	// Options used only by closed or deleted tasks may go; the tasks keep
	// their value.
	st, err = s.UpdateSettings(ctx, map[string]string{"effort_options": "[10,60]"})
	if err != nil || st["effort_options"] != "[10,60]" {
		t.Fatalf("removing closed/deleted-only options: %v %v", st["effort_options"], err)
	}
	if got, _ := s.GetItem(ctx, tk3.ID); got.Effort == nil || *got.Effort != 120 {
		t.Fatalf("done task should keep its effort: %+v", got)
	}
	// A task keeps a stale value through unrelated edits, and closing a task
	// releases its option.
	if got, err := s.UpdateItem(ctx, tk3.ID, Patch{Title: str("renamed")}); err != nil || *got.Effort != 120 {
		t.Fatalf("stale effort through an edit: %+v %v", got, err)
	}
	for _, id := range []int64{tk2.ID, tk5.ID} {
		if _, err := s.UpdateItem(ctx, id, Patch{Status: str(StatusCancelled)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.UpdateSettings(ctx, map[string]string{"effort_options": "[10]"}); err != nil {
		t.Fatalf("removing an option only cancelled tasks use: %v", err)
	}
	// Other settings in the same batch are untouched by the guard, and the
	// setting still round-trips through migrate.
	if st, err = s.UpdateSettings(ctx, map[string]string{"effort_options": "[10,20]", "week_start": "0"}); err != nil || st["week_start"] != "0" || st["effort_options"] != "[10,20]" {
		t.Fatalf("batch: %v %v", st, err)
	}
}

func TestClosedLastPref(t *testing.T) {
	s := openTest(t)
	u := addUser(t, s, "Evan")
	prefs, err := s.UserPrefs(ctx, u.ID)
	if err != nil || prefs["closed_last"] != "0" {
		t.Fatalf("default: %v %v", prefs, err)
	}
	prefs, err = s.UpdateUserPrefs(ctx, u.ID, map[string]string{"closed_last": "1"})
	if err != nil || prefs["closed_last"] != "1" || prefs["blocked_last"] != "0" {
		t.Fatalf("set: %v %v", prefs, err)
	}
	var ve *ValidationError
	for _, bad := range []string{"", "2", "true"} {
		if _, err := s.UpdateUserPrefs(ctx, u.ID, map[string]string{"closed_last": bad}); !errors.As(err, &ve) {
			t.Errorf("closed_last %q: expected validation error, got %v", bad, err)
		}
	}
}

// Validating is an open status like In-Progress: accepted everywhere a status
// is, recorded in the history, and never "closed".
func TestValidatingStatus(t *testing.T) {
	s := openTest(t)
	o := mustCreate(t, s, TypeOngoing, Patch{Title: str("O")})
	tk := mustCreate(t, s, TypeTask, Patch{Title: str("T"), ParentID: i64(o.ID), Status: str(StatusValidating), Effort: in(60)})
	if *tk.Status != StatusValidating || tk.ClosedAt != nil || IsClosed(*tk.Status) {
		t.Fatalf("created validating: %+v", tk)
	}
	p := mustCreate(t, s, TypeProject, Patch{Title: str("P")})
	p, err := s.UpdateItem(ctx, p.ID, Patch{Status: str(StatusValidating)})
	if err != nil || *p.Status != StatusValidating || p.ClosedAt != nil {
		t.Fatalf("project to validating: %+v %v", p, err)
	}
	if h, _ := s.History(ctx, p.ID); len(h) != 2 || h[1].Status != StatusValidating {
		t.Fatalf("history: %+v", h)
	}
	// A validating blocker is still open, so what it blocks stays blocked.
	other := mustCreate(t, s, TypeTask, Patch{Title: str("other"), ParentID: i64(o.ID)})
	if err := s.AddDependency(ctx, tk.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	// Its effort option counts as in use (the task is not done or cancelled).
	var ve *ValidationError
	if _, err := s.UpdateSettings(ctx, map[string]string{"effort_options": `[15,30]`}); !errors.As(err, &ve) || !strings.Contains(err.Error(), tk.Key) {
		t.Fatalf("removing an option a validating task uses: %v", err)
	}
	// Filters may name it.
	u := addUser(t, s, "Evan")
	if _, err := s.UpdateUserPrefs(ctx, u.ID, map[string]string{"filters": `{"statuses":["todo","in-progress","validating"]}`}); err != nil {
		t.Fatalf("filters with validating: %v", err)
	}
}

func TestLevelDescriptions(t *testing.T) {
	s := openTest(t)
	st, err := s.Settings(ctx)
	if err != nil || st["urgency_descriptions"] != `{}` || st["importance_descriptions"] != `{"-1":"Not important at all"}` {
		t.Fatalf("defaults: %v %v", st, err)
	}
	st, err = s.UpdateSettings(ctx, map[string]string{
		"urgency_descriptions":    `{"10":"  Drop everything ", "0":"Whenever", "5":"", "7":"   "}`,
		"importance_descriptions": `{"-1":"Noise", "10":"Life or limb"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Stored trimmed, without blanks, keys sorted.
	if st["urgency_descriptions"] != `{"0":"Whenever","10":"Drop everything"}` || st["importance_descriptions"] != `{"-1":"Noise","10":"Life or limb"}` {
		t.Fatalf("stored: %q %q", st["urgency_descriptions"], st["importance_descriptions"])
	}
	// Clearing everything is allowed.
	if st, err = s.UpdateSettings(ctx, map[string]string{"importance_descriptions": `{}`}); err != nil || st["importance_descriptions"] != `{}` {
		t.Fatalf("clear: %v %v", st["importance_descriptions"], err)
	}
	long := strings.Repeat("é", MaxLevelDescription)
	if _, err := s.UpdateSettings(ctx, map[string]string{"urgency_descriptions": `{"3":"` + long + `"}`}); err != nil {
		t.Fatalf("a description of exactly the maximum length: %v", err)
	}
	for _, bad := range []map[string]string{
		{"urgency_descriptions": `{"-1":"x"}`}, // urgency starts at 0
		{"urgency_descriptions": `{"11":"x"}`},
		{"importance_descriptions": `{"-2":"x"}`},
		{"importance_descriptions": `{"1.5":"x"}`},
		{"importance_descriptions": `{"05":"x"}`},
		{"importance_descriptions": `{"high":"x"}`},
		{"urgency_descriptions": `["a","b"]`},
		{"urgency_descriptions": `null`},
		{"urgency_descriptions": `{"3":4}`},
		{"urgency_descriptions": ``},
		{"urgency_descriptions": `{"3":"` + long + `x"}`},
	} {
		var ve *ValidationError
		if _, err := s.UpdateSettings(ctx, bad); !errors.As(err, &ve) {
			t.Errorf("%v: expected validation error, got %v", bad, err)
		}
	}
}

func TestLayoutPrefs(t *testing.T) {
	s := openTest(t)
	u := addUser(t, s, "Evan")
	prefs, err := s.UserPrefs(ctx, u.ID)
	if err != nil || prefs["multicol"] != "0" || prefs["matrix_hide_closed"] != "0" || prefs["multicol_count"] != "auto" {
		t.Fatalf("defaults: %v %v", prefs, err)
	}
	for _, good := range []string{"2", "6", "auto"} {
		if prefs, err = s.UpdateUserPrefs(ctx, u.ID, map[string]string{"multicol_count": good}); err != nil || prefs["multicol_count"] != good {
			t.Fatalf("multicol_count %q: %v %v", good, prefs["multicol_count"], err)
		}
	}
	for _, bad := range []string{"", "1", "7", "02", "two"} {
		var ve *ValidationError
		if _, err := s.UpdateUserPrefs(ctx, u.ID, map[string]string{"multicol_count": bad}); !errors.As(err, &ve) {
			t.Errorf("multicol_count %q: expected validation error, got %v", bad, err)
		}
	}
	prefs, err = s.UpdateUserPrefs(ctx, u.ID, map[string]string{"multicol": "1", "matrix_hide_closed": "1"})
	if err != nil || prefs["multicol"] != "1" || prefs["matrix_hide_closed"] != "1" || prefs["narrow"] != "0" {
		t.Fatalf("set: %v %v", prefs, err)
	}
	var ve *ValidationError
	for _, k := range []string{"multicol", "matrix_hide_closed"} {
		for _, bad := range []string{"", "2", "true"} {
			if _, err := s.UpdateUserPrefs(ctx, u.ID, map[string]string{k: bad}); !errors.As(err, &ve) {
				t.Errorf("%s %q: expected validation error, got %v", k, bad, err)
			}
		}
	}
}

func TestScratch(t *testing.T) {
	s := openTest(t)
	// Unwritten scopes read as empty rather than missing.
	g, err := s.GlobalScratch(ctx)
	if err != nil || g.Text != "" || g.UpdatedAt != "" {
		t.Fatalf("empty global: %+v %v", g, err)
	}
	g, err = s.SetGlobalScratch(ctx, "shared notes")
	if err != nil || g.Text != "shared notes" || g.UpdatedAt == "" {
		t.Fatalf("set global: %+v %v", g, err)
	}
	g, _ = s.GlobalScratch(ctx)
	if g.Text != "shared notes" {
		t.Fatalf("read back: %+v", g)
	}
	// Per user, kept apart from the shared pane and from each other.
	u := addUser(t, s, "Evan")
	v := addUser(t, s, "Sam")
	if _, err := s.SetUserScratch(ctx, u.ID, "evan's"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[int64]string{u.ID: "evan's", v.ID: ""} {
		sc, err := s.UserScratch(ctx, id)
		if err != nil || sc.Text != want {
			t.Fatalf("user %d: %+v %v", id, sc, err)
		}
	}
	if g, _ = s.GlobalScratch(ctx); g.Text != "shared notes" {
		t.Fatalf("global changed: %+v", g)
	}
	// Unknown users.
	if _, err := s.UserScratch(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	if _, err := s.SetUserScratch(ctx, 999, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	// The size cap and invalid UTF-8 are validation errors.
	var ve *ValidationError
	if _, err := s.SetGlobalScratch(ctx, strings.Repeat("x", MaxScratchSize+1)); !errors.As(err, &ve) || !strings.Contains(err.Error(), "1 MiB") {
		t.Fatalf("over the cap: %v", err)
	}
	if _, err := s.SetGlobalScratch(ctx, "\xff"); !errors.As(err, &ve) {
		t.Fatalf("invalid utf-8: %v", err)
	}
	if _, err := s.SetGlobalScratch(ctx, strings.Repeat("y", MaxScratchSize)); err != nil {
		t.Fatalf("at the cap: %v", err)
	}
	// Deleting a user (in the portal) removes their pane, and only theirs.
	exec(t, s, `DELETE FROM Users WHERE ID = $1`, u.ID)
	if n := count(t, s, `SELECT COUNT(*) FROM Scratch_Pads WHERE User_ID = $1`, u.ID); n != 0 {
		t.Fatalf("pane left behind: %d", n)
	}
	if g, _ = s.GlobalScratch(ctx); len(g.Text) != MaxScratchSize {
		t.Fatalf("the shared pane went with the user: %d bytes", len(g.Text))
	}
	if n := count(t, s, `SELECT COUNT(*) FROM Scratch_Pads`); n != 1 {
		t.Fatalf("expected the shared pane alone, got %d rows", n)
	}
	// What PostgreSQL cannot store is refused, not an internal error.
	if _, err := s.SetGlobalScratch(ctx, "a\x00b"); !errors.As(err, &ve) {
		t.Fatalf("NUL: %v", err)
	}
}

func TestStartDueMovesBacklogToTodoOnTheStartDate(t *testing.T) {
	s := openTest(t)
	now := time.Now()
	day := func(n int) *string { return str(now.AddDate(0, 0, n).Format("2006-01-02")) }
	status := func(id int64) string {
		t.Helper()
		it, err := s.GetItem(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return *it.Status
	}
	startDue := func(at time.Time, want ...int64) {
		t.Helper()
		got, err := s.StartDue(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("StartDue moved %v, want %v", got, want)
		}
	}
	p := mustCreate(t, s, TypeProject, Patch{Title: str("P"), Status: str(StatusBacklog), StartDate: day(1)})
	task := func(title, st string, start *string) *Item {
		return mustCreate(t, s, TypeTask, Patch{Title: str(title), ParentID: i64(p.ID), Status: str(st), StartDate: start})
	}
	tomorrow := task("starts tomorrow", StatusBacklog, day(1))
	late := task("put into Backlog after its start date", StatusBacklog, day(-1))
	today := task("put into Backlog on its start date", StatusBacklog, day(0))
	undated := task("no start date", StatusBacklog, nil)
	idea := task("an idea", StatusIdea, day(1))
	gone := task("deleted", StatusBacklog, day(1))
	if err := s.DeleteItem(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	// In Backlog for ten days, and its start date went by while nothing was looking.
	missed := task("missed", StatusBacklog, day(-1))
	exec(t, s, `UPDATE Status_History SET Changed_UTC = Changed_UTC - interval '10 days' WHERE Item_ID = $1`, missed.ID)

	// Today: only the one whose day was missed.
	startDue(now, missed.ID)
	startDue(now)
	if status(missed.ID) != StatusTodo || status(tomorrow.ID) != StatusBacklog || status(p.ID) != StatusBacklog {
		t.Fatalf("statuses today: missed %s, tomorrow %s, project %s", status(missed.ID), status(tomorrow.ID), status(p.ID))
	}
	// Tomorrow: the project and the task that start then. What was put into
	// Backlog on or after its start date stays, as does everything else.
	startDue(now.AddDate(0, 0, 1), p.ID, tomorrow.ID)
	startDue(now.AddDate(0, 0, 1))
	for id, want := range map[int64]string{
		p.ID: StatusTodo, tomorrow.ID: StatusTodo, late.ID: StatusBacklog, today.ID: StatusBacklog,
		undated.ID: StatusBacklog, idea.ID: StatusIdea,
	} {
		if got := status(id); got != want {
			t.Errorf("item %d is %s, want %s", id, got, want)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM Items i JOIN Statuses st ON st.ID = i.Status_ID WHERE i.ID = $1 AND st.Name = 'backlog'`, gone.ID); n != 1 {
		t.Error("the deleted item was moved")
	}
	// The move is in the history, like any change of status.
	h, err := s.History(ctx, tomorrow.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 2 || h[0].Status != StatusBacklog || h[1].Status != StatusTodo {
		t.Fatalf("history: %+v", h)
	}
	// Back into Backlog: it stays, until its start date is moved to a later day and that day comes.
	if _, err := s.UpdateItem(ctx, tomorrow.ID, Patch{Status: str(StatusBacklog)}); err != nil {
		t.Fatal(err)
	}
	// (That happened the day it was moved, tomorrow, by the clock these calls are given.)
	exec(t, s, `UPDATE Status_History SET Changed_UTC = Changed_UTC + interval '36 hours'
		WHERE ID = (SELECT max(ID) FROM Status_History WHERE Item_ID = $1)`, tomorrow.ID)
	startDue(now.AddDate(0, 0, 2))
	if _, err := s.UpdateItem(ctx, tomorrow.ID, Patch{StartDate: day(4)}); err != nil {
		t.Fatal(err)
	}
	startDue(now.AddDate(0, 0, 3))
	startDue(now.AddDate(0, 0, 4), tomorrow.ID)
}

package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"planner/internal/legacy"
	"planner/internal/store"
	"planner/internal/testdb"
)

var ctx = context.Background()

func p[T any](v T) *T { return &v }

func must[T any](t *testing.T) func(v T, err error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// seconds is one of the file's time stamps as 2.0 keeps it.
func seconds(t *testing.T, s string) string {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("time %q: %v", s, err)
	}
	return at.UTC().Truncate(time.Second).Format(time.RFC3339)
}

// asMap is a value as its JSON says it.
func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func sum(t *testing.T, path string) [32]byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(raw)
}

func count(t *testing.T, pool *pgxpool.Pool, query string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(ctx, query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// fixture is a Planner 1.8 file made with 1.8's own store, with something
// of everything, and what is in it.
type fixture struct {
	path              string
	evan, sam, alex   int64                    // the file's user ids
	live              map[int64]map[string]any // the items as 1.8's API listed them
	history           map[int64][]legacy.StatusChange
	settings          map[string]string
	prefs             map[int64]map[string]string
	deletedProject    int64            // deleted, with its children
	cascaded          []int64          // the children that went with it
	deletedEarlier    int64            // a child of it deleted on its own, before
	deletedTask       int64            // a task deleted on its own, with Sam its assignee
	attachments       map[int64][]byte // by attachment id; the deleted one too
	deletedAttachment int64
	itemCount         int
}

func build(t *testing.T) *fixture {
	f := &fixture{path: filepath.Join(t.TempDir(), "planner.db"), live: map[int64]map[string]any{}, history: map[int64][]legacy.StatusChange{}, prefs: map[int64]map[string]string{}, attachments: map[int64][]byte{}}
	s, err := legacy.Open(f.path)
	ok(t, err)
	user, item, upd := must[*legacy.User](t), must[*legacy.Item](t), must[*legacy.Item](t)
	create := func(typ string, pt legacy.Patch) *legacy.Item {
		t.Helper()
		return item(s.CreateItem(legacy.NewItem{Type: typ, Patch: pt}))
	}

	// A user who is deleted again first, so that the file's ids have a gap
	// and differ from the portal's.
	gone := user(s.CreateUser("Gone", "", ""))
	ok(t, s.DeleteUser(gone.ID))
	evan := user(s.CreateUser("Evan", "#4E79A7", "EV"))
	sam := user(s.CreateUser("sam", "#f28e2b", ""))
	alex := user(s.CreateUser("Alex", "", ""))
	f.evan, f.sam, f.alex = evan.ID, sam.ID, alex.ID
	user(s.UpdateUser(evan.ID, nil, nil, nil, p("e")))
	user(s.UpdateUser(alex.ID, nil, nil, nil, p("x")))

	_, err = s.UpdateSettings(map[string]string{"closed_days": "9", "effort_options": "[15,60,240]"})
	ok(t, err)

	maint := create("ongoing", legacy.Patch{Title: p("Maintenance"), OwnerID: &evan.ID, Description: p("Recurring **upkeep**.\n\n- gutters"), Color: p("#2A9D8F")})
	kitchen := create("project", legacy.Patch{Title: p("Kitchen"), Status: p("in-progress"), OwnerID: &evan.ID, AssigneeID: &sam.ID, StartDate: p("2026-10-01"), StartFirm: p(true), EndDate: p("2027-01-15")})
	garden := create("project", legacy.Patch{Title: p("Garden"), Status: p("idea"), EndDate: p("2027-04-01"), EndFirm: p(true)})
	gutters := create("task", legacy.Patch{Title: p("Gutters"), ParentID: &maint.ID, AssigneeID: &alex.ID, Urgency: p(7), Importance: p(4), Effort: p(60), EndDate: p("2026-12-24")})
	counters := create("task", legacy.Patch{Title: p("Countertops"), ParentID: &kitchen.ID, OwnerID: &sam.ID, Status: p("in-progress"), Blocked: p(true), Importance: p(-1), Description: p("Quartz, *white*. Ünïcödé ✓")})
	paint := create("task", legacy.Patch{Title: p("Paint"), ParentID: &kitchen.ID, Status: p("backlog"), Urgency: p(0), Importance: p(10), Effort: p(240)})
	fence := create("task", legacy.Patch{Title: p("Fence"), ParentID: &maint.ID, OwnerID: &evan.ID, AssigneeID: &evan.ID})
	for _, st := range []string{"in-progress", "validating", "done"} {
		upd(s.UpdateItem(fence.ID, legacy.Patch{Status: p(st)}))
	}
	upd(s.UpdateItem(paint.ID, legacy.Patch{Status: p("cancelled")}))
	ok(t, s.AddDependency(counters.ID, paint.ID))
	ok(t, s.AddDependency(kitchen.ID, garden.ID))
	ok(t, s.AddDependency(gutters.ID, fence.ID))
	ok(t, s.Reorder([]int64{fence.ID, gutters.ID}))

	// A deleted project: one child deleted on its own before, two with it.
	shed := create("project", legacy.Patch{Title: p("Shed"), Status: p("todo"), OwnerID: &alex.ID})
	early := create("task", legacy.Patch{Title: p("Buy paint"), ParentID: &shed.ID})
	sand := create("task", legacy.Patch{Title: p("Sand"), ParentID: &shed.ID, AssigneeID: &sam.ID})
	coat := create("task", legacy.Patch{Title: p("Coat"), ParentID: &shed.ID, Status: p("done")})
	ok(t, s.AddDependency(sand.ID, coat.ID))
	a4, err := s.AddAttachment(sand.ID, "grit.txt", "text/plain", []byte("120"))
	ok(t, err)
	ok(t, s.DeleteItem(early.ID))
	time.Sleep(2 * time.Millisecond) // the cascade is told by the instant
	ok(t, s.DeleteItem(shed.ID))
	f.deletedProject, f.deletedEarlier, f.cascaded = shed.ID, early.ID, []int64{sand.ID, coat.ID}
	// And a task deleted on its own, the highest key of all: T-8 is not to
	// be given out again.
	last := create("task", legacy.Patch{Title: p("Never mind"), ParentID: &maint.ID, AssigneeID: &sam.ID})
	ok(t, s.DeleteItem(last.ID))
	f.deletedTask = last.ID

	// Files: text, bytes that are no text at all, and a deleted one.
	binary := make([]byte, 70000)
	for i := range binary {
		binary[i] = byte(i * 7)
	}
	att := must[*legacy.Attachment](t)
	// (a4, of a task that was deleted with its project, is the first of them.)
	a1 := att(s.AddAttachment(gutters.ID, "notes.txt", "text/plain; charset=utf-8", []byte("clean them\n")))
	a2 := att(s.AddAttachment(gutters.ID, "photo ü.bin", "application/octet-stream", binary))
	a3 := att(s.AddAttachment(kitchen.ID, "old.pdf", "application/pdf", []byte("%PDF-1.4 old")))
	ok(t, s.DeleteAttachment(a3.ID))
	f.attachments[a1.ID], f.attachments[a2.ID], f.attachments[a3.ID], f.attachments[a4.ID] = []byte("clean them\n"), binary, []byte("%PDF-1.4 old"), []byte("120")
	f.deletedAttachment = a3.ID

	_, err = s.UpdateUserPrefs(evan.ID, map[string]string{"view": "matrix", "collapsed": "[" + strconv.FormatInt(maint.ID, 10) + "]",
		"filters": `{"types":["task"],"statuses":["todo","in-progress","validating"],"owner":"` + strconv.FormatInt(sam.ID, 10) + `","assignee":"none"}`})
	ok(t, err)
	_, err = s.UpdateUserPrefs(sam.ID, map[string]string{"narrow": "1", "filters": `{"assignee":"` + strconv.FormatInt(sam.ID, 10) + `","owner":""}`})
	ok(t, err)
	_, err = s.SetGlobalScratch("shared\nnotes ✓")
	ok(t, err)
	_, err = s.SetUserScratch(sam.ID, "sam's own")
	ok(t, err)

	items, err := s.ListItems()
	ok(t, err)
	for i := range items {
		f.live[items[i].ID] = asMap(t, items[i])
		h, err := s.History(items[i].ID)
		ok(t, err)
		f.history[items[i].ID] = h
	}
	f.settings, err = s.Settings()
	ok(t, err)
	for _, id := range []int64{evan.ID, sam.ID, alex.ID} {
		f.prefs[id], err = s.UserPrefs(id)
		ok(t, err)
	}
	ok(t, s.DB().QueryRow(`SELECT COUNT(*) FROM items`).Scan(&f.itemCount))
	ok(t, s.Close())
	return f
}

func TestImport(t *testing.T) {
	f := build(t)
	before := sum(t, f.path)
	st := testdb.New(t)
	// The portal already has people: one nobody in the file is, and Sam,
	// spelled otherwise and without a colour. None of them is an admin.
	zed := testdb.AddUser(t, st.Pool, "Zed")
	sam := testdb.AddUser(t, st.Pool, "Sam")
	// Something of Sam's is here already, as when the service ran before the import.
	if _, err := st.UpdateUserProfile(ctx, sam, nil, p("e")); err != nil {
		t.Fatal(err)
	}

	rep, err := Run(ctx, st.Pool, f.path)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	rep.Print(&out)
	t.Logf("\n%s", out.String())

	// The file is as it was, with nothing beside it.
	if sum(t, f.path) != before {
		t.Error("the SQLite file was changed")
	}
	if left, _ := filepath.Glob(f.path + "*"); len(left) != 1 {
		t.Errorf("files beside the SQLite file: %v", left)
	}

	// Who became whom.
	if len(rep.Users) != 3 || len(rep.Warnings) != 0 {
		t.Fatalf("report: %+v", rep)
	}
	ids := map[int64]int64{}
	for _, u := range rep.Users {
		ids[u.OldID] = u.NewID
	}
	evan, alex := ids[f.evan], ids[f.alex]
	if ids[f.sam] != sam || evan == zed || evan == sam || alex == evan || evan == 0 || alex == 0 {
		t.Fatalf("user ids: %v (Zed %d, Sam %d)", ids, zed, sam)
	}
	want := []UserMove{
		{OldID: f.evan, OldName: "Evan", NewID: evan, NewName: "Evan", Added: true, ColorSet: "#4e79a7"},
		{OldID: f.sam, OldName: "sam", NewID: sam, NewName: "Sam", ColorSet: "#f28e2b"},
		{OldID: f.alex, OldName: "Alex", NewID: alex, NewName: "Alex", Added: true, ColorSet: rep.Users[2].ColorSet},
	}
	if !reflect.DeepEqual(rep.Users, want) || rep.AdminMade != "Zed" {
		t.Fatalf("report:\n got %+v (admin %q)\nwant %+v", rep.Users, rep.AdminMade, want)
	}
	for _, line := range []string{"Evan  (added, without a password, colour #4e79a7)", "Sam   (matched, colour #f28e2b)", "Burrow had no admin: Zed was made one."} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("the printed report lacks %q", line)
		}
	}
	// In Core: the added ones have no password, the lowest-numbered person is the admin.
	if n := count(t, st.Pool, `SELECT COUNT(*) FROM Users`); n != 4 {
		t.Fatalf("%d users in Core", n)
	}
	if n := count(t, st.Pool, `SELECT COUNT(*) FROM Users WHERE Password_Hash IS NOT NULL OR Is_Virtual`); n != 0 {
		t.Fatalf("%d users with a password or virtual", n)
	}
	var admins []int64
	rows, _ := st.Pool.Query(ctx, `SELECT ID FROM Users WHERE Is_Admin`)
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		admins = append(admins, id)
	}
	if !reflect.DeepEqual(admins, []int64{zed}) {
		t.Fatalf("admins: %v", admins)
	}

	// The users as Planner lists them: 1.8's label, key and day, the
	// portal's name and colour.
	users, err := st.ListUsers(ctx)
	ok(t, err)
	byID := map[int64]store.User{}
	for _, u := range users {
		byID[u.ID] = u
	}
	if u := byID[evan]; u.Name != "Evan" || u.Color != "#4e79a7" || u.Short != "EV" || u.Hotkey != "e" || u.CreatedAt == "" {
		t.Errorf("Evan: %+v", u)
	}
	if u := byID[sam]; u.Name != "Sam" || u.Color != "#f28e2b" || u.Short != "sam" || u.Hotkey != "" {
		t.Errorf("Sam: %+v", u) // the file's hotkeys win: Sam's own "e" went to Evan
	}
	if u := byID[alex]; u.Short != "Ale" || u.Hotkey != "x" || u.Color != rep.Users[2].ColorSet {
		t.Errorf("Alex: %+v", u)
	}
	if u := byID[zed]; u.Short != "Zed" || u.Hotkey != "" || u.CreatedAt != "" {
		t.Errorf("Zed: %+v", u)
	}

	// Every live item, as 1.8 listed it: the same JSON, but for the users'
	// ids and the fractions of the seconds.
	items, err := st.ListItems(ctx)
	ok(t, err)
	if len(items) != len(f.live) {
		t.Fatalf("%d live items, the file has %d", len(items), len(f.live))
	}
	for _, it := range items {
		want := f.live[it.ID]
		if want == nil {
			t.Fatalf("item %d (%s) is not in the file", it.ID, it.Key)
		}
		for _, k := range []string{"owner_id", "assignee_id"} {
			if v, isID := want[k].(float64); isID {
				want[k] = float64(ids[int64(v)])
			}
		}
		for _, k := range []string{"created_at", "updated_at", "closed_at"} {
			if v, isStamp := want[k].(string); isStamp {
				want[k] = seconds(t, v)
			}
		}
		for _, a := range want["attachments"].([]any) {
			a := a.(map[string]any)
			a["created_at"] = seconds(t, a["created_at"].(string))
		}
		if got := asMap(t, it); !reflect.DeepEqual(got, want) {
			t.Errorf("item %s:\n got %v\nwant %v", it.Key, got, want)
		}
		// Its history, row for row under the old ids.
		h, err := st.History(ctx, it.ID)
		ok(t, err)
		old := f.history[it.ID]
		if len(h) != len(old) {
			t.Fatalf("history of %s: %d rows, the file has %d", it.Key, len(h), len(old))
		}
		for i := range h {
			if h[i].ID != old[i].ID || h[i].ItemID != old[i].ItemID || h[i].Status != old[i].Status || h[i].ChangedAt != seconds(t, old[i].ChangedAt) {
				t.Errorf("history of %s, row %d: %+v, the file has %+v", it.Key, i, h[i], old[i])
			}
		}
	}

	// Files, byte for byte; the deleted one is still deleted and can be
	// brought back.
	for id, data := range f.attachments {
		_, got, err := st.GetAttachment(ctx, id)
		if id == f.deletedAttachment {
			if !errors.Is(err, store.ErrNotFound) {
				t.Errorf("deleted attachment %d: %v", id, err)
			}
			ok(t, st.RestoreAttachment(ctx, id))
			_, got, err = st.GetAttachment(ctx, id)
		}
		if err != nil && id != 1 { // (the first is on a deleted item)
			t.Errorf("attachment %d: %v", id, err)
		} else if err == nil && !bytes.Equal(got, data) {
			t.Errorf("attachment %d: %d bytes, the file has %d", id, len(got), len(data))
		}
	}

	// Settings, preferences (with the users in the filters renumbered) and pads.
	settings, err := st.Settings(ctx)
	ok(t, err)
	if !reflect.DeepEqual(settings, f.settings) || settings["closed_days"] != "9" {
		t.Errorf("settings:\n got %v\nwant %v", settings, f.settings)
	}
	for old, want := range f.prefs {
		got, err := st.UserPrefs(ctx, ids[old])
		ok(t, err)
		switch old {
		case f.evan:
			want["filters"] = `{"types":["task"],"statuses":["todo","in-progress","validating"],"owner":"` + strconv.FormatInt(sam, 10) + `","assignee":"none"}`
		case f.sam:
			want["filters"] = `{"assignee":"` + strconv.FormatInt(sam, 10) + `","owner":""}`
		}
		// The preferences 1.8 did not have come with their defaults.
		for k, v := range store.PrefDefaults {
			if _, had := want[k]; !had {
				want[k] = v
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("prefs of user %d:\n got %v\nwant %v", old, got, want)
		}
	}
	if g, err := st.GlobalScratch(ctx); err != nil || g.Text != "shared\nnotes ✓" || g.UpdatedAt == "" {
		t.Errorf("shared pad: %+v %v", g, err)
	}
	if s, err := st.UserScratch(ctx, sam); err != nil || s.Text != "sam's own" {
		t.Errorf("Sam's pad: %+v %v", s, err)
	}
	if s, err := st.UserScratch(ctx, evan); err != nil || s.Text != "" || s.UpdatedAt != "" {
		t.Errorf("Evan's pad: %+v %v", s, err)
	}

	// Deleted items are there, deleted, and keep nobody from being deleted
	// in the portal; live ones do.
	if n := count(t, st.Pool, `SELECT COUNT(*) FROM Items`); n != f.itemCount {
		t.Fatalf("%d items in all, the file has %d", n, f.itemCount)
	}
	if _, err := st.Pool.Exec(ctx, `DELETE FROM Users WHERE ID = $1`, evan); err == nil {
		t.Fatal("Evan owns live work and was deleted")
	}
	// What was deleted together comes back together, with whose it was.
	ok(t, st.RestoreItem(ctx, f.deletedProject))
	shed, err := st.GetItem(ctx, f.deletedProject)
	ok(t, err)
	if shed.OwnerID == nil || *shed.OwnerID != alex || shed.Title != "Shed" {
		t.Errorf("the restored project: %+v", shed)
	}
	for _, id := range f.cascaded {
		if _, err := st.GetItem(ctx, id); err != nil {
			t.Errorf("child %d did not come back with its project: %v", id, err)
		}
	}
	if sand, _ := st.GetItem(ctx, f.cascaded[0]); sand == nil || sand.AssigneeID == nil || *sand.AssigneeID != sam || len(sand.Blocks) != 1 || len(sand.Attachments) != 1 {
		t.Errorf("a restored child: %+v", sand)
	}
	if _, err := st.GetItem(ctx, f.deletedEarlier); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the child deleted before its project came back with it: %v", err)
	}
	ok(t, st.RestoreItem(ctx, f.deletedTask))
	if last, err := st.GetItem(ctx, f.deletedTask); err != nil || last.AssigneeID == nil || *last.AssigneeID != sam {
		t.Errorf("the restored task: %+v %v", last, err)
	}

	// Ids and keys go on where the file stopped.
	parent := items[0].ID
	for _, it := range items {
		if it.Type == "ongoing" {
			parent = it.ID
		}
	}
	next, err := st.CreateItem(ctx, store.NewItem{Type: "task", Patch: store.Patch{Title: p("New"), ParentID: &parent}})
	ok(t, err)
	if next.ID != int64(f.itemCount)+1 || next.Key != "T-9" {
		t.Errorf("the next task is %d %s, want %d T-9", next.ID, next.Key, f.itemCount+1)
	}
	if proj, err := st.CreateItem(ctx, store.NewItem{Type: "project", Patch: store.Patch{Title: p("Next")}}); err != nil || proj.Key != "P-4" {
		t.Errorf("the next project: %+v %v", proj, err)
	}
	h, err := st.History(ctx, next.ID)
	ok(t, err)
	if len(h) != 1 || h[0].ID != int64(rep.Rows["Status_History"])+1 {
		t.Errorf("history ids do not go on: %+v", h)
	}
	if a, err := st.AddAttachment(ctx, next.ID, "n.txt", "text/plain", []byte("n")); err != nil || a.ID != 5 {
		t.Errorf("the next attachment: %+v %v", a, err)
	}
	if n := rep.Rows["Items"]; n != f.itemCount || rep.Rows["Dependencies"] != 4 || rep.Rows["Attachments"] != 4 || rep.Rows["User_Profiles"] != 3 || rep.Rows["Scratch_Pads"] != 2 {
		t.Errorf("rows reported: %v", rep.Rows)
	}

	// Once only.
	if _, err := Run(ctx, st.Pool, f.path); err == nil || !strings.Contains(err.Error(), "already holds") {
		t.Fatalf("a second import: %v", err)
	}
}

// An import that fails has changed nothing, in Planner's schema or the portal's.
func TestImportIsAllOrNothing(t *testing.T) {
	f := build(t)
	// Break the file's last table to be copied: the pads.
	db, err := sql.Open("sqlite", "file:"+f.path)
	ok(t, err)
	_, err = db.Exec(`DROP TABLE scratch`)
	ok(t, err)
	_, err = db.Exec(`CREATE TABLE scratch (scope TEXT PRIMARY KEY, text INTEGER, updated_at TEXT NOT NULL); INSERT INTO scratch VALUES ('global', NULL, 'x')`)
	ok(t, err)
	ok(t, db.Close())

	st := testdb.New(t)
	zed := testdb.AddUser(t, st.Pool, "Zed")
	if _, err := st.UpdateUserProfile(ctx, zed, nil, p("e")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, st.Pool, f.path); err == nil {
		t.Fatal("the import of a broken file succeeded")
	}
	for table, want := range map[string]int{"Users": 1, "Users WHERE Is_Admin": 0, "Items": 0, "Status_History": 0, "Attachments": 0, "Settings": 0, "User_Prefs": 0, "User_Profiles WHERE Hotkey = 'e'": 1, "Scratch_Pads": 0} {
		if n := count(t, st.Pool, `SELECT COUNT(*) FROM `+table); n != want {
			t.Errorf("%s after a failed import: %d rows, want %d", table, n, want)
		}
	}
	// And the schema takes a good file afterwards.
	if _, err := Run(ctx, st.Pool, build(t).path); err != nil {
		t.Fatal(err)
	}
}

// The items table as schema version 5 had it (from 1.8's own tests).
const itemsTableV5 = `CREATE TABLE items (
	id              INTEGER PRIMARY KEY,
	type            TEXT NOT NULL CHECK (type IN ('ongoing','project','task')),
	num             INTEGER NOT NULL,
	key             TEXT NOT NULL UNIQUE,
	parent_id       INTEGER REFERENCES items(id),
	title           TEXT NOT NULL,
	description     TEXT NOT NULL DEFAULT '',
	owner_id        INTEGER REFERENCES users(id),
	assignee_id     INTEGER REFERENCES users(id),
	status          TEXT CHECK (status IS NULL OR status IN ('idea','backlog','todo','in-progress','done','cancelled')),
	start_date      TEXT,
	start_firm      INTEGER NOT NULL DEFAULT 0,
	end_date        TEXT,
	end_firm        INTEGER NOT NULL DEFAULT 0,
	urgency         INTEGER CHECK (urgency IS NULL OR (urgency BETWEEN 0 AND 10)),
	importance      INTEGER CHECK (importance IS NULL OR (importance BETWEEN 0 AND 10)),
	blocked         INTEGER NOT NULL DEFAULT 0,
	color           TEXT NOT NULL DEFAULT '',
	sort_order      INTEGER NOT NULL DEFAULT 0,
	created_at      TEXT NOT NULL,
	updated_at      TEXT NOT NULL,
	deleted_at      TEXT
)`

// A file of an old release (schema version 5, Planner 1.4: no effort, no
// hotkeys, no preferences, no pads) is brought up to 1.8's schema in a copy
// and imported; the file itself stays at version 5.
func TestImportOldSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	ok(t, err)
	for _, q := range []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE, color TEXT NOT NULL, short TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)`,
		`CREATE TABLE key_counters (type TEXT PRIMARY KEY, next INTEGER NOT NULL)`,
		itemsTableV5,
		`CREATE INDEX items_parent ON items(parent_id)`,
		`CREATE TABLE dependencies (blocker_id INTEGER NOT NULL REFERENCES items(id), blocked_id INTEGER NOT NULL REFERENCES items(id), created_at TEXT NOT NULL, PRIMARY KEY (blocker_id, blocked_id), CHECK (blocker_id <> blocked_id))`,
		`CREATE TABLE status_history (id INTEGER PRIMARY KEY, item_id INTEGER NOT NULL REFERENCES items(id), status TEXT NOT NULL, changed_at TEXT NOT NULL)`,
		`CREATE TABLE attachments (id INTEGER PRIMARY KEY, item_id INTEGER NOT NULL REFERENCES items(id), name TEXT NOT NULL, content_type TEXT NOT NULL, size INTEGER NOT NULL, data BLOB NOT NULL, created_at TEXT NOT NULL, deleted_at TEXT)`,
		`INSERT INTO users (id, name, color, short, created_at) VALUES (1, 'Evan', '#4e79a7', 'Eva', '2026-01-01T00:00:00Z'), (7, 'Sam', 'teal', '', '2026-01-01T00:00:00.123456789Z')`,
		`INSERT INTO key_counters (type, next) VALUES ('ongoing', 2), ('project', 2), ('task', 12)`,
		`INSERT INTO items (id, type, num, key, parent_id, title, description, owner_id, assignee_id, status, start_date, start_firm, end_date, end_firm, urgency, importance, blocked, color, sort_order, created_at, updated_at, deleted_at) VALUES
			(1, 'ongoing', 1, 'N-1', NULL, 'Maint', 'desc', 1, NULL, NULL, NULL, 0, NULL, 0, NULL, NULL, 0, '#2a9d8f', 0, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', NULL),
			(2, 'project', 1, 'P-1', NULL, 'Proj', '', NULL, 7, 'in-progress', '2026-01-02', 1, '2026-02-01', 0, NULL, NULL, 0, '', 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', NULL),
			(3, 'task', 1, 'T-1', 1, 'Fix', 'the roof', 1, 1, 'todo', NULL, 0, '2026-03-01', 1, 7, 5, 1, '', 0, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00.987Z', NULL),
			(9, 'task', 2, 'T-2', 2, 'Gone', '', NULL, NULL, 'done', NULL, 0, NULL, 0, 5, 5, 0, '', 0, '2026-01-01T00:00:00Z', '2026-01-03T00:00:00Z', '2026-01-03T00:00:00Z')`,
		`INSERT INTO dependencies (blocker_id, blocked_id, created_at) VALUES (2, 3, '2026-01-01T00:00:00Z')`,
		`INSERT INTO status_history (item_id, status, changed_at) VALUES (3, 'todo', '2026-01-01T00:00:00Z'), (9, 'todo', '2026-01-01T00:00:00Z'), (9, 'done', '2026-01-02T00:00:00Z')`,
		`INSERT INTO attachments (item_id, name, content_type, size, data, created_at) VALUES (3, 'a.txt', 'text/plain', 2, X'6869', '2026-01-01T00:00:00Z')`,
		`PRAGMA user_version = 5`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	ok(t, db.Close())
	before := sum(t, path)

	st := testdb.New(t)
	rep, err := Run(ctx, st.Pool, path)
	ok(t, err)
	if sum(t, path) != before {
		t.Error("the old file was changed")
	}
	if left, _ := filepath.Glob(path + "*"); len(left) != 1 {
		t.Errorf("files beside the old file: %v", left)
	}
	if len(rep.Users) != 2 || !rep.Users[0].MadeAdmin || rep.Users[1].MadeAdmin || rep.AdminMade != "" || rep.Users[1].ColorSet != "" {
		t.Fatalf("users: %+v", rep.Users)
	}
	evan, sam := rep.Users[0].NewID, rep.Users[1].NewID
	items, err := st.ListItems(ctx)
	ok(t, err)
	if len(items) != 3 {
		t.Fatalf("%d live items", len(items))
	}
	byKey := map[string]store.Item{}
	for _, it := range items {
		byKey[it.Key] = it
	}
	if it := byKey["N-1"]; it.ID != 1 || it.Color != "#2a9d8f" || it.OwnerID == nil || *it.OwnerID != evan || it.Status != nil {
		t.Errorf("N-1: %+v", it)
	}
	if it := byKey["P-1"]; it.ID != 2 || it.AssigneeID == nil || *it.AssigneeID != sam || it.StartDate == nil || *it.StartDate != "2026-01-02" || !it.StartFirm || it.EndFirm || len(it.Blocks) != 1 {
		t.Errorf("P-1: %+v", it)
	}
	if it := byKey["T-1"]; it.ID != 3 || !it.Blocked || it.Effort != nil || it.Urgency == nil || *it.Urgency != 7 || it.UpdatedAt != "2026-01-01T00:00:00Z" || len(it.Attachments) != 1 || it.Attachments[0].Size != 2 {
		t.Errorf("T-1: %+v", it)
	}
	// The counter of the file is kept where it is ahead of the items.
	next, err := st.CreateItem(ctx, store.NewItem{Type: "task", Patch: store.Patch{Title: p("New"), ParentID: p(int64(1))}})
	ok(t, err)
	if next.Key != "T-12" || next.ID != 10 {
		t.Errorf("the next task: %d %s", next.ID, next.Key)
	}
	users, err := st.ListUsers(ctx)
	ok(t, err)
	if len(users) != 2 || users[0].Short != "Eva" || users[0].CreatedAt != "2026-01-01T00:00:00Z" || users[1].Color != store.PaletteColor(sam) || users[1].CreatedAt != "2026-01-01T00:00:00Z" {
		t.Errorf("users: %+v", users)
	}
}

// What the columns cannot hold is brought into shape, and said.
func TestImportOddities(t *testing.T) {
	f := build(t)
	db, err := sql.Open("sqlite", "file:"+f.path)
	ok(t, err)
	long := strings.Repeat("long ", 60) // 300 characters
	for _, q := range []string{
		`UPDATE items SET title = 'nul' || char(0) || 'l', description = 'a' || char(0) || 'b' WHERE key = 'T-1'`,
		`UPDATE items SET title = '` + long + `', description = 'body' WHERE key = 'T-2'`,
		`UPDATE items SET created_at = 'yesterday' WHERE key = 'P-1'`,
		`UPDATE items SET owner_id = 99 WHERE key = 'P-2'`,
		`INSERT INTO user_prefs (user_id, key, value) VALUES (` + strconv.FormatInt(f.evan, 10) + `, 'gone_pref', '1')`,
		`INSERT INTO settings (key, value) VALUES ('old_setting', 'x')`,
		`UPDATE user_prefs SET value = '{"owner":"99","assignee":""}' WHERE key = 'filters' AND user_id = ` + strconv.FormatInt(f.sam, 10),
	} {
		if _, err := db.Exec("PRAGMA foreign_keys = OFF; " + q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	ok(t, db.Close())
	st := testdb.New(t)
	rep, err := Run(ctx, st.Pool, f.path)
	ok(t, err)
	items, err := st.ListItems(ctx)
	ok(t, err)
	byKey := map[string]store.Item{}
	for _, it := range items {
		byKey[it.Key] = it
	}
	if it := byKey["T-1"]; it.Title != "null" || it.Description != "ab" {
		t.Errorf("T-1: %q %q", it.Title, it.Description)
	}
	if it := byKey["T-2"]; len([]rune(it.Title)) != 255 || it.Description != strings.TrimSpace(long)+"\n\nbody" {
		t.Errorf("T-2: %q %q", it.Title, it.Description)
	}
	if it := byKey["P-2"]; it.OwnerID != nil {
		t.Errorf("P-2 is owned by %d", *it.OwnerID)
	}
	if it := byKey["P-1"]; it.CreatedAt == "" {
		t.Errorf("P-1: %+v", it)
	}
	var samNew int64
	for _, u := range rep.Users {
		if u.OldID == f.sam {
			samNew = u.NewID
		}
	}
	if prefs, err := st.UserPrefs(ctx, samNew); err != nil || prefs["filters"] != `{"owner":"","assignee":""}` {
		t.Errorf("filters naming a user who is not there: %v %v", prefs["filters"], err)
	}
	all := strings.Join(rep.Warnings, "\n")
	for _, want := range []string{"item T-2: its title is longer than 255", `the time "yesterday" cannot be read`, "item P-2 refers to user 99", `preference "gone_pref"`, `setting "old_setting"`} {
		if !strings.Contains(all, want) {
			t.Errorf("no warning about %q in:\n%s", want, all)
		}
	}
}

func TestImportRefusals(t *testing.T) {
	f := build(t)
	// A schema that was never migrated.
	if _, err := Run(ctx, testdb.EmptyPool(t), f.path); err == nil || !strings.Contains(err.Error(), "planner migrate") {
		t.Errorf("into an unmigrated schema: %v", err)
	}
	st := testdb.New(t)
	dir := t.TempDir()
	// No file, a directory, a file that is no database, a database that is not Planner's.
	if _, err := Run(ctx, st.Pool, filepath.Join(dir, "nothing.db")); err == nil {
		t.Error("a file that is not there was imported")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("a missing file was created: %v", left)
	}
	if _, err := Run(ctx, st.Pool, dir); err == nil {
		t.Error("a directory was imported")
	}
	text := filepath.Join(dir, "notes.txt")
	ok(t, os.WriteFile(text, []byte("this is not a database, however long it goes on for\n"), 0o600))
	if _, err := Run(ctx, st.Pool, text); err == nil {
		t.Error("a text file was imported")
	}
	other := filepath.Join(dir, "other.db")
	db, err := sql.Open("sqlite", "file:"+other)
	ok(t, err)
	_, err = db.Exec(`CREATE TABLE things (id INTEGER PRIMARY KEY)`)
	ok(t, err)
	ok(t, db.Close())
	if _, err := Run(ctx, st.Pool, other); err == nil || !strings.Contains(err.Error(), "not a Planner database") {
		t.Errorf("another program's database: %v", err)
	}
	if n := count(t, st.Pool, `SELECT COUNT(*) FROM Users`); n != 0 {
		t.Errorf("%d users after refusals", n)
	}
	// An empty Planner file is fine: nothing to copy.
	empty := filepath.Join(dir, "empty.db")
	s, err := legacy.Open(empty)
	ok(t, err)
	ok(t, s.Close())
	rep, err := Run(ctx, st.Pool, empty)
	if err != nil || len(rep.Users) != 0 || rep.Rows["Items"] != 0 {
		t.Errorf("an empty file: %+v %v", rep, err)
	}
}

// Changes the service had not yet moved from the write-ahead log into the
// file are imported too, and the backup has them.
func TestImportReadsTheLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "planner.db")
	s, err := legacy.Open(path)
	ok(t, err)
	if _, err := s.CreateItem(legacy.NewItem{Type: "project", Patch: legacy.Patch{Title: p("In the log")}}); err != nil {
		t.Fatal(err)
	}
	// As a service that was killed leaves it: the log beside the file, the
	// file without the item. (Closing would fold the log in.)
	if _, err := os.Stat(path + "-wal"); err != nil {
		t.Skipf("no write-ahead log to test with: %v", err)
	}
	crash := filepath.Join(dir, "crashed.db")
	for _, suffix := range []string{"", "-wal"} {
		raw, err := os.ReadFile(path + suffix)
		ok(t, err)
		ok(t, os.WriteFile(crash+suffix, raw, 0o600))
	}
	ok(t, s.Close())

	backups := filepath.Join(dir, "backups")
	copied, err := BackupFile(crash, backups)
	ok(t, err)
	if sum(t, copied) != sum(t, crash) || sum(t, copied+"-wal") != sum(t, crash+"-wal") {
		t.Error("the backup is not the file and its log")
	}
	again, err := BackupFile(crash, backups)
	if err != nil || again == copied {
		t.Errorf("a second backup: %q %v", again, err)
	}
	st := testdb.New(t)
	rep, err := Run(ctx, st.Pool, crash)
	ok(t, err)
	if rep.Rows["Items"] != 1 {
		t.Fatalf("items imported from a file with a log: %d", rep.Rows["Items"])
	}
}

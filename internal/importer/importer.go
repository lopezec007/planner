// Package importer copies the data of a Planner 1.x SQLite file into
// Planner 2.0's PostgreSQL schema (`planner import-sqlite`).
//
// It is run once, when an installation moves behind the Burrow portal, by
// deploy/migrate-to-burrow.sh, as PostgreSQL's superuser: the users of 1.x
// were a table of Planner's own and become users of the portal, whose Core
// schema only the portal's role and a superuser may write.
//
// Everything happens in one transaction: either the whole file is in, or
// the schema is as it was.
//
//   - The file itself is never opened. It is copied (with its write-ahead
//     log, if the service left one) into a temporary directory, and the copy
//     is opened with Planner 1.8's own store (package legacy), which brings a
//     file of any earlier version up to 1.8's schema the way starting 1.8 on
//     it would have.
//   - Users are matched to the portal's by name, whatever the case; the ones
//     the portal lacks are added with their colour and no password (they
//     choose one at their first login). A matched user who has no colour in
//     the portal gets the one they had in Planner. If the portal then has no
//     admin at all, its lowest-numbered person becomes one.
//   - Every row is copied under its old id, with users' ids rewritten;
//     dependencies, which had no id, are numbered in the order they were
//     made. The sequences and the key counters are set to follow on.
//   - A schema that already holds items is refused.
//
// What PostgreSQL's columns cannot hold as it is, is brought into shape and
// said so in the report's warnings: time stamps lose their fractions of a
// second, NUL characters are dropped from text, a title longer than 255
// characters is cut (and kept whole at the top of the description).
package importer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"planner/internal/db"
	"planner/internal/legacy"
	"planner/internal/store"
)

// UserMove says what became of one user of the file.
type UserMove struct {
	OldID   int64  // the id in the file
	OldName string // the name in the file
	NewID   int64  // the id in the portal
	NewName string // the name in the portal (it may differ in case)
	Added   bool   // the portal had no such user
	// ColorSet is the colour the portal's user was given: the file's, for an
	// added user and for a matched one who had none; "" otherwise.
	ColorSet  string
	MadeAdmin bool // the portal had no admin, and this is its lowest-numbered person
}

// Report is what an import did.
type Report struct {
	Users []UserMove
	// AdminMade names the portal user who was made an admin, when that was
	// not one of the file's users; "" otherwise (see UserMove.MadeAdmin).
	AdminMade string
	// Rows counts the rows written, by table.
	Rows map[string]int
	// Warnings lists what could not be copied as it was.
	Warnings []string
}

// tables is the order Rows is printed in.
var tables = []string{"Items", "Dependencies", "Status_History", "Attachments", "Settings", "User_Profiles", "User_Prefs", "Scratch_Pads"}

// Print writes the report as the command shows it.
func (r *Report) Print(w io.Writer) {
	fmt.Fprintln(w, "Users (Planner 1.x -> Burrow):")
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, u := range r.Users {
		what := "matched"
		if u.Added {
			what = "added, without a password"
		}
		if u.ColorSet != "" {
			what += ", colour " + u.ColorSet
		}
		if u.MadeAdmin {
			what += ", made an admin"
		}
		fmt.Fprintf(tw, "  %d\t%s\t->\t%d\t%s\t(%s)\n", u.OldID, u.OldName, u.NewID, u.NewName, what)
	}
	tw.Flush()
	if len(r.Users) == 0 {
		fmt.Fprintln(w, "  (the file has no users)")
	}
	if r.AdminMade != "" {
		fmt.Fprintf(w, "Burrow had no admin: %s was made one.\n", r.AdminMade)
	}
	fmt.Fprintln(w, "Rows copied:")
	tw = tabwriter.NewWriter(w, 0, 4, 2, ' ', tabwriter.AlignRight)
	for _, t := range tables {
		fmt.Fprintf(tw, "  %s\t%d\t\n", t, r.Rows[t])
	}
	tw.Flush()
	for _, msg := range r.Warnings {
		fmt.Fprintln(w, "warning:", msg)
	}
}

func (r *Report) warn(format string, a ...any) {
	r.Warnings = append(r.Warnings, fmt.Sprintf(format, a...))
}

// Run copies the Planner 1.x SQLite file at path into the schema the pool's
// sessions work in, which must be migrated and hold no items, and into the
// portal's Users further down their search path. On an error nothing has
// changed.
func Run(ctx context.Context, pool *pgxpool.Pool, path string) (*Report, error) {
	// The schema must be this build's: the import does not migrate (run as
	// a superuser, that would make the tables the superuser's).
	target, err := db.Target()
	if err != nil {
		return nil, err
	}
	version, err := db.Version(ctx, pool)
	if err != nil {
		return nil, err
	}
	if version != target {
		return nil, fmt.Errorf("the schema is at version %d and this build needs %d: run `planner migrate` first (as the planner user)", version, target)
	}

	old, cleanup, err := open(path)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	rep := &Report{Rows: map[string]int{}}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		im := &importing{ctx: ctx, tx: tx, old: old.DB(), rep: rep, now: time.Now().UTC().Truncate(time.Second)}
		return im.run()
	})
	if err != nil {
		return nil, err
	}
	return rep, nil
}

// open copies the file at path into a temporary directory and opens the copy
// with Planner 1.8's store, which migrates it to 1.8's schema. cleanup closes
// it and removes the directory.
func open(path string) (st *legacy.Store, cleanup func(), err error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%s is not a file", path)
	}
	dir, err := os.MkdirTemp("", "planner-import-")
	if err != nil {
		return nil, nil, err
	}
	remove := func() { os.RemoveAll(dir) }
	defer func() {
		if err != nil {
			remove()
		}
	}()
	work := filepath.Join(dir, "planner.db")
	if err := copyFile(path, work); err != nil {
		return nil, nil, fmt.Errorf("copy %s (to %s; set TMPDIR to use another place): %w", path, dir, err)
	}
	// Changes the service had not yet moved into the file are in its
	// write-ahead log; SQLite replays a log it finds beside the copy.
	if _, werr := os.Stat(path + "-wal"); werr == nil {
		if err := copyFile(path+"-wal", work+"-wal"); err != nil {
			return nil, nil, fmt.Errorf("copy %s-wal: %w", path, err)
		}
	}

	// Planner's file, and not just any SQLite file (or none: Open would
	// make a new, empty database of one)?
	raw, err := sql.Open("sqlite", "file:"+work)
	if err != nil {
		return nil, nil, err
	}
	var n int
	err = raw.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('items', 'users')`).Scan(&n)
	raw.Close()
	if err != nil {
		return nil, nil, fmt.Errorf("%s is not a SQLite database: %w", path, err)
	}
	if n != 2 {
		return nil, nil, fmt.Errorf("%s is not a Planner database: it has no items and users tables", path)
	}

	st, err = legacy.Open(work)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s as a Planner 1.x database: %w", path, err)
	}
	return st, func() { st.Close(); remove() }, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// importing is one import under way.
type importing struct {
	ctx context.Context
	tx  pgx.Tx
	old *sql.DB
	rep *Report
	now time.Time // what a time stamp that cannot be read becomes

	users    map[int64]int64 // the file's user ids -> the portal's
	types    map[string]int64
	statuses map[string]int64
}

func (im *importing) run() error {
	// One at a time with whatever else writes (a service that should not be
	// running, a second import).
	if _, err := im.tx.Exec(im.ctx, `SELECT pg_advisory_xact_lock($1, hashtext(current_schema()))`, int32(0x504c4e52)); err != nil {
		return err
	}
	var schema string
	var items int
	if err := im.tx.QueryRow(im.ctx, `SELECT current_schema(), (SELECT COUNT(*) FROM Items)`).Scan(&schema, &items); err != nil {
		return err
	}
	if items > 0 {
		return fmt.Errorf("schema %s already holds %d item(s): the import is for a new, empty schema and was not run", schema, items)
	}
	var err error
	if im.types, err = im.vocabulary(`SELECT Name, ID FROM Item_Types`); err != nil {
		return err
	}
	if im.statuses, err = im.vocabulary(`SELECT Name, ID FROM Statuses`); err != nil {
		return err
	}
	for _, step := range []func() error{
		im.copyUsers, im.copyItems, im.copyDependencies, im.copyHistory, im.copyAttachments,
		im.copySettings, im.copyPrefs, im.copyScratch, im.setCounters,
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func (im *importing) vocabulary(query string) (map[string]int64, error) {
	rows, err := im.tx.Query(im.ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var name string
		var id int64
		if err := rows.Scan(&name, &id); err != nil {
			return nil, err
		}
		out[name] = id
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- values

// text is a string of the file as PostgreSQL can store it: valid UTF-8
// without NUL characters.
func text(s string) string {
	if strings.ContainsRune(s, 0) {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return s
}

// cut shortens s to at most n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// stamp reads one of the file's time stamps (RFC 3339, with or without
// fractions of a second) as a *_UTC column's value.
func stamp(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC().Truncate(time.Second), true
}

// stampOr is stamp with a value for a stamp that cannot be read.
func (im *importing) stampOr(s string, fallback time.Time, what string) time.Time {
	if t, ok := stamp(s); ok {
		return t
	}
	im.rep.warn("%s: the time %q cannot be read; %s is used instead", what, s, fallback.Format(time.RFC3339))
	return fallback
}

var lowerColor = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// ---------------------------------------------------------------- users

type coreUser struct {
	id      int64
	name    string
	color   *string
	virtual bool
}

func (im *importing) copyUsers() error {
	rows, err := im.tx.Query(im.ctx, `SELECT ID, Name, Color, Is_Virtual FROM Users ORDER BY ID`)
	if err != nil {
		return err
	}
	core, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (coreUser, error) {
		var u coreUser
		err := r.Scan(&u.id, &u.name, &u.color, &u.virtual)
		return u, err
	})
	if err != nil {
		return err
	}
	byName := map[string]*coreUser{}
	byLower := map[string][]*coreUser{}
	for i := range core {
		u := &core[i]
		byName[u.name] = u
		byLower[strings.ToLower(u.name)] = append(byLower[strings.ToLower(u.name)], u)
	}

	type oldUser struct {
		id                               int64
		name, color, short, hotkey, made string
	}
	var olds []oldUser
	orows, err := im.old.Query(`SELECT id, name, color, short, hotkey, created_at FROM users ORDER BY id`)
	if err != nil {
		return err
	}
	for orows.Next() {
		var u oldUser
		if err := orows.Scan(&u.id, &u.name, &u.color, &u.short, &u.hotkey, &u.made); err != nil {
			orows.Close()
			return err
		}
		olds = append(olds, u)
	}
	orows.Close()
	if err := orows.Err(); err != nil {
		return err
	}

	// The hotkeys are the file's: one a profile here already has would
	// collide with them.
	if _, err := im.tx.Exec(im.ctx, `UPDATE User_Profiles SET Hotkey = NULL WHERE Hotkey IS NOT NULL`); err != nil {
		return err
	}

	im.users = map[int64]int64{}
	taken := map[int64]bool{} // portal users a user of the file has become
	// Two passes, so that a user whose name the portal has exactly is not
	// beaten to it by one who differs in case.
	match := make([]*coreUser, len(olds))
	for i, u := range olds {
		if c := byName[text(u.name)]; c != nil && !taken[c.id] {
			match[i], taken[c.id] = c, true
		}
	}
	for i, u := range olds {
		if match[i] != nil {
			continue
		}
		for _, c := range byLower[strings.ToLower(text(u.name))] {
			if !taken[c.id] {
				match[i], taken[c.id] = c, true
				break
			}
		}
	}
	for i, u := range olds {
		name := text(u.name)
		color := strings.ToLower(u.color)
		if !lowerColor.MatchString(color) {
			color = ""
		}
		move := UserMove{OldID: u.id, OldName: u.name}
		if c := match[i]; c != nil {
			move.NewID, move.NewName = c.id, c.name
			if c.color == nil && color != "" {
				if _, err := im.tx.Exec(im.ctx, `UPDATE Users SET Color = $2 WHERE ID = $1`, c.id, color); err != nil {
					return fmt.Errorf("user %q: %w", name, err)
				}
				move.ColorSet = color
			}
		} else {
			if n := utf8.RuneCountInString(name); n == 0 || n > 127 {
				return fmt.Errorf("user %d of the file has a name of %d characters, and a user of Burrow has 1 to 127: rename them in Planner 1.x first", u.id, n)
			}
			var colorArg *string
			if color != "" {
				colorArg = &color
			}
			if err := im.tx.QueryRow(im.ctx, `INSERT INTO Users (Name, Color) VALUES ($1, $2) RETURNING ID`, name, colorArg).Scan(&move.NewID); err != nil {
				return fmt.Errorf("add user %q to Burrow: %w", name, err)
			}
			move.NewName, move.Added, move.ColorSet = name, true, color
		}
		im.users[u.id] = move.NewID
		im.rep.Users = append(im.rep.Users, move)

		// What Planner alone knows about them.
		short := cut(strings.TrimSpace(text(u.short)), store.MaxShort)
		var shortArg, hotkeyArg *string
		if short != "" {
			shortArg = &short
		}
		if hk := strings.TrimSpace(text(u.hotkey)); utf8.RuneCountInString(hk) == 1 {
			hk = strings.ToLower(hk)
			hotkeyArg = &hk
		}
		made := im.stampOr(u.made, im.now, fmt.Sprintf("user %q", name))
		if _, err := im.tx.Exec(im.ctx, `
			INSERT INTO User_Profiles (User_ID, Short, Hotkey, Created_UTC) VALUES ($1, $2, $3, $4)
			ON CONFLICT (User_ID) DO UPDATE SET Short = EXCLUDED.Short, Hotkey = EXCLUDED.Hotkey, Created_UTC = EXCLUDED.Created_UTC`,
			move.NewID, shortArg, hotkeyArg, made); err != nil {
			return fmt.Errorf("profile of user %q: %w", name, err)
		}
		im.rep.Rows["User_Profiles"]++
	}

	// A portal nobody can administer is no use: its first person becomes an
	// admin if there is none.
	var adminID *int64
	var adminName *string
	err = im.tx.QueryRow(im.ctx, `
		UPDATE Users SET Is_Admin = true
		 WHERE ID = (SELECT MIN(ID) FROM Users WHERE NOT Is_Virtual)
		   AND NOT EXISTS (SELECT 1 FROM Users WHERE Is_Admin)
		RETURNING ID, Name`).Scan(&adminID, &adminName)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if adminID != nil {
		found := false
		for i := range im.rep.Users {
			if im.rep.Users[i].NewID == *adminID {
				im.rep.Users[i].MadeAdmin, found = true, true
			}
		}
		if !found {
			im.rep.AdminMade = *adminName
		}
	}
	return nil
}

// user is the portal's id for one of the file's, or nil (with a warning)
// when the file has no such user.
func (im *importing) user(id *int64, what string) *int64 {
	if id == nil {
		return nil
	}
	if n, ok := im.users[*id]; ok {
		return &n
	}
	im.rep.warn("%s refers to user %d, whom the file does not have: left empty", what, *id)
	return nil
}

// ---------------------------------------------------------------- items

func (im *importing) copyItems() error {
	// When each item was deleted, as the file says it: a child deleted at
	// its parent's very instant went with the parent, and comes back with it.
	deleted := map[int64]string{}
	drows, err := im.old.Query(`SELECT id, deleted_at FROM items WHERE deleted_at IS NOT NULL`)
	if err != nil {
		return err
	}
	for drows.Next() {
		var id int64
		var at string
		if err := drows.Scan(&id, &at); err != nil {
			drows.Close()
			return err
		}
		deleted[id] = at
	}
	drows.Close()
	if err := drows.Err(); err != nil {
		return err
	}

	// Parents first: a task's parent must be there before the task.
	rows, err := im.old.Query(`SELECT id, type, num, key, parent_id, title, description, owner_id, assignee_id, status,
		start_date, start_firm, end_date, end_firm, urgency, importance, effort, blocked, color, sort_order,
		created_at, updated_at, deleted_at
		FROM items ORDER BY parent_id IS NOT NULL, id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id, num, order                int64
			typ, key, title, desc, color  string
			parent, owner, assignee       *int64
			status, start, end, deletedAt *string
			startFirm, endFirm, blocked   bool
			urgency, importance, effort   *int64
			created, updated              string
		)
		if err := rows.Scan(&id, &typ, &num, &key, &parent, &title, &desc, &owner, &assignee, &status,
			&start, &startFirm, &end, &endFirm, &urgency, &importance, &effort, &blocked, &color, &order,
			&created, &updated, &deletedAt); err != nil {
			return err
		}
		what := "item " + key
		typeID, ok := im.types[typ]
		if !ok {
			return fmt.Errorf("%s has the type %q, which Planner does not know", what, typ)
		}
		var statusID *int64
		if status != nil && *status != "" {
			sid, ok := im.statuses[*status]
			if !ok {
				return fmt.Errorf("%s has the status %q, which Planner does not know", what, *status)
			}
			statusID = &sid
		}
		title, desc = strings.TrimSpace(text(title)), text(desc)
		if title == "" {
			title = "(untitled)"
			im.rep.warn("%s had no title: it is now %q", what, title)
		}
		if utf8.RuneCountInString(title) > 255 {
			im.rep.warn("%s: its title is longer than 255 characters and was cut; the whole of it is now at the top of its description", what)
			desc = title + "\n\n" + desc
			title = cut(title, 255)
		}
		date := func(d *string, name string) any {
			if d == nil || *d == "" {
				return nil
			}
			t, err := time.Parse("2006-01-02", *d)
			if err != nil || t.Year() < 1 {
				im.rep.warn("%s: its %s date %q is not a date and was dropped", what, name, *d)
				return nil
			}
			return t
		}
		startArg, endArg := date(start, "start"), date(end, "end")
		if effort != nil && *effort <= 0 {
			im.rep.warn("%s: its effort of %d minutes is not one and was dropped", what, *effort)
			effort = nil
		}
		var colorArg *string
		if color != "" {
			if regexp.MustCompile(`^#[0-9a-fA-F]{6}$`).MatchString(color) {
				colorArg = &color
			} else {
				im.rep.warn("%s: its colour %q is not one and was dropped", what, color)
			}
		}
		createdAt := im.stampOr(created, im.now, what)
		updatedAt := im.stampOr(updated, createdAt, what)
		ownerID, assigneeID := im.user(owner, what), im.user(assignee, what)

		var deletedArg *time.Time
		var withParent bool
		var deletedOwner, deletedAssignee *int64
		if deletedAt != nil {
			t := im.stampOr(*deletedAt, updatedAt, what)
			deletedArg = &t
			if parent != nil {
				if at, gone := deleted[*parent]; gone && at == *deletedAt {
					withParent = true
				}
			}
			// A deleted item's users are kept aside (see the schema).
			deletedOwner, deletedAssignee, ownerID, assigneeID = ownerID, assigneeID, nil, nil
		}
		if _, err := im.tx.Exec(im.ctx, `INSERT INTO Items (ID, Item_Type_ID, Num, Key, Parent_ID, Title, Description, Owner_ID, Assignee_ID,
			Status_ID, Start_Date, Is_Start_Firm, End_Date, Is_End_Firm, Urgency, Importance, Effort_Minutes, Is_Blocked, Color,
			Sort_Order, Created_UTC, Updated_UTC, Deleted_UTC, Is_Deleted_With_Parent, Deleted_Owner_ID, Deleted_Assignee_ID)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26)`,
			id, typeID, num, text(key), parent, title, desc, ownerID, assigneeID,
			statusID, startArg, startFirm && startArg != nil, endArg, endFirm && endArg != nil, urgency, importance, effort, blocked, colorArg,
			order, createdAt, updatedAt, deletedArg, withParent, deletedOwner, deletedAssignee); err != nil {
			return fmt.Errorf("%s (id %d): %w", what, id, err)
		}
		im.rep.Rows["Items"]++
	}
	return rows.Err()
}

func (im *importing) copyDependencies() error {
	// They had no id; they get one in the order they were made, which is
	// the order they are listed in.
	rows, err := im.old.Query(`SELECT blocker_id, blocked_id, created_at FROM dependencies ORDER BY created_at, blocker_id, blocked_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b int64
		var created string
		if err := rows.Scan(&a, &b, &created); err != nil {
			return err
		}
		at := im.stampOr(created, im.now, fmt.Sprintf("dependency %d -> %d", a, b))
		if _, err := im.tx.Exec(im.ctx, `INSERT INTO Dependencies (Blocker_ID, Blocked_ID, Created_UTC) VALUES ($1, $2, $3)`, a, b, at); err != nil {
			return fmt.Errorf("dependency %d -> %d: %w", a, b, err)
		}
		im.rep.Rows["Dependencies"]++
	}
	return rows.Err()
}

func (im *importing) copyHistory() error {
	rows, err := im.old.Query(`SELECT id, item_id, status, changed_at FROM status_history ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, item int64
		var status, changed string
		if err := rows.Scan(&id, &item, &status, &changed); err != nil {
			return err
		}
		what := fmt.Sprintf("status history row %d", id)
		sid, ok := im.statuses[status]
		if !ok {
			im.rep.warn("%s has the status %q, which Planner does not know: left out", what, status)
			continue
		}
		if _, err := im.tx.Exec(im.ctx, `INSERT INTO Status_History (ID, Item_ID, Status_ID, Changed_UTC) VALUES ($1, $2, $3, $4)`,
			id, item, sid, im.stampOr(changed, im.now, what)); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		im.rep.Rows["Status_History"]++
	}
	return rows.Err()
}

func (im *importing) copyAttachments() error {
	// One file at a time: each is read into memory whole.
	rows, err := im.old.Query(`SELECT id, item_id, name, content_type, data, created_at, deleted_at FROM attachments ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, item int64
		var name, ctype, created string
		var data []byte
		var deletedAt *string
		if err := rows.Scan(&id, &item, &name, &ctype, &data, &created, &deletedAt); err != nil {
			return err
		}
		what := fmt.Sprintf("attachment %d (%s)", id, name)
		if len(data) == 0 {
			im.rep.warn("%s is empty: left out", what)
			continue
		}
		name = strings.TrimSpace(text(name))
		if name == "" {
			name = "file"
		}
		if utf8.RuneCountInString(name) > 255 {
			im.rep.warn("%s: its name is longer than 255 characters and was cut", what)
			name = cut(name, 255)
		}
		ctype = text(ctype)
		if ctype == "" || utf8.RuneCountInString(ctype) > 255 {
			ctype = "application/octet-stream"
		}
		createdAt := im.stampOr(created, im.now, what)
		var deletedArg *time.Time
		if deletedAt != nil {
			t := im.stampOr(*deletedAt, createdAt, what)
			deletedArg = &t
		}
		if _, err := im.tx.Exec(im.ctx, `INSERT INTO Attachments (ID, Item_ID, File_Name, Media_Type, Size_Bytes, Data, Created_UTC, Deleted_UTC)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, id, item, name, ctype, len(data), data, createdAt, deletedArg); err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		im.rep.Rows["Attachments"]++
	}
	return rows.Err()
}

// ---------------------------------------------------------------- settings and what is a user's

func (im *importing) copySettings() error {
	rows, err := im.old.Query(`SELECT key, value FROM settings ORDER BY key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return err
		}
		if _, known := store.SettingDefaults[k]; !known {
			im.rep.warn("setting %q is not one Planner 2.0 has: left out", k)
			continue
		}
		if _, err := im.tx.Exec(im.ctx, `INSERT INTO Settings (Name, Value) VALUES ($1, $2)
			ON CONFLICT (Name) DO UPDATE SET Value = EXCLUDED.Value`, k, text(v)); err != nil {
			return fmt.Errorf("setting %q: %w", k, err)
		}
		im.rep.Rows["Settings"]++
	}
	return rows.Err()
}

func (im *importing) copyPrefs() error {
	rows, err := im.old.Query(`SELECT user_id, key, value FROM user_prefs ORDER BY user_id, key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var user int64
		var k, v string
		if err := rows.Scan(&user, &k, &v); err != nil {
			return err
		}
		if _, known := store.PrefDefaults[k]; !known {
			im.rep.warn("preference %q of user %d is not one Planner 2.0 has: left out", k, user)
			continue
		}
		to := im.user(&user, fmt.Sprintf("preference %q", k))
		if to == nil {
			continue
		}
		if k == "filters" {
			v = im.filters(v)
		}
		if _, err := im.tx.Exec(im.ctx, `INSERT INTO User_Prefs (User_ID, Name, Value) VALUES ($1, $2, $3)
			ON CONFLICT (User_ID, Name) DO UPDATE SET Value = EXCLUDED.Value`, *to, k, text(v)); err != nil {
			return fmt.Errorf("preference %q of user %d: %w", k, user, err)
		}
		im.rep.Rows["User_Prefs"]++
	}
	return rows.Err()
}

var filterUser = regexp.MustCompile(`"(owner|assignee)":\s*"(\d+)"`)

// filters rewrites the user ids a stored "filters" preference names (the
// Owner and Assignee criteria, as strings) to the portal's. A user the file
// does not have becomes "any".
func (im *importing) filters(v string) string {
	return filterUser.ReplaceAllStringFunc(v, func(m string) string {
		parts := filterUser.FindStringSubmatch(m)
		id, _ := strconv.ParseInt(parts[2], 10, 64)
		to := ""
		if n, ok := im.users[id]; ok {
			to = strconv.FormatInt(n, 10)
		}
		return `"` + parts[1] + `":"` + to + `"`
	})
}

func (im *importing) copyScratch() error {
	rows, err := im.old.Query(`SELECT scope, text, updated_at FROM scratch ORDER BY scope`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var scope, body, updated string
		if err := rows.Scan(&scope, &body, &updated); err != nil {
			return err
		}
		what := "scratch pad " + scope
		at := im.stampOr(updated, im.now, what)
		if scope == "global" {
			_, err = im.tx.Exec(im.ctx, `INSERT INTO Scratch_Pads (User_ID, Content, Updated_UTC) VALUES (NULL, $1, $2)
				ON CONFLICT ((User_ID IS NULL)) WHERE User_ID IS NULL
				DO UPDATE SET Content = EXCLUDED.Content, Updated_UTC = EXCLUDED.Updated_UTC`, text(body), at)
		} else {
			id, perr := strconv.ParseInt(strings.TrimPrefix(scope, "user:"), 10, 64)
			if perr != nil || !strings.HasPrefix(scope, "user:") {
				im.rep.warn("%s is neither the shared pad nor a user's: left out", what)
				continue
			}
			to := im.user(&id, what)
			if to == nil {
				continue
			}
			_, err = im.tx.Exec(im.ctx, `INSERT INTO Scratch_Pads (User_ID, Content, Updated_UTC) VALUES ($1, $2, $3)
				ON CONFLICT (User_ID) DO UPDATE SET Content = EXCLUDED.Content, Updated_UTC = EXCLUDED.Updated_UTC`, *to, text(body), at)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		im.rep.Rows["Scratch_Pads"]++
	}
	return rows.Err()
}

// setCounters makes the ids and the keys go on after the copied ones.
func (im *importing) setCounters() error {
	for _, table := range []string{"Items", "Status_History", "Attachments"} {
		// setval(seq, n, false) makes n the next value: 1 for an empty table.
		if _, err := im.tx.Exec(im.ctx, `SELECT setval(pg_get_serial_sequence($1, 'id'),
			COALESCE((SELECT MAX(ID) FROM `+table+`), 0) + 1, false)`, strings.ToLower(table)); err != nil {
			return fmt.Errorf("sequence of %s: %w", table, err)
		}
	}
	// The next number of each type's keys: the file's counter, and in any
	// case past every number in use.
	next := map[string]int64{}
	rows, err := im.old.Query(`SELECT type, next FROM key_counters`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var typ string
		var n int64
		if err := rows.Scan(&typ, &n); err != nil {
			rows.Close()
			return err
		}
		next[typ] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for typ, id := range im.types {
		if _, err := im.tx.Exec(im.ctx, `UPDATE Item_Types SET Next_Num = GREATEST($2::bigint,
			(SELECT COALESCE(MAX(Num), 0) + 1 FROM Items WHERE Item_Type_ID = $1), 1) WHERE ID = $1`, id, next[typ]); err != nil {
			return fmt.Errorf("key counter of %s: %w", typ, err)
		}
	}
	return nil
}

// BackupFile copies the SQLite file at path (and its write-ahead log, when
// the service left one beside it) into dir as planner-1.x-<time>.db, and
// returns the copy's path. The file itself is not touched: it and this copy
// are the way back to Planner 1.x.
func BackupFile(path, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	base := filepath.Join(dir, "planner-1.x-"+time.Now().UTC().Format("20060102-150405"))
	to := base + ".db"
	for n := 2; ; n++ {
		if _, err := os.Stat(to); errors.Is(err, os.ErrNotExist) {
			break
		}
		to = fmt.Sprintf("%s-%d.db", base, n)
	}
	if err := copyFile(path, to); err != nil {
		os.Remove(to)
		return "", err
	}
	if _, err := os.Stat(path + "-wal"); err == nil {
		if err := copyFile(path+"-wal", to+"-wal"); err != nil {
			os.Remove(to)
			os.Remove(to + "-wal")
			return "", err
		}
	}
	return to, nil
}

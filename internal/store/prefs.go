package store

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ---------------------------------------------------------------- user prefs

// PrefDefaults lists every known per-user preference with its default value.
// Unknown keys are rejected by UpdateUserPrefs.
var PrefDefaults = map[string]string{
	"view":     "table", // table | timeline | matrix
	"narrow":   "0",
	"multicol": "0", // the full table flows into side-by-side columns when the window has room for more than one
	// How many columns in that mode: as many as fit, or a number (used as far
	// as the window has room for it).
	"multicol_count": "auto", // auto | 2..6
	"flat":           "0",
	"collapsed":      "[]", // JSON array of collapsed parent item ids
	"sort":           "[]", // JSON array of {"key": ..., "dir": "asc"|"desc"}
	"blocked_last":   "0",
	"closed_last":    "0",        // sink done/cancelled items below everything, including blocked ones
	"bar_color":      "assignee", // assignee | owner | importance | urgency | combo | parent
	"hidden_cols":    "[]",       // JSON array of hidden table columns (see validColumns)
	// Colour-coding by Ongoing/Project (the items' own colours are shared;
	// whether and where they show is per user):
	"parent_colors": "custom",   // custom: a parent row shows its own colour when set | type: always the type colour
	"task_colors":   "type",     // type: task rows take the Task tint from Settings | parent: their Ongoing/Project colour
	"point_color":   "assignee", // Matrix points: assignee | owner | parent
	// The Filters panel criteria, as JSON (see validFilters), or "" for the
	// default Active template. The search text is not kept.
	"filters": "",
	// Matrix point labels: the task key or its title.
	"matrix_labels": "key", // key | title
	// Matrix dot size: the task's effort, or every dot the same size.
	"matrix_size": "effort", // effort | same
	// Matrix: leave done and cancelled tasks out of the plot altogether
	// (they are drawn faintly otherwise).
	"matrix_hide_closed": "0",
	// History: show done and cancelled items however long ago they were
	// closed. Off, an item closed more than closed_days days ago (see
	// SettingDefaults) is left out of every view, whatever the filters.
	"history": "0",
	// The scratch pad panel (see static/js/scratch.js): whether it is open,
	// its width in px, the height of the global pane as a percentage of the
	// panel, and whether lines wrap.
	"scratch_open":  "0",
	"scratch_width": "320",
	"scratch_split": "50",
	"scratch_wrap":  "1",
}

// MaxCollapsed caps the number of ids kept in the "collapsed" preference.
const MaxCollapsed = 10000

// MaxSortKeys caps the number of entries in the "sort" preference.
const MaxSortKeys = 12

// validColumns are the table columns that can be hidden (title and the
// action buttons always show).
var validColumns = map[string]bool{
	"key": true, "parent": true, "status": true, "owner": true, "assignee": true,
	"start": true, "end": true, "urgency": true, "importance": true, "effort": true, "blocked": true,
}

var validSortKeys = map[string]bool{
	"parent": true, "key": true, "title": true, "status": true, "owner": true, "assignee": true,
	"start": true, "end": true, "urgency": true, "importance": true, "effort": true, "blocked": true,
}

func oneOf(v string, opts ...string) bool {
	for _, o := range opts {
		if v == o {
			return true
		}
	}
	return false
}

func validPref(k, v string) error {
	switch k {
	case "view":
		if !oneOf(v, "table", "timeline", "matrix") {
			return verr("view must be one of table, timeline, matrix")
		}
	case "narrow", "multicol", "flat", "blocked_last", "closed_last", "matrix_hide_closed", "history", "scratch_open", "scratch_wrap":
		if v != "0" && v != "1" {
			return verr("%s must be \"0\" or \"1\"", k)
		}
	case "multicol_count":
		if !oneOf(v, "auto", "2", "3", "4", "5", "6") {
			return verr("multicol_count must be auto or 2 to 6")
		}
	case "matrix_labels":
		if !oneOf(v, "key", "title") {
			return verr("matrix_labels must be key or title")
		}
	case "matrix_size":
		if !oneOf(v, "effort", "same") {
			return verr("matrix_size must be effort or same")
		}
	case "scratch_width":
		if n, err := strconv.Atoi(v); err != nil || n < 160 || n > 2000 {
			return verr("scratch_width must be an integer between 160 and 2000")
		}
	case "scratch_split":
		if n, err := strconv.Atoi(v); err != nil || n < 5 || n > 95 {
			return verr("scratch_split must be an integer between 5 and 95")
		}
	case "collapsed":
		var ids []int64
		if err := json.Unmarshal([]byte(v), &ids); err != nil {
			return verr("collapsed must be a JSON array of integers")
		}
		if len(ids) > MaxCollapsed {
			return verr("collapsed may hold at most %d ids", MaxCollapsed)
		}
	case "sort":
		var keys []struct {
			Key string `json:"key"`
			Dir string `json:"dir"`
		}
		dec := json.NewDecoder(strings.NewReader(v))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&keys); err != nil || dec.More() {
			return verr(`sort must be a JSON array of {"key": ..., "dir": "asc"|"desc"}`)
		}
		if len(keys) > MaxSortKeys {
			return verr("sort may hold at most %d entries", MaxSortKeys)
		}
		for _, sk := range keys {
			if !validSortKeys[sk.Key] {
				return verr("unknown sort key %q", sk.Key)
			}
			if sk.Dir != "asc" && sk.Dir != "desc" {
				return verr("sort dir must be asc or desc")
			}
		}
	case "hidden_cols":
		var cols []string
		if err := json.Unmarshal([]byte(v), &cols); err != nil {
			return verr("hidden_cols must be a JSON array of column names")
		}
		for _, c := range cols {
			if !validColumns[c] {
				return verr("unknown column %q", c)
			}
		}
	case "bar_color":
		if !oneOf(v, "assignee", "owner", "importance", "urgency", "combo", "parent") {
			return verr("bar_color must be one of assignee, owner, importance, urgency, combo, parent")
		}
	case "parent_colors":
		if !oneOf(v, "custom", "type") {
			return verr("parent_colors must be custom or type")
		}
	case "task_colors":
		if !oneOf(v, "type", "parent") {
			return verr("task_colors must be type or parent")
		}
	case "point_color":
		if !oneOf(v, "assignee", "owner", "parent") {
			return verr("point_color must be one of assignee, owner, parent")
		}
	case "filters":
		if v != "" {
			return validFilters(v)
		}
	default:
		return verr("unknown preference %q", k)
	}
	return nil
}

// MaxFilterParents is how many Ongoing/Project items the "filters"
// preference can name.
const MaxFilterParents = 200

// validFilters checks the "filters" preference: a JSON object with the
// Filters panel criteria.
func validFilters(v string) error {
	var f struct {
		Types            []string `json:"types"`
		Statuses         []string `json:"statuses"`
		RecentDays       int      `json:"recent_days"`
		RecentAuto       bool     `json:"recent_auto"` // the window is the closed_days setting, not recent_days
		HideEmptyParents bool     `json:"hide_empty_parents"`
		Parents          []int64  `json:"parents"` // ids of Ongoing/Project items: only they and their tasks show
		Owner            string   `json:"owner"`
		Assignee         string   `json:"assignee"`
		Blocked          string   `json:"blocked"`
		EndAfter         string   `json:"end_after"`
		EndBefore        string   `json:"end_before"`
	}
	dec := json.NewDecoder(strings.NewReader(v))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil || dec.More() {
		return verr("filters must be a JSON object of filter criteria")
	}
	for _, t := range f.Types {
		if _, ok := keyPrefix[t]; !ok {
			return verr("filters: unknown type %q", t)
		}
	}
	for _, st := range f.Statuses {
		if !validStatuses[st] {
			return verr("filters: unknown status %q", st)
		}
	}
	if f.RecentDays < 0 || f.RecentDays > 365 {
		return verr("filters: recent_days must be 0 to 365")
	}
	// The ids are not looked up: an item deleted since (or brought back by
	// an undo) is the page's to deal with, as a user who is gone is.
	if len(f.Parents) > MaxFilterParents {
		return verr("filters: at most %d parents", MaxFilterParents)
	}
	for _, id := range f.Parents {
		if id <= 0 {
			return verr("filters: parents must be item ids")
		}
	}
	isUserRef := func(v string) bool {
		if v == "" || v == "none" {
			return true
		}
		_, err := strconv.ParseInt(v, 10, 64)
		return err == nil
	}
	if !isUserRef(f.Owner) || !isUserRef(f.Assignee) {
		return verr("filters: owner and assignee must be \"\", \"none\" or a user id")
	}
	if !oneOf(f.Blocked, "", "yes", "no") {
		return verr("filters: blocked must be \"\", yes or no")
	}
	for _, d := range []string{f.EndAfter, f.EndBefore} {
		if d != "" && !validDate(d) {
			return verr("filters: end dates must be YYYY-MM-DD")
		}
	}
	return nil
}

// UserPrefs returns the user's preferences with defaults applied;
// ErrNotFound for an unknown user.
func (s *Store) UserPrefs(ctx context.Context, userID int64) (map[string]string, error) {
	if err := userExists(ctx, s.Pool, userID); err != nil {
		return nil, err
	}
	return userPrefs(ctx, s.Pool, userID)
}

func userPrefs(ctx context.Context, q querier, userID int64) (map[string]string, error) {
	out := maps.Clone(PrefDefaults)
	rows, err := q.Query(ctx, `SELECT Name, Value FROM User_Prefs WHERE User_ID = $1::bigint`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if _, known := PrefDefaults[k]; known {
			out[k] = v
		}
	}
	return out, rows.Err()
}

// UpdateUserPrefs stores the given values for the user and returns the full
// preference map. Every value is validated before anything is written, and
// the values are written together or not at all.
func (s *Store) UpdateUserPrefs(ctx context.Context, userID int64, vals map[string]string) (map[string]string, error) {
	if err := userExists(ctx, s.Pool, userID); err != nil {
		return nil, err
	}
	for k, v := range vals {
		if err := validPref(k, v); err != nil {
			return nil, err
		}
	}
	var out map[string]string
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		// In the order of the keys: two requests writing the same
		// preferences in different orders would wait for each other for ever.
		for _, k := range slices.Sorted(maps.Keys(vals)) {
			if _, err := tx.Exec(ctx, `INSERT INTO User_Prefs (User_ID, Name, Value) VALUES ($1, $2, $3)
				ON CONFLICT (User_ID, Name) DO UPDATE SET Value = EXCLUDED.Value`, userID, k, vals[k]); err != nil {
				return err
			}
		}
		var err error
		out, err = userPrefs(ctx, tx, userID)
		return err
	})
	if constraintOf(err) == "fk_user_prefs_user_id" {
		return nil, ErrNotFound // deleted in the portal just now
	}
	return out, err
}

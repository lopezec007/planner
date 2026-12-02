package store

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// ---------------------------------------------------------------- settings

// SettingDefaults lists every known setting with its default value. Unknown
// keys are rejected by UpdateSettings.
var SettingDefaults = map[string]string{
	"week_start":       "6", // 0 = Sunday ... 6 = Saturday
	"color_ongoing":    "#2a9d8f",
	"color_project":    "#5b6cff",
	"color_task":       "",        // empty = no tint
	"color_unassigned": "#9aa3ad", // matrix points / timeline bars with no assignee
	// End-date highlighting: a "warn" level and a stronger "alert" level, each
	// with a colour and a window (end dates within date_*_days calendar days of
	// today, where 0 means today or overdue and -1 disables the rule).
	"hl_warn_color":   "#f5a524",
	"hl_alert_color":  "#e5484d",
	"date_warn_days":  "7",
	"date_alert_days": "0",
	// Urgency and importance colour ramps: JSON arrays of 11 entries (values
	// 0-10), each "#rrggbb" or "" for no highlight.
	"urgency_colors":    DefaultRamp,
	"importance_colors": DefaultRamp,
	// Status given to new projects and tasks when the filters in effect admit
	// it (the client falls back to a filter-derived status otherwise).
	"default_status": StatusTodo,
	// How many days a done or cancelled item stays in view after it was
	// closed (0 = not at all): the client leaves older ones out of every
	// view unless the user's "history" preference is on, and the Active
	// template's window is this too. Filters whose "closed within" window
	// follows this setting carry recent_auto (see validFilters).
	"closed_days": "14",
	// The values a task's effort may take, as a JSON array of minutes (see
	// parseEffortOptions); stored sorted ascending.
	"effort_options": DefaultEffortOptions,
	// What each urgency (0-10) and importance (-1 to 10) value means, shown on
	// mouseover: JSON objects from the value (as a string) to its description;
	// values without one are left out (see parseLevelDescriptions).
	"urgency_descriptions":    `{}`,
	"importance_descriptions": `{"-1":"Not important at all"}`,
}

// MaxLevelDescription caps the length (in characters) of one urgency or
// importance description.
const MaxLevelDescription = 200

// parseLevelDescriptions checks an urgency_descriptions (min 0) or
// importance_descriptions (min -1) value and returns it in canonical form:
// keys are whole values in min..10, descriptions are trimmed, and blank ones
// are dropped.
func parseLevelDescriptions(k, v string, min int) (string, error) {
	var in map[string]string
	if err := json.Unmarshal([]byte(v), &in); err != nil || in == nil {
		return "", verr("%s must be a JSON object of value: description", k)
	}
	out := make(map[string]string, len(in))
	for key, text := range in {
		n, err := strconv.Atoi(key)
		if err != nil || n < min || n > 10 || strconv.Itoa(n) != key {
			return "", verr("%s: %q is not a value from %d to 10", k, key, min)
		}
		text = strings.TrimSpace(text)
		if utf8.RuneCountInString(text) > MaxLevelDescription {
			return "", verr("%s: the description of %d is longer than %d characters", k, n, MaxLevelDescription)
		}
		if text != "" {
			out[key] = text
		}
	}
	canon, err := json.Marshal(out) // keys sorted, so equal maps store equal text
	if err != nil {
		return "", err
	}
	return string(canon), nil
}

// levelDescriptionMin is the lowest value each description setting covers.
var levelDescriptionMin = map[string]int{"urgency_descriptions": 0, "importance_descriptions": -1}

// DefaultEffortOptions is 15m, 30m, 1h, 2h, 4h, 8h, 16h, 32h and 64h.
const DefaultEffortOptions = `[15,30,60,120,240,480,960,1920,3840]`

// MaxEffortOptions caps the number of entries in the effort_options setting.
const MaxEffortOptions = 50

// FormatEffort renders minutes the way the client shows effort: 15m, 1h,
// "1h 30m", 64h.
func FormatEffort(minutes int) string {
	h, m := minutes/60, minutes%60
	switch {
	case h == 0:
		return fmt.Sprintf("%dm", m)
	case m == 0:
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

// parseEffortOptions checks an effort_options value (a non-empty JSON array
// of distinct positive integer minutes, at most MaxEffortOptions of them)
// and returns the options sorted ascending.
func parseEffortOptions(v string) ([]int, error) {
	var opts []int
	if err := json.Unmarshal([]byte(v), &opts); err != nil || len(opts) == 0 {
		return nil, verr("effort_options must be a non-empty JSON array of minutes")
	}
	if len(opts) > MaxEffortOptions {
		return nil, verr("effort_options may hold at most %d entries", MaxEffortOptions)
	}
	seen := make(map[int]bool, len(opts))
	for _, o := range opts {
		if o <= 0 {
			return nil, verr("effort_options entries must be positive integers (minutes)")
		}
		if seen[o] {
			return nil, verr("effort_options entries must be distinct: %s appears twice", FormatEffort(o))
		}
		seen[o] = true
	}
	slices.Sort(opts)
	return opts, nil
}

// effortOptions reads the effort_options setting (or its default) as sorted
// minutes.
func effortOptions(ctx context.Context, q querier) ([]int, error) {
	v := SettingDefaults["effort_options"]
	err := q.QueryRow(ctx, `SELECT Value FROM Settings WHERE Name = 'effort_options'`).Scan(&v)
	if err != nil && !isNoRows(err) {
		return nil, err
	}
	return parseEffortOptions(v)
}

// checkEffortOptionsRemoval rejects dropping an option that a live, open
// (not done or cancelled) task still uses. Closed and deleted tasks keep
// their value and do not stand in the way.
func checkEffortOptionsRemoval(ctx context.Context, tx pgx.Tx, old, new []int) error {
	keep := make(map[int]bool, len(new))
	for _, o := range new {
		keep[o] = true
	}
	var problems []string
	for _, o := range old {
		if keep[o] {
			continue
		}
		rows, err := tx.Query(ctx, `
			SELECT i.Key FROM Items i
			  JOIN Item_Types t ON t.ID = i.Item_Type_ID
			  JOIN Statuses s ON s.ID = i.Status_ID
			 WHERE i.Deleted_UTC IS NULL AND t.Name = 'task' AND i.Effort_Minutes = $1 AND NOT s.Is_Closed
			 ORDER BY i.Num`, o)
		if err != nil {
			return err
		}
		keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			problems = append(problems, "effort option "+FormatEffort(o)+" is used by "+strings.Join(keys, ", "))
		}
	}
	if len(problems) > 0 {
		return verr("%s", strings.Join(problems, "; "))
	}
	return nil
}

// LevelCount is the number of urgency/importance values (0-10).
const LevelCount = 11

// DefaultRamp highlights 6-8 in the warn colour and 9-10 in the alert colour.
const DefaultRamp = `["","","","","","","#f5a524","#f5a524","#f5a524","#e5484d","#e5484d"]`

// Settings returns all settings with defaults applied.
func (s *Store) Settings(ctx context.Context) (map[string]string, error) {
	return settings(ctx, s.Pool)
}

func settings(ctx context.Context, q querier) (map[string]string, error) {
	out := maps.Clone(SettingDefaults)
	rows, err := q.Query(ctx, `SELECT Name, Value FROM Settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if _, known := SettingDefaults[k]; known {
			out[k] = v
		}
	}
	return out, rows.Err()
}

func validSetting(k, v string) error {
	switch k {
	case "week_start":
		if len(v) != 1 || v[0] < '0' || v[0] > '6' {
			return verr("week_start must be 0-6")
		}
	case "color_ongoing", "color_project", "color_task", "color_unassigned":
		if v != "" && !validColor(v) {
			return verr("%s must be a #rrggbb hex string or empty", k)
		}
	case "hl_warn_color", "hl_alert_color":
		if !validColor(v) {
			return verr("%s must be a #rrggbb hex string", k)
		}
	case "urgency_colors", "importance_colors":
		var cols []string
		if err := json.Unmarshal([]byte(v), &cols); err != nil || len(cols) != LevelCount {
			return verr("%s must be a JSON array of %d colours", k, LevelCount)
		}
		for _, c := range cols {
			if c != "" && !validColor(c) {
				return verr("%s entries must be #rrggbb or empty", k)
			}
		}
	case "date_warn_days", "date_alert_days":
		if n, err := strconv.Atoi(v); err != nil || n < -1 || n > 365 {
			return verr("%s must be -1 to 365 (-1 disables it)", k)
		}
	case "closed_days":
		if n, err := strconv.Atoi(v); err != nil || n < 0 || n > 365 || strconv.Itoa(n) != v {
			return verr("closed_days must be a whole number of days from 0 to 365")
		}
	case "default_status":
		if !validStatuses[v] {
			return verr("default_status must be one of idea, backlog, todo, in-progress, validating, done, cancelled")
		}
	case "urgency_descriptions", "importance_descriptions":
		if _, err := parseLevelDescriptions(k, v, levelDescriptionMin[k]); err != nil {
			return err
		}
	case "effort_options":
		if _, err := parseEffortOptions(v); err != nil {
			return err
		}
	default:
		return verr("unknown setting %q", k)
	}
	return nil
}

// UpdateSettings stores the given values and returns the full settings.
// effort_options is stored sorted, and dropping an option that an open task
// still uses is a ValidationError naming the option and the tasks. The
// urgency and importance descriptions are stored trimmed, without blanks.
//
// It runs under the write lock (see Store.write): the guard on the effort
// options reads the tasks and then writes the setting, and a task taking an
// option in between would end up with one that is gone.
func (s *Store) UpdateSettings(ctx context.Context, vals map[string]string) (map[string]string, error) {
	for k, v := range vals {
		if err := validSetting(k, v); err != nil {
			return nil, err
		}
		if err := noNUL(k, v); err != nil {
			return nil, err
		}
	}
	vals = maps.Clone(vals)
	var out map[string]string
	err := s.write(ctx, func(tx pgx.Tx) error {
		if v, ok := vals["effort_options"]; ok {
			opts, _ := parseEffortOptions(v) // validated above
			old, err := effortOptions(ctx, tx)
			if err != nil {
				return err
			}
			if err := checkEffortOptionsRemoval(ctx, tx, old, opts); err != nil {
				return err
			}
			canon, _ := json.Marshal(opts)
			vals["effort_options"] = string(canon)
		}
		for k, min := range levelDescriptionMin {
			if v, ok := vals[k]; ok {
				canon, _ := parseLevelDescriptions(k, v, min) // validated above
				vals[k] = canon
			}
		}
		for _, k := range slices.Sorted(maps.Keys(vals)) {
			if _, err := tx.Exec(ctx, `INSERT INTO Settings (Name, Value) VALUES ($1, $2)
				ON CONFLICT (Name) DO UPDATE SET Value = EXCLUDED.Value`, k, vals[k]); err != nil {
				return err
			}
		}
		var err error
		out, err = settings(ctx, tx)
		return err
	})
	return out, err
}

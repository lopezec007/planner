package store

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// ---------------------------------------------------------------- bookmarks

// A bookmark is a user's named snapshot of the page: which view is up and
// how it is set (the filters, the search text, Nested or Flat, the sort,
// the columns, the width, History...). It holds those preferences by their
// keys, in the form the preferences have on the wire, and each is validated
// as the preference is, so a bookmark can always be applied as if the user
// had set its values by hand. They are the user's own (like the
// preferences), in an order of the user's choosing, and go with the user.
// One the user has pinned shows in the title bar, beside the Bookmarks
// button, as well as in the menu.

// Bookmark is one of a user's bookmarks as the API sends it. View maps a
// key of BookmarkKeys to its value.
type Bookmark struct {
	ID        int64             `json:"id"`
	Name      string            `json:"name"`
	View      map[string]string `json:"view"`
	Pinned    bool              `json:"pinned"`
	SortOrder int64             `json:"sort_order"`
	CreatedAt string            `json:"created_at"`
	UpdatedAt string            `json:"updated_at"`
}

// MaxBookmarks caps the number of bookmarks a user may have.
const MaxBookmarks = 50

// MaxBookmarkName caps the length (in characters) of a bookmark's name.
const MaxBookmarkName = 60

// MaxBookmarkSearch caps the length (in characters) of the search text a
// bookmark keeps.
const MaxBookmarkSearch = 200

// BookmarkKeys are what a bookmark may hold: the preferences that make up
// a view, and "search", the search box's text (which is no preference). A
// key left out is the preference's default when the bookmark is applied.
// Not in a bookmark: collapsed parents (they follow the work, not the
// view), the Colours menu and the scratch pad (they are how the page looks
// whatever is shown).
var BookmarkKeys = map[string]bool{
	"view": true, "flat": true, "narrow": true, "multicol": true, "multicol_count": true,
	"sort": true, "blocked_last": true, "closed_last": true, "hidden_cols": true, "filters": true, "history": true,
	"bar_color": true, "point_color": true, "matrix_labels": true, "matrix_size": true, "matrix_hide_closed": true,
	"search": true,
}

// BookmarkScope names a user's bookmarks in change events.
func BookmarkScope(userID int64) string { return "user:" + strconv.FormatInt(userID, 10) }

// checkBookmarkName returns the name trimmed, or a ValidationError.
func checkBookmarkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", verr("a bookmark needs a name")
	case !utf8.ValidString(name):
		return "", verr("the name must be valid UTF-8")
	case utf8.RuneCountInString(name) > MaxBookmarkName:
		return "", verr("a bookmark's name may be at most %d characters", MaxBookmarkName)
	}
	return name, noNUL("the name", name)
}

// checkBookmarkView validates a bookmark's view, key by key.
func checkBookmarkView(v map[string]string) error {
	if v == nil {
		return verr("view must be a JSON object of preferences")
	}
	for _, k := range slices.Sorted(maps.Keys(v)) {
		val := v[k]
		if !BookmarkKeys[k] {
			return verr("a bookmark cannot hold %q", k)
		}
		if err := noNUL(k, val); err != nil {
			return err
		}
		if k == "search" {
			if !utf8.ValidString(val) || utf8.RuneCountInString(val) > MaxBookmarkSearch {
				return verr("search may be at most %d characters", MaxBookmarkSearch)
			}
			continue
		}
		if err := validPref(k, val); err != nil {
			return err
		}
	}
	return nil
}

const bookmarkCols = `ID, Name, Snapshot, Is_Pinned, Sort_Order, Created_UTC, Updated_UTC`

func scanBookmark(r scanner) (*Bookmark, error) {
	var b Bookmark
	var raw []byte
	var created, updated time.Time
	if err := r.Scan(&b.ID, &b.Name, &raw, &b.Pinned, &b.SortOrder, &created, &updated); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &b.View); err != nil {
		return nil, err
	}
	if b.View == nil {
		b.View = map[string]string{}
	}
	b.CreatedAt, b.UpdatedAt = stamp(created), stamp(updated)
	return &b, nil
}

// bookmarkErr turns a refused statement into what the API says.
func bookmarkErr(err error, name string) error {
	switch constraintOf(err) {
	case "un_user_bookmarks_name":
		return verr("you already have a bookmark called %q", name)
	case "fk_user_bookmarks_user_id":
		return ErrNotFound // deleted in the portal just now
	}
	return err
}

// Bookmarks returns the user's bookmarks in their order; ErrNotFound for an
// unknown user.
func (s *Store) Bookmarks(ctx context.Context, userID int64) ([]Bookmark, error) {
	if err := userExists(ctx, s.Pool, userID); err != nil {
		return nil, err
	}
	return bookmarks(ctx, s.Pool, userID)
}

func bookmarks(ctx context.Context, q querier, userID int64) ([]Bookmark, error) {
	rows, err := q.Query(ctx, `SELECT `+bookmarkCols+` FROM User_Bookmarks WHERE User_ID = $1::bigint ORDER BY Sort_Order, ID`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bookmark{}
	for rows.Next() {
		b, err := scanBookmark(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// CreateBookmark adds a bookmark at the end of the user's list, not pinned.
// The name is trimmed and must be new to the user (whatever the case); a
// user has at most MaxBookmarks.
//
// It runs under the write lock: it counts the user's bookmarks and takes the
// next position, and two at once would both see room for one more.
func (s *Store) CreateBookmark(ctx context.Context, userID int64, name string, view map[string]string) (*Bookmark, error) {
	name, err := checkBookmarkName(name)
	if err != nil {
		return nil, err
	}
	if err := checkBookmarkView(view); err != nil {
		return nil, err
	}
	snap, _ := json.Marshal(view)
	var out *Bookmark
	err = s.write(ctx, func(tx pgx.Tx) error {
		if err := userExists(ctx, tx, userID); err != nil {
			return err
		}
		var n, next int64
		if err := tx.QueryRow(ctx, `SELECT COUNT(*), COALESCE(MAX(Sort_Order) + 1, 0) FROM User_Bookmarks WHERE User_ID = $1::bigint`, userID).Scan(&n, &next); err != nil {
			return err
		}
		if n >= MaxBookmarks {
			return verr("you have %d bookmarks, the most there may be: delete one first", MaxBookmarks)
		}
		var err error
		out, err = scanBookmark(tx.QueryRow(ctx, `INSERT INTO User_Bookmarks (User_ID, Name, Sort_Order, Snapshot)
			VALUES ($1, $2, $3, $4::jsonb) RETURNING `+bookmarkCols, userID, name, next, string(snap)))
		return err
	})
	if err != nil {
		return nil, bookmarkErr(err, name)
	}
	return out, nil
}

// UpdateBookmark renames a bookmark (name not nil), replaces its view (view
// not nil) and/or pins or unpins it (pinned not nil); ErrNotFound when the
// user has no such bookmark.
func (s *Store) UpdateBookmark(ctx context.Context, userID, id int64, name *string, view map[string]string, pinned *bool) (*Bookmark, error) {
	var newName any
	if name != nil {
		n, err := checkBookmarkName(*name)
		if err != nil {
			return nil, err
		}
		newName = n
	}
	var snap any
	if view != nil {
		if err := checkBookmarkView(view); err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(view)
		snap = string(raw)
	}
	b, err := scanBookmark(s.Pool.QueryRow(ctx, `UPDATE User_Bookmarks
		SET Name = COALESCE($3::text, Name), Snapshot = COALESCE($4::jsonb, Snapshot),
		    Is_Pinned = COALESCE($5::boolean, Is_Pinned), Updated_UTC = UTC_Now()
		WHERE User_ID = $1::bigint AND ID = $2::bigint RETURNING `+bookmarkCols, userID, id, newName, snap, pinned))
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		shown, _ := newName.(string)
		return nil, bookmarkErr(err, shown)
	}
	return b, nil
}

// DeleteBookmark removes one of the user's bookmarks; ErrNotFound when the
// user has no such bookmark.
func (s *Store) DeleteBookmark(ctx context.Context, userID, id int64) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM User_Bookmarks WHERE User_ID = $1::bigint AND ID = $2::bigint`, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ReorderBookmarks puts the user's bookmarks in the order of ids, which
// must name each of them once, and returns them in that order.
func (s *Store) ReorderBookmarks(ctx context.Context, userID int64, ids []int64) ([]Bookmark, error) {
	var out []Bookmark
	err := s.write(ctx, func(tx pgx.Tx) error {
		if err := userExists(ctx, tx, userID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT ID FROM User_Bookmarks WHERE User_ID = $1::bigint`, userID)
		if err != nil {
			return err
		}
		have, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		want := slices.Clone(ids)
		slices.Sort(have)
		slices.Sort(want)
		if !slices.Equal(have, want) {
			return verr("ids must name each of the user's bookmarks once")
		}
		for i, id := range ids {
			if _, err := tx.Exec(ctx, `UPDATE User_Bookmarks SET Sort_Order = $3 WHERE User_ID = $1::bigint AND ID = $2::bigint`, userID, id, i); err != nil {
				return err
			}
		}
		out, err = bookmarks(ctx, tx, userID)
		return err
	})
	return out, err
}

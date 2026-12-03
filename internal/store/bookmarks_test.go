package store

import (
	"errors"
	"strings"
	"testing"
)

func TestBookmarks(t *testing.T) {
	s := openTest(t)
	evan := addUser(t, s, "Evan")
	sam := addUser(t, s, "Sam")

	if bs, err := s.Bookmarks(ctx, evan.ID); err != nil || len(bs) != 0 || bs == nil {
		t.Fatalf("no bookmarks yet: %v %v", bs, err)
	}
	if _, err := s.Bookmarks(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bookmarks of no one: %v", err)
	}

	view := map[string]string{
		"view": "matrix", "flat": "0", "sort": `[{"key":"urgency","dir":"desc"}]`, "history": "1",
		"filters": `{"types":[],"statuses":["todo"],"recent_days":0,"recent_auto":false,"hide_empty_parents":false,"owner":"","assignee":"","blocked":"","end_after":"","end_before":""}`,
		"search":  "gutter",
	}
	a, err := s.CreateBookmark(ctx, evan.ID, "  By parent  ", view)
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "By parent" || a.View["view"] != "matrix" || a.View["search"] != "gutter" || a.SortOrder != 0 || a.CreatedAt == "" {
		t.Fatalf("created: %+v", a)
	}
	b, err := s.CreateBookmark(ctx, evan.ID, "Active, flat", map[string]string{"view": "table", "flat": "1"})
	if err != nil || b.SortOrder != 1 {
		t.Fatalf("second: %+v %v", b, err)
	}
	// Names are unique per user whatever the case; another user may have the same.
	if _, err := s.CreateBookmark(ctx, evan.ID, "by PARENT", view); err == nil || !strings.Contains(err.Error(), "already have") {
		t.Fatalf("duplicate name: %v", err)
	}
	if _, err := s.CreateBookmark(ctx, sam.ID, "By parent", view); err != nil {
		t.Fatalf("Sam's own: %v", err)
	}

	// Validated as the preferences are, key by key.
	for _, bad := range []map[string]string{
		nil,
		{"view": "list"},
		{"flat": "yes"},
		{"collapsed": "[]"},   // not part of a view
		{"scratch_open": "1"}, // nor this
		{"nope": "1"},
		{"sort": `[{"key":"nope","dir":"asc"}]`},
		{"filters": `{"statuses":["nope"]}`},
		{"filters": `{"owner":"Sam"}`},
		{"search": strings.Repeat("x", MaxBookmarkSearch+1)},
		{"search": "a\x00b"},
	} {
		if _, err := s.CreateBookmark(ctx, evan.ID, "Bad", bad); !isValidation(err) {
			t.Errorf("view %v: expected a validation error, got %v", bad, err)
		}
	}
	for _, bad := range []string{"", "   ", strings.Repeat("n", MaxBookmarkName+1), "a\x00"} {
		if _, err := s.CreateBookmark(ctx, evan.ID, bad, view); !isValidation(err) {
			t.Errorf("name %q: expected a validation error, got %v", bad, err)
		}
	}
	if _, err := s.CreateBookmark(ctx, 999, "x", view); !errors.Is(err, ErrNotFound) {
		t.Fatalf("for no one: %v", err)
	}
	// A filter naming a user who is gone is accepted, as in the preferences:
	// the page treats it as it treats the live filters.
	if _, err := s.CreateBookmark(ctx, evan.ID, "Gone", map[string]string{"filters": `{"owner":"999"}`}); err != nil {
		t.Fatalf("filter on an unknown user: %v", err)
	}

	// Rename, replace the view, or both; another user's is not found.
	if got, err := s.UpdateBookmark(ctx, evan.ID, a.ID, str("Grouped"), nil, nil); err != nil || got.Name != "Grouped" || got.View["view"] != "matrix" {
		t.Fatalf("rename: %+v %v", got, err)
	}
	if got, err := s.UpdateBookmark(ctx, evan.ID, a.ID, nil, map[string]string{"view": "timeline"}, nil); err != nil || got.Name != "Grouped" || got.View["view"] != "timeline" || len(got.View) != 1 {
		t.Fatalf("new view: %+v %v", got, err)
	}
	if _, err := s.UpdateBookmark(ctx, evan.ID, a.ID, str("active, FLAT"), nil, nil); err == nil || !strings.Contains(err.Error(), "already have") {
		t.Fatalf("rename onto another: %v", err)
	}
	if _, err := s.UpdateBookmark(ctx, evan.ID, a.ID, nil, map[string]string{"view": "x"}, nil); !isValidation(err) {
		t.Fatalf("bad view: %v", err)
	}
	if _, err := s.UpdateBookmark(ctx, sam.ID, a.ID, str("Mine now"), nil, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another's: %v", err)
	}

	// Pinned or not: off to start with, changed on its own, and left alone
	// by a rename or a new view.
	if a.Pinned || b.Pinned {
		t.Fatalf("a new bookmark is not pinned: %+v %+v", a, b)
	}
	on, off := true, false
	if got, err := s.UpdateBookmark(ctx, evan.ID, a.ID, nil, nil, &on); err != nil || !got.Pinned || got.Name != "Grouped" || got.View["view"] != "timeline" {
		t.Fatalf("pin: %+v %v", got, err)
	}
	if got, err := s.UpdateBookmark(ctx, evan.ID, a.ID, str("Grouped"), map[string]string{"view": "timeline"}, nil); err != nil || !got.Pinned {
		t.Fatalf("a pinned one, renamed: %+v %v", got, err)
	}
	if bs, err := s.Bookmarks(ctx, evan.ID); err != nil || !bs[0].Pinned || bs[1].Pinned {
		t.Fatalf("listed: %+v %v", bs, err)
	}
	if _, err := s.UpdateBookmark(ctx, sam.ID, a.ID, nil, nil, &on); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pin another's: %v", err)
	}
	if got, err := s.UpdateBookmark(ctx, evan.ID, a.ID, nil, nil, &off); err != nil || got.Pinned {
		t.Fatalf("unpin: %+v %v", got, err)
	}
	if _, err := s.UpdateBookmark(ctx, evan.ID, a.ID, nil, nil, &on); err != nil {
		t.Fatal(err)
	}

	// Reorder: every bookmark once.
	bs, _ := s.Bookmarks(ctx, evan.ID)
	if len(bs) != 3 {
		t.Fatalf("Evan's: %+v", bs)
	}
	ids := []int64{bs[2].ID, bs[0].ID, bs[1].ID}
	got, err := s.ReorderBookmarks(ctx, evan.ID, ids)
	if err != nil || got[0].ID != ids[0] || got[1].ID != ids[1] || got[2].ID != ids[2] {
		t.Fatalf("reorder: %+v %v", got, err)
	}
	if got[0].Pinned || !got[1].Pinned || got[2].Pinned { // the pin goes with its bookmark
		t.Fatalf("pins after the reorder: %+v", got)
	}
	for _, bad := range [][]int64{ids[:2], {ids[0], ids[0], ids[1]}, append(ids, 999)} {
		if _, err := s.ReorderBookmarks(ctx, evan.ID, bad); !isValidation(err) {
			t.Errorf("reorder %v: %v", bad, err)
		}
	}

	// Delete; another's or a missing one is not found.
	if err := s.DeleteBookmark(ctx, sam.ID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete another's: %v", err)
	}
	if err := s.DeleteBookmark(ctx, evan.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBookmark(ctx, evan.ID, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
	// A new one goes last.
	c, err := s.CreateBookmark(ctx, evan.ID, "Last", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	bs, _ = s.Bookmarks(ctx, evan.ID)
	if bs[len(bs)-1].ID != c.ID || len(c.View) != 0 {
		t.Fatalf("after a new one: %+v", bs)
	}
}

func TestBookmarkLimit(t *testing.T) {
	s := openTest(t)
	u := addUser(t, s, "Evan")
	for i := 0; i < MaxBookmarks; i++ {
		if _, err := s.CreateBookmark(ctx, u.ID, "b"+strings.Repeat("x", i), map[string]string{"view": "table"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateBookmark(ctx, u.ID, "one too many", map[string]string{}); !isValidation(err) {
		t.Fatalf("over the limit: %v", err)
	}
}

func isValidation(err error) bool {
	var ve *ValidationError
	return errors.As(err, &ve)
}

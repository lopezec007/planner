package store

import (
	"errors"
	"strings"
	"testing"
)

// What the move to PostgreSQL could have changed, and did not.

// Ids no column could hold are unknown ids, not errors.
func TestHugeIDs(t *testing.T) {
	s := openTest(t)
	p := mustCreate(t, s, TypeProject, Patch{Title: str("p")})
	const huge = int64(1) << 40
	var ve *ValidationError
	if _, err := s.GetItem(ctx, huge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetItem: %v", err)
	}
	if _, err := s.UpdateItem(ctx, huge, Patch{Title: str("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateItem: %v", err)
	}
	if err := s.DeleteItem(ctx, huge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteItem: %v", err)
	}
	if err := s.RestoreItem(ctx, huge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RestoreItem: %v", err)
	}
	if _, err := s.History(ctx, huge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("History: %v", err)
	}
	if err := s.Reorder(ctx, []int64{p.ID, huge}); !errors.As(err, &ve) {
		t.Fatalf("Reorder: %v", err)
	}
	if err := s.AddDependency(ctx, p.ID, huge); !errors.As(err, &ve) {
		t.Fatalf("AddDependency: %v", err)
	}
	if err := s.RemoveDependency(ctx, huge, p.ID); err != nil {
		t.Fatalf("RemoveDependency: %v", err)
	}
	if _, err := s.CreateItem(ctx, NewItem{Type: TypeTask, Patch: Patch{Title: str("t"), ParentID: i64(huge)}}); !errors.As(err, &ve) {
		t.Fatalf("parent: %v", err)
	}
	if _, err := s.UpdateItem(ctx, p.ID, Patch{OwnerID: i64(huge)}); !errors.As(err, &ve) || ve.Msg != "owner 1099511627776 does not exist" {
		t.Fatalf("owner: %v", err)
	}
	if _, err := s.UpdateItem(ctx, p.ID, Patch{AssigneeID: i64(huge)}); !errors.As(err, &ve) {
		t.Fatalf("assignee: %v", err)
	}
	if _, err := s.ListAttachments(ctx, huge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ListAttachments: %v", err)
	}
	if _, err := s.AddAttachment(ctx, huge, "x.txt", "", []byte("x")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AddAttachment: %v", err)
	}
	if _, _, err := s.GetAttachment(ctx, huge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAttachment: %v", err)
	}
	if err := s.DeleteAttachment(ctx, huge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteAttachment: %v", err)
	}
	if err := s.RestoreAttachment(ctx, huge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RestoreAttachment: %v", err)
	}
	if _, err := s.UserPrefs(ctx, huge); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UserPrefs: %v", err)
	}
	if _, err := s.SetUserScratch(ctx, huge, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetUserScratch: %v", err)
	}
	// An effort option of any size can be set on a task.
	o := mustCreate(t, s, TypeOngoing, Patch{Title: str("o")})
	if _, err := s.UpdateSettings(ctx, map[string]string{"effort_options": "[15,1099511627776]"}); err != nil {
		t.Fatal(err)
	}
	if tk, err := s.CreateItem(ctx, NewItem{Type: TypeTask, Patch: Patch{Title: str("t"), ParentID: i64(o.ID), Effort: in(1 << 40)}}); err != nil || *tk.Effort != 1<<40 {
		t.Fatalf("a huge effort option: %+v %v", tk, err)
	}
}

// Text, dates and stamps come back as they went in.
func TestValuesRoundTrip(t *testing.T) {
	s := openTest(t)
	desc := "Line one\n\n- **bold** `code`\n\ttab, 'quotes', \"double\", back\\slash, émoji 🎉, %s, $1, ;--"
	title := strings.Repeat("é", 254) + "x" // 255 characters, the limit (the column's, which counts characters)
	p := mustCreate(t, s, TypeProject, Patch{Title: str("  " + title + "  "), Description: str(desc),
		StartDate: str("2024-02-29"), StartFirm: b(true), EndDate: str("9999-12-31"), Color: str("#AbCdEf")})
	if p.Title != title || p.Description != desc || *p.StartDate != "2024-02-29" || !p.StartFirm || *p.EndDate != "9999-12-31" || p.EndFirm || p.Color != "#AbCdEf" {
		t.Fatalf("round trip: %+v", p)
	}
	if p.CreatedAt != p.UpdatedAt || len(p.CreatedAt) != len("2026-12-01T18:30:00Z") || !strings.HasSuffix(p.CreatedAt, "Z") || p.CreatedAt[10] != 'T' {
		t.Fatalf("stamps: %q %q", p.CreatedAt, p.UpdatedAt)
	}
	var ve *ValidationError
	for _, bad := range []string{"0000-01-01", "2026-02-30", "2026-1-1", "10000-01-01", ""} {
		if _, err := s.UpdateItem(ctx, p.ID, Patch{StartDate: str(bad)}); !errors.As(err, &ve) || ve.Msg != "start_date must be YYYY-MM-DD" {
			t.Errorf("start_date %q: %v", bad, err)
		}
	}
	if _, err := s.UpdateItem(ctx, p.ID, Patch{Title: str(title + "x")}); !errors.As(err, &ve) {
		t.Fatalf("a title of 256 characters: %v", err)
	}
	// PostgreSQL cannot store a NUL in text: refused as invalid, wherever it comes in.
	if _, err := s.UpdateItem(ctx, p.ID, Patch{Title: str("a\x00b")}); !errors.As(err, &ve) {
		t.Fatalf("NUL in a title: %v", err)
	}
	if _, err := s.UpdateItem(ctx, p.ID, Patch{Description: str("a\x00b")}); !errors.As(err, &ve) {
		t.Fatalf("NUL in a description: %v", err)
	}
	if _, err := s.AddAttachment(ctx, p.ID, "a\x00b.txt", "", []byte("x")); !errors.As(err, &ve) {
		t.Fatalf("NUL in a file name: %v", err)
	}
	// A content type that is none is stored as the default; the bytes are
	// whatever they are.
	bin := []byte{0, 1, 2, 0xff, 0xfe, 0, '\'', '\\'}
	a, err := s.AddAttachment(ctx, p.ID, "bin", strings.Repeat("x", 300), bin)
	if err != nil || a.ContentType != "application/octet-stream" {
		t.Fatalf("overlong content type: %+v %v", a, err)
	}
	if _, data, err := s.GetAttachment(ctx, a.ID); err != nil || string(data) != string(bin) {
		t.Fatalf("bytes: %v %v", data, err)
	}
	// The other pair of clear flags.
	p, err = s.UpdateItem(ctx, p.ID, Patch{ClearStart: true, EndFirm: b(true)})
	if err != nil || p.StartDate != nil || p.StartFirm || !p.EndFirm || *p.EndDate != "9999-12-31" {
		t.Fatalf("clear start: %+v %v", p, err)
	}
}

// The vocabularies the migrations seed are the ones the application knows.
func TestSeededVocabularies(t *testing.T) {
	s := openTest(t)
	rows, err := s.Pool.Query(ctx, `SELECT Name, Key_Prefix::text, Next_Num FROM Item_Types ORDER BY ID`)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		var name, prefix string
		var next int
		if err := rows.Scan(&name, &prefix, &next); err != nil {
			t.Fatal(err)
		}
		if keyPrefix[name] != prefix || next != 1 {
			t.Errorf("item type %q: prefix %q, next %d", name, prefix, next)
		}
		n++
	}
	if n != len(keyPrefix) {
		t.Fatalf("%d item types, the application knows %d", n, len(keyPrefix))
	}
	rows, err = s.Pool.Query(ctx, `SELECT Name, Is_Closed FROM Statuses ORDER BY ID`)
	if err != nil {
		t.Fatal(err)
	}
	n = 0
	for rows.Next() {
		var name string
		var closed bool
		if err := rows.Scan(&name, &closed); err != nil {
			t.Fatal(err)
		}
		if !validStatuses[name] || IsClosed(name) != closed {
			t.Errorf("status %q: closed %v", name, closed)
		}
		n++
	}
	if n != len(validStatuses) {
		t.Fatalf("%d statuses, the application knows %d", n, len(validStatuses))
	}
}

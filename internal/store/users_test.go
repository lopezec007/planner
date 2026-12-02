package store

import (
	"errors"
	"strings"
	"testing"
)

// The users are the portal's; Planner adds a chip label and a hotkey.
func TestUsers(t *testing.T) {
	s := openTest(t)
	u1 := addUser(t, s, "Evan")
	u2 := addUser(t, s, "Sam")
	// Without a colour in the portal a user has one from the palette, by id.
	if u1.Color != PaletteColor(u1.ID) || u2.Color != PaletteColor(u2.ID) || u1.Color == u2.Color || !validColor(u1.Color) {
		t.Fatalf("palette colours: %q %q", u1.Color, u2.Color)
	}
	for id := int64(-3); id < 40; id++ {
		if !validColor(PaletteColor(id)) {
			t.Fatalf("PaletteColor(%d) = %q", id, PaletteColor(id))
		}
	}
	// The portal's colour is the user's colour.
	exec(t, s, `UPDATE Users SET Color = '#112233' WHERE ID = $1`, u1.ID)
	if u1, _ = s.GetUser(ctx, u1.ID); u1.Color != "#112233" {
		t.Fatalf("the portal's colour: %q", u1.Color)
	}
	// Chip labels: derived from the name by default, 1-3 characters when set.
	if u1.Short != "Eva" || u2.Short != "Sam" || u1.Hotkey != "" || u1.CreatedAt != "" || u1.IsVirtual {
		t.Fatalf("defaults: %+v %+v", u1, u2)
	}
	rl := addUser(t, s, "Robin Lee")
	if rl.Short != "RL" {
		t.Fatalf("initials: %+v", rl)
	}
	ed := addUser(t, s, "Émilie Dupont-Smith")
	if ed, err := s.UpdateUserProfile(ctx, ed.ID, str(" éd "), nil); err != nil || ed.Short != "éd" || ed.CreatedAt == "" {
		t.Fatalf("given short: %+v %v", ed, err)
	}
	var ve *ValidationError
	for _, bad := range []string{"", "   ", "ABCD", "FOUR"} {
		if _, err := s.UpdateUserProfile(ctx, u1.ID, str(bad), nil); !errors.As(err, &ve) {
			t.Errorf("short %q: expected validation error, got %v", bad, err)
		}
	}
	u1, err := s.UpdateUserProfile(ctx, u1.ID, str("EV"), nil)
	if err != nil || u1.Short != "EV" {
		t.Fatalf("short update: %+v %v", u1, err)
	}
	// A rename (in the portal) keeps a label that was set, and one that was
	// not follows the name.
	exec(t, s, `UPDATE Users SET Name = 'Evan Lopez' WHERE ID = $1`, u1.ID)
	exec(t, s, `UPDATE Users SET Name = 'Samantha Q Public Esq' WHERE ID = $1`, u2.ID)
	if u1, _ = s.GetUser(ctx, u1.ID); u1.Short != "EV" || u1.Name != "Evan Lopez" {
		t.Fatalf("renaming must keep the chip label: %+v", u1)
	}
	if u2, _ = s.GetUser(ctx, u2.ID); u2.Short != "SQP" {
		t.Fatalf("a default label follows the name: %+v", u2)
	}
	// Nothing to change changes nothing, and makes no row.
	if u, err := s.UpdateUserProfile(ctx, u2.ID, nil, nil); err != nil || u.CreatedAt != "" {
		t.Fatalf("empty update: %+v %v", u, err)
	}
	// Unknown users, also ones no smallint could hold.
	for _, id := range []int64{999, 1 << 40, -1} {
		if _, err := s.GetUser(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("GetUser(%d): %v", id, err)
		}
		if _, err := s.UpdateUserProfile(ctx, id, str("X"), nil); !errors.Is(err, ErrNotFound) {
			t.Fatalf("UpdateUserProfile(%d): %v", id, err)
		}
	}
	// Every user of the portal is listed, virtual ones too, by name whatever
	// the case.
	exec(t, s, `INSERT INTO Users (Name, Is_Virtual) VALUES ('joint', true)`)
	us, err := s.ListUsers(ctx)
	if err != nil || len(us) != 5 {
		t.Fatalf("list: %+v %v", us, err)
	}
	var names []string
	for _, u := range us {
		names = append(names, u.Name)
		if u.IsVirtual != (u.Name == "joint") || u.Color == "" || u.Short == "" {
			t.Fatalf("listed user: %+v", u)
		}
	}
	if got := strings.Join(names, ","); got != "Émilie Dupont-Smith,Evan Lopez,joint,Robin Lee,Samantha Q Public Esq" &&
		got != "Evan Lopez,joint,Robin Lee,Samantha Q Public Esq,Émilie Dupont-Smith" { // where É sorts is the database's collation
		t.Fatalf("order: %s", got)
	}
}

// A user who owns or is assigned live work cannot be deleted in the portal;
// deleted work does not stand in the way, and everything that is only the
// user's own goes with them.
func TestDeletingUsers(t *testing.T) {
	s := openTest(t)
	u := addUser(t, s, "Evan")
	v := addUser(t, s, "Sam")
	if _, err := s.UpdateUserProfile(ctx, u.ID, str("E"), str("e")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateUserPrefs(ctx, u.ID, map[string]string{"view": "matrix"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetUserScratch(ctx, u.ID, "mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateBookmark(ctx, u.ID, "Mine", map[string]string{"view": "matrix"}); err != nil {
		t.Fatal(err)
	}
	p := mustCreate(t, s, TypeProject, Patch{Title: str("p"), OwnerID: i64(u.ID)})
	tk := mustCreate(t, s, TypeTask, Patch{Title: str("t"), ParentID: i64(p.ID), OwnerID: i64(v.ID), AssigneeID: i64(u.ID)})

	if _, err := s.Pool.Exec(ctx, `DELETE FROM Users WHERE ID = $1`, u.ID); !violates(err, "fk_items_owner_id") && !violates(err, "fk_items_assignee_id") {
		t.Fatalf("a user with live work must not be deletable: %v", err)
	}
	// Deleting the project (and with it the task) frees the user; restoring
	// brings owner and assignee back as long as they exist.
	if err := s.DeleteItem(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreItem(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetItem(ctx, tk.ID); got == nil || got.OwnerID == nil || *got.OwnerID != v.ID || got.AssigneeID == nil || *got.AssigneeID != u.ID {
		t.Fatalf("restored task: %+v", got)
	}
	if got, _ := s.GetItem(ctx, p.ID); got.OwnerID == nil || *got.OwnerID != u.ID {
		t.Fatalf("restored project: %+v", got)
	}
	if err := s.DeleteItem(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	exec(t, s, `DELETE FROM Users WHERE ID = $1`, u.ID)
	for _, table := range []string{"User_Profiles", "User_Prefs", "Scratch_Pads", "User_Bookmarks"} {
		if n := count(t, s, `SELECT COUNT(*) FROM `+table+` WHERE User_ID = $1`, u.ID); n != 0 {
			t.Fatalf("%s: %d row(s) left behind", table, n)
		}
	}
	// The work comes back without the user who is gone, and with the one
	// who is not.
	if err := s.RestoreItem(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetItem(ctx, p.ID); err != nil || got.OwnerID != nil {
		t.Fatalf("project of a deleted owner: %+v %v", got, err)
	}
	if got, err := s.GetItem(ctx, tk.ID); err != nil || got.AssigneeID != nil || got.OwnerID == nil || *got.OwnerID != v.ID {
		t.Fatalf("task of a deleted assignee: %+v %v", got, err)
	}
	// A user who is gone cannot be given work, prefs or a pad.
	if _, err := s.UpdateItem(ctx, p.ID, Patch{OwnerID: i64(u.ID)}); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("owner who is gone: %v", err)
	}
	if _, err := s.UserPrefs(ctx, u.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("prefs of a deleted user: %v", err)
	}
}

// Hotkeys: one letter per user, stored lower-case, never shared.
func TestUserHotkeys(t *testing.T) {
	s := openTest(t)
	evan := addUser(t, s, "Evan")
	sam := addUser(t, s, "Sam")
	if evan.Hotkey != "" {
		t.Fatalf("a new user has no hotkey, got %q", evan.Hotkey)
	}
	evan, err := s.UpdateUserProfile(ctx, evan.ID, nil, str(" E "))
	if err != nil || evan.Hotkey != "e" || evan.Short != "Eva" {
		t.Fatalf("hotkey update: %+v %v", evan, err)
	}
	// The same letter again for the same user is fine; another user is refused, whatever the case.
	if _, err := s.UpdateUserProfile(ctx, evan.ID, nil, str("e")); err != nil {
		t.Fatalf("re-setting a user's own hotkey: %v", err)
	}
	var ve *ValidationError
	for _, taken := range []string{"e", "E"} {
		_, err := s.UpdateUserProfile(ctx, sam.ID, nil, str(taken))
		if !errors.As(err, &ve) || ve.Msg != "E is already the key of Evan" {
			t.Fatalf("hotkey %q taken by Evan: got %v", taken, err)
		}
	}
	for _, bad := range []string{"ab", "1", "-", "é!"} {
		if _, err := s.UpdateUserProfile(ctx, sam.ID, nil, str(bad)); !errors.As(err, &ve) {
			t.Errorf("hotkey %q: expected validation error, got %v", bad, err)
		}
	}
	if sam, err = s.UpdateUserProfile(ctx, sam.ID, nil, str("É")); err != nil || sam.Hotkey != "é" {
		t.Fatalf("a non-ASCII letter: %+v %v", sam, err)
	}
	// Other updates leave it alone; "" removes it and frees the letter.
	exec(t, s, `UPDATE Users SET Name = 'Evan L' WHERE ID = $1`, evan.ID)
	if evan, _ = s.UpdateUserProfile(ctx, evan.ID, str("EL"), nil); evan.Hotkey != "e" || evan.Short != "EL" {
		t.Fatalf("renaming and relabelling must keep the hotkey, got %+v", evan)
	}
	if evan, err = s.UpdateUserProfile(ctx, evan.ID, nil, str("")); err != nil || evan.Hotkey != "" || evan.Short != "EL" {
		t.Fatalf("clearing: %+v %v", evan, err)
	}
	if sam, err = s.UpdateUserProfile(ctx, sam.ID, nil, str("e")); err != nil || sam.Hotkey != "e" {
		t.Fatalf("a freed letter can be taken: %+v %v", sam, err)
	}
	us, _ := s.ListUsers(ctx)
	if len(us) != 2 || us[0].Hotkey != "" || us[1].Hotkey != "e" {
		t.Fatalf("listed hotkeys: %+v", us)
	}
	// The constraint keeps a letter to one user whatever the application does.
	if _, err := s.Pool.Exec(ctx, `UPDATE User_Profiles SET Hotkey = 'e' WHERE User_ID = $1`, evan.ID); !violates(err, "un_user_profiles_hotkey") {
		t.Fatalf("the constraint should keep a letter to one user: %v", err)
	}
}

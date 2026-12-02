package store

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
)

// together runs n copies of fn at once (as nearly as goroutines allow) and
// returns each one's error.
func together(n int, fn func(i int) error) []error {
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = fn(i)
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

// distinctOrders fails unless the live items with this parent (nil: the top
// level) all have different positions.
func distinctOrders(t *testing.T, s *Store, parent *int64) []Item {
	t.Helper()
	items, err := s.ListItems(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var group []Item
	seen := map[int64]string{}
	for _, it := range items {
		if (it.ParentID == nil) != (parent == nil) || (parent != nil && *it.ParentID != *parent) {
			continue
		}
		if other, dup := seen[it.SortOrder]; dup {
			t.Fatalf("%s and %s share position %d", other, it.Key, it.SortOrder)
		}
		seen[it.SortOrder] = it.Key
		group = append(group, it)
	}
	return group
}

// Items created at once get keys with no number twice and none left out, and
// each its own place at the end of its siblings.
func TestConcurrentCreates(t *testing.T) {
	s := openTest(t)
	p := mustCreate(t, s, TypeProject, Patch{Title: str("p")})
	const workers, each = 8, 6
	errs := together(workers, func(w int) error {
		for i := 0; i < each; i++ {
			typ, patch := TypeTask, Patch{Title: str(fmt.Sprintf("t %d.%d", w, i)), ParentID: i64(p.ID)}
			if w%2 == 1 {
				typ, patch = TypeProject, Patch{Title: str(fmt.Sprintf("p %d.%d", w, i))}
			}
			// Every third one is refused after it was validated against the
			// database: its number must go to someone else.
			if i%3 == 2 {
				patch.OwnerID = i64(999)
			}
			_, err := s.CreateItem(ctx, NewItem{Type: typ, Patch: patch})
			var ve *ValidationError
			if i%3 == 2 {
				if !errors.As(err, &ve) {
					return fmt.Errorf("expected a validation error, got %v", err)
				}
			} else if err != nil {
				return err
			}
		}
		return nil
	})
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	tasks := distinctOrders(t, s, &p.ID)
	top := distinctOrders(t, s, nil)
	want := workers / 2 * (each - each/3)
	if len(tasks) != want || len(top) != want+1 {
		t.Fatalf("expected %d tasks and %d projects, got %d and %d", want, want+1, len(tasks), len(top))
	}
	for name, group := range map[string][]Item{"T": tasks, "P": top} {
		var nums []int
		for _, it := range group {
			if it.Key != fmt.Sprintf("%s-%d", name, it.Num) {
				t.Fatalf("key %q does not match number %d", it.Key, it.Num)
			}
			nums = append(nums, int(it.Num))
		}
		sort.Ints(nums)
		for i, n := range nums {
			if n != i+1 {
				t.Fatalf("%s numbers are not 1..%d without gaps: %v", name, len(nums), nums)
			}
		}
		var orders []int
		for _, it := range group {
			orders = append(orders, int(it.SortOrder))
		}
		sort.Ints(orders)
		for i, o := range orders {
			if o != i {
				t.Fatalf("%s positions are not 0..%d: %v", name, len(orders)-1, orders)
			}
		}
	}
}

// Dependencies added at once never close a cycle: of A->B and B->A exactly
// one is accepted, and of the three edges of a triangle at most two.
func TestConcurrentDependencies(t *testing.T) {
	s := openTest(t)
	var ve *ValidationError
	for round := 0; round < 15; round++ {
		a := mustCreate(t, s, TypeProject, Patch{Title: str("a")})
		b := mustCreate(t, s, TypeProject, Patch{Title: str("b")})
		c := mustCreate(t, s, TypeProject, Patch{Title: str("c")})
		pair := [][2]int64{{a.ID, b.ID}, {b.ID, a.ID}}
		errs := together(2, func(i int) error { return s.AddDependency(ctx, pair[i][0], pair[i][1]) })
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("round %d: of two opposite dependencies exactly one must be accepted: %v / %v", round, errs[0], errs[1])
		}
		for _, err := range errs {
			if err != nil && !errors.As(err, &ve) {
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if err := s.RemoveDependency(ctx, a.ID, b.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.RemoveDependency(ctx, b.ID, a.ID); err != nil {
			t.Fatal(err)
		}
		ring := [][2]int64{{a.ID, b.ID}, {b.ID, c.ID}, {c.ID, a.ID}}
		errs = together(3, func(i int) error { return s.AddDependency(ctx, ring[i][0], ring[i][1]) })
		refused := 0
		for _, err := range errs {
			if err != nil {
				if !errors.As(err, &ve) {
					t.Fatalf("round %d: %v", round, err)
				}
				refused++
			}
		}
		if refused != 1 {
			t.Fatalf("round %d: a triangle must lose exactly one edge, lost %d", round, refused)
		}
	}
	// The same dependency added many times at once is one row.
	a := mustCreate(t, s, TypeProject, Patch{Title: str("a")})
	b := mustCreate(t, s, TypeProject, Patch{Title: str("b")})
	for _, err := range together(6, func(int) error { return s.AddDependency(ctx, a.ID, b.ID) }) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, s, `SELECT COUNT(*) FROM Dependencies WHERE Blocker_ID = $1 AND Blocked_ID = $2`, a.ID, b.ID); n != 1 {
		t.Fatalf("expected one row, got %d", n)
	}
}

// Reordering, creating, moving and deleting at once leave every sibling its
// own position, and no live task under a deleted parent.
func TestConcurrentOrderAndTree(t *testing.T) {
	s := openTest(t)
	p1 := mustCreate(t, s, TypeProject, Patch{Title: str("p1")})
	p2 := mustCreate(t, s, TypeProject, Patch{Title: str("p2")})
	doomed := mustCreate(t, s, TypeProject, Patch{Title: str("doomed")})
	var ids []int64
	for i := 0; i < 6; i++ {
		ids = append(ids, mustCreate(t, s, TypeTask, Patch{Title: str(fmt.Sprintf("t%d", i)), ParentID: i64(p1.ID)}).ID)
	}
	errs := together(10, func(w int) error {
		var ve *ValidationError
		for i := 0; i < 5; i++ {
			var err error
			switch w % 5 {
			case 0: // reverse the first tasks
				err = s.Reorder(ctx, []int64{ids[2], ids[1], ids[0]})
			case 1: // rotate the others
				err = s.Reorder(ctx, []int64{ids[4], ids[5], ids[3]})
			case 2:
				_, err = s.CreateItem(ctx, NewItem{Type: TypeTask, Patch: Patch{Title: str("new"), ParentID: i64(p1.ID)}})
			case 3: // move a task back and forth
				to := p2.ID
				if i%2 == 1 {
					to = p1.ID
				}
				_, err = s.UpdateItem(ctx, ids[5], Patch{ParentID: i64(to)})
			case 4: // under a parent that goes away meanwhile
				if i == 2 && w == 4 {
					err = s.DeleteItem(ctx, doomed.ID)
				} else {
					_, err = s.CreateItem(ctx, NewItem{Type: TypeTask, Patch: Patch{Title: str("orphan?"), ParentID: i64(doomed.ID)}})
				}
			}
			// Losing a race is a refusal, never a broken tree: the moved task
			// is not among its old siblings, the parent is gone.
			if err != nil && !errors.As(err, &ve) {
				return fmt.Errorf("worker %d: %w", w, err)
			}
		}
		return nil
	})
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	distinctOrders(t, s, nil)
	distinctOrders(t, s, &p1.ID)
	distinctOrders(t, s, &p2.ID)
	if n := count(t, s, `SELECT COUNT(*) FROM Items c JOIN Items p ON p.ID = c.Parent_ID
		WHERE c.Deleted_UTC IS NULL AND p.Deleted_UTC IS NOT NULL`); n != 0 {
		t.Fatalf("%d live task(s) under a deleted parent", n)
	}
	if _, err := s.GetItem(ctx, doomed.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("doomed: %v", err)
	}
	// Restoring the parent brings back exactly the tasks that went with it.
	gone := count(t, s, `SELECT COUNT(*) FROM Items WHERE Parent_ID = $1 AND Is_Deleted_With_Parent`, doomed.ID)
	if err := s.RestoreItem(ctx, doomed.ID); err != nil {
		t.Fatal(err)
	}
	if back := len(distinctOrders(t, s, &doomed.ID)); back != gone {
		t.Fatalf("%d task(s) went with the parent, %d came back", gone, back)
	}
}

// A hotkey claimed by several users at once goes to one of them.
func TestConcurrentHotkeys(t *testing.T) {
	s := openTest(t)
	var users []*User
	for i := 0; i < 6; i++ {
		users = append(users, addUser(t, s, fmt.Sprintf("User %d", i)))
	}
	for round := 0; round < 5; round++ {
		errs := together(len(users), func(i int) error {
			_, err := s.UpdateUserProfile(ctx, users[i].ID, nil, str("k"))
			return err
		})
		winners := 0
		var ve *ValidationError
		for _, err := range errs {
			switch {
			case err == nil:
				winners++
			case !errors.As(err, &ve):
				t.Fatal(err)
			}
		}
		if winners != 1 || count(t, s, `SELECT COUNT(*) FROM User_Profiles WHERE Hotkey = 'k'`) != 1 {
			t.Fatalf("round %d: %d winner(s): %v", round, winners, errs)
		}
		exec(t, s, `UPDATE User_Profiles SET Hotkey = NULL`)
	}
}

// An effort option cannot be removed while a task takes it: whichever comes
// second is refused, and no open task is left with an option that is gone.
func TestConcurrentEffortOptions(t *testing.T) {
	s := openTest(t)
	o := mustCreate(t, s, TypeOngoing, Patch{Title: str("o")})
	var ve *ValidationError
	for round := 0; round < 15; round++ {
		if _, err := s.UpdateSettings(ctx, map[string]string{"effort_options": "[15,60]"}); err != nil {
			t.Fatal(err)
		}
		tk := mustCreate(t, s, TypeTask, Patch{Title: str("t"), ParentID: i64(o.ID)})
		errs := together(2, func(i int) error {
			if i == 0 {
				_, err := s.UpdateItem(ctx, tk.ID, Patch{Effort: in(60)})
				return err
			}
			_, err := s.UpdateSettings(ctx, map[string]string{"effort_options": "[15]"})
			return err
		})
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("round %d: exactly one of taking and removing the option must win: %v / %v", round, errs[0], errs[1])
		}
		for _, err := range errs {
			if err != nil && !errors.As(err, &ve) {
				t.Fatal(err)
			}
		}
		st, _ := s.Settings(ctx)
		got, _ := s.GetItem(ctx, tk.ID)
		if st["effort_options"] == "[15]" && got.Effort != nil {
			t.Fatalf("round %d: the task has an effort that is no option", round)
		}
		if _, err := s.UpdateItem(ctx, tk.ID, Patch{Status: str(StatusDone)}); err != nil {
			t.Fatal(err)
		}
	}
}

// What belongs to one user is written from several windows at once without
// an error or a deadlock, whatever order the keys come in.
func TestConcurrentUserWrites(t *testing.T) {
	s := openTest(t)
	u := addUser(t, s, "Evan")
	errs := together(8, func(w int) error {
		for i := 0; i < 10; i++ {
			text := fmt.Sprintf("window %d, save %d", w, i)
			if _, err := s.SetUserScratch(ctx, u.ID, text); err != nil {
				return err
			}
			if _, err := s.SetGlobalScratch(ctx, text); err != nil {
				return err
			}
			vals := map[string]string{"view": "matrix", "narrow": "1", "flat": "0", "sort": "[]", "bar_color": "owner"}
			if w%2 == 1 {
				vals = map[string]string{"bar_color": "combo", "sort": "[]", "flat": "1", "narrow": "0", "view": "table"}
			}
			if _, err := s.UpdateUserPrefs(ctx, u.ID, vals); err != nil {
				return err
			}
			if _, err := s.UpdateUserProfile(ctx, u.ID, str(fmt.Sprintf("E%d", w)), nil); err != nil {
				return err
			}
		}
		return nil
	})
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, s, `SELECT COUNT(*) FROM Scratch_Pads`); n != 2 {
		t.Fatalf("expected one pad each for the user and for everyone, got %d", n)
	}
	// A batch of preferences lands whole: view and bar_color are a pair.
	prefs, _ := s.UserPrefs(ctx, u.ID)
	if (prefs["view"] == "matrix") != (prefs["bar_color"] == "owner") {
		t.Fatalf("preferences of two batches mixed: %v", prefs)
	}
}

// Files added while their item is deleted and restored are either refused
// or there; nothing fails otherwise.
func TestConcurrentAttachments(t *testing.T) {
	s := openTest(t)
	p := mustCreate(t, s, TypeProject, Patch{Title: str("p")})
	errs := together(6, func(w int) error {
		for i := 0; i < 5; i++ {
			var err error
			switch {
			case w == 0 && i%2 == 0:
				err = s.DeleteItem(ctx, p.ID)
			case w == 0:
				err = s.RestoreItem(ctx, p.ID)
			default:
				_, err = s.AddAttachment(ctx, p.ID, fmt.Sprintf("f%d-%d.txt", w, i), "text/plain", []byte("x"))
			}
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		return nil
	})
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

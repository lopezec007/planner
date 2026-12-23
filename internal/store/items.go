package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// ---------------------------------------------------------------- items

// Item is a row of the items table as exposed by the API. Owner and
// Assignee are optional user references.
type Item struct {
	ID          int64   `json:"id"`
	Type        string  `json:"type"`
	Key         string  `json:"key"`
	Num         int64   `json:"num"`
	ParentID    *int64  `json:"parent_id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	OwnerID     *int64  `json:"owner_id"`
	AssigneeID  *int64  `json:"assignee_id"`
	Status      *string `json:"status"`
	StartDate   *string `json:"start_date"`
	StartFirm   bool    `json:"start_firm"`
	EndDate     *string `json:"end_date"`
	EndFirm     bool    `json:"end_firm"`
	Urgency     *int    `json:"urgency"`
	Importance  *int    `json:"importance"`
	// Effort is a task's estimated effort in minutes, one of the
	// effort_options setting's values, or nil when unset.
	Effort  *int `json:"effort"`
	Blocked bool `json:"blocked"`
	// Color is an Ongoing's or Project's own colour ("#rrggbb"), shared by
	// everyone, or "" to use the type colour from Settings. Tasks have none.
	Color     string `json:"color"`
	SortOrder int64  `json:"sort_order"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	// ClosedAt is the timestamp the item most recently entered a closed
	// status (done/cancelled), or nil if its current status is not closed.
	ClosedAt *string `json:"closed_at"`
	// BlockedBy and Blocks list the live items this one depends on / that
	// depend on it (projects and tasks only).
	BlockedBy []int64 `json:"blocked_by"`
	Blocks    []int64 `json:"blocks"`
	// Attachments lists the live files attached to the item (metadata only;
	// the bytes are served separately).
	Attachments []Attachment `json:"attachments"`
}

type StatusChange struct {
	ID        int64  `json:"id"`
	ItemID    int64  `json:"item_id"`
	Status    string `json:"status"`
	ChangedAt string `json:"changed_at"`
}

// Patch holds optional field updates. A nil pointer means "leave unchanged".
// For nullable fields, Clear* flags set the field to NULL.
type Patch struct {
	ParentID      *int64
	Title         *string
	Description   *string
	OwnerID       *int64
	ClearOwner    bool
	AssigneeID    *int64
	ClearAssignee bool
	Status        *string
	StartDate     *string
	ClearStart    bool
	StartFirm     *bool
	EndDate       *string
	ClearEnd      bool
	EndFirm       *bool
	Urgency       *int
	Importance    *int
	Effort        *int
	ClearEffort   bool
	Blocked       *bool
	Color         *string // "" clears it
}

const itemCols = `i.ID, t.Name, i.Key, i.Num, i.Parent_ID, i.Title, i.Description, i.Owner_ID,
	i.Assignee_ID, s.Name, to_char(i.Start_Date, 'YYYY-MM-DD'), i.Is_Start_Firm, to_char(i.End_Date, 'YYYY-MM-DD'), i.Is_End_Firm,
	i.Urgency, i.Importance, i.Effort_Minutes, i.Is_Blocked, COALESCE(i.Color::text, ''), i.Sort_Order, i.Created_UTC, i.Updated_UTC,
	CASE WHEN s.Is_Closed THEN
		(SELECT h.Changed_UTC FROM Status_History h WHERE h.Item_ID = i.ID ORDER BY h.ID DESC LIMIT 1)
	END AS Closed_UTC`

const itemFrom = ` FROM Items i
	JOIN Item_Types t ON t.ID = i.Item_Type_ID
	LEFT JOIN Statuses s ON s.ID = i.Status_ID`

type scanner interface{ Scan(dest ...any) error }

func scanItem(r scanner) (*Item, error) {
	var it Item
	var created, updated time.Time
	var closed *time.Time
	err := r.Scan(&it.ID, &it.Type, &it.Key, &it.Num, &it.ParentID, &it.Title, &it.Description, &it.OwnerID,
		&it.AssigneeID, &it.Status, &it.StartDate, &it.StartFirm, &it.EndDate, &it.EndFirm,
		&it.Urgency, &it.Importance, &it.Effort, &it.Blocked, &it.Color, &it.SortOrder, &created, &updated, &closed)
	if err != nil {
		return nil, err
	}
	it.CreatedAt, it.UpdatedAt, it.ClosedAt = stamp(created), stamp(updated), stampPtr(closed)
	it.BlockedBy = []int64{}
	it.Blocks = []int64{}
	it.Attachments = []Attachment{}
	return &it, nil
}

// fillDeps attaches dependency ids (between live items only) to the items,
// in the order the dependencies were made. A single item's are looked up
// directly; a set is filled from one scan.
func fillDeps(ctx context.Context, q querier, items map[int64]*Item) error {
	sql := `SELECT d.Blocker_ID, d.Blocked_ID FROM Dependencies d
		JOIN Items a ON a.ID = d.Blocker_ID AND a.Deleted_UTC IS NULL
		JOIN Items b ON b.ID = d.Blocked_ID AND b.Deleted_UTC IS NULL`
	var args []any
	if len(items) == 1 {
		for id := range items {
			sql += ` WHERE d.Blocker_ID = $1 OR d.Blocked_ID = $1`
			args = append(args, id)
		}
	}
	rows, err := q.Query(ctx, sql+` ORDER BY d.ID`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			return err
		}
		if it, ok := items[a]; ok {
			it.Blocks = append(it.Blocks, b)
		}
		if it, ok := items[b]; ok {
			it.BlockedBy = append(it.BlockedBy, a)
		}
	}
	return rows.Err()
}

// ListItems returns all non-deleted items ordered by (parent, sort_order, id).
func (s *Store) ListItems(ctx context.Context) ([]Item, error) {
	out := []Item{}
	err := s.read(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+itemCols+itemFrom+` WHERE i.Deleted_UTC IS NULL
			ORDER BY (i.Parent_ID IS NOT NULL), i.Parent_ID, i.Sort_Order, i.ID`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			it, err := scanItem(rows)
			if err != nil {
				return err
			}
			out = append(out, *it)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		byID := make(map[int64]*Item, len(out))
		for i := range out {
			byID[out[i].ID] = &out[i]
		}
		if len(byID) == 0 {
			return nil
		}
		if err := fillDeps(ctx, tx, byID); err != nil {
			return err
		}
		return fillAttachments(ctx, tx, byID)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetItem returns a live item; ErrNotFound for a deleted or unknown one.
func (s *Store) GetItem(ctx context.Context, id int64) (*Item, error) {
	var it *Item
	err := s.read(ctx, func(tx pgx.Tx) error {
		var err error
		it, err = getItem(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return it, nil
}

func getItem(ctx context.Context, q querier, id int64) (*Item, error) {
	it, err := scanItem(q.QueryRow(ctx, `SELECT `+itemCols+itemFrom+` WHERE i.ID = $1::bigint AND i.Deleted_UTC IS NULL`, id))
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	byID := map[int64]*Item{it.ID: it}
	if err := fillDeps(ctx, q, byID); err != nil {
		return nil, err
	}
	return it, fillAttachments(ctx, q, byID)
}

// liveItemType is the type of a live item, or "" when there is none with
// this id.
func liveItemType(ctx context.Context, q querier, id int64) (string, error) {
	var typ string
	err := q.QueryRow(ctx, `SELECT t.Name FROM Items i JOIN Item_Types t ON t.ID = i.Item_Type_ID
		WHERE i.ID = $1::bigint AND i.Deleted_UTC IS NULL`, id).Scan(&typ)
	if isNoRows(err) {
		return "", nil
	}
	return typ, err
}

// ---------------------------------------------------------------- dependencies

// AddDependency records that blocker blocks blocked. Both must be live
// projects or tasks, distinct, and the edge must not create a cycle (which
// includes the two items blocking each other). Adding one that is there
// already changes nothing.
//
// The cycle check reads every dependency and then adds one, so it runs under
// the write lock: of two requests adding A->B and B->A at once, the second
// sees the first's edge and is refused.
func (s *Store) AddDependency(ctx context.Context, blocker, blocked int64) error {
	if blocker == blocked {
		return verr("an item cannot block itself")
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		for _, id := range []int64{blocker, blocked} {
			typ, err := liveItemType(ctx, tx, id)
			if err != nil {
				return err
			}
			if typ == "" {
				return verr("item %d does not exist", id)
			}
			if typ == TypeOngoing {
				return verr("ongoing items cannot take part in dependencies")
			}
		}
		// Cycle check: would blocked (transitively) block blocker?
		rows, err := tx.Query(ctx, `SELECT d.Blocker_ID, d.Blocked_ID FROM Dependencies d
			JOIN Items a ON a.ID = d.Blocker_ID AND a.Deleted_UTC IS NULL
			JOIN Items b ON b.ID = d.Blocked_ID AND b.Deleted_UTC IS NULL`)
		if err != nil {
			return err
		}
		next := map[int64][]int64{}
		for rows.Next() {
			var a, b int64
			if err := rows.Scan(&a, &b); err != nil {
				rows.Close()
				return err
			}
			next[a] = append(next[a], b)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		seen := map[int64]bool{blocked: true}
		queue := []int64{blocked}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if cur == blocker {
				return verr("That would create a cycle: the blocked item already blocks the blocker (directly or indirectly)")
			}
			for _, n := range next[cur] {
				if !seen[n] {
					seen[n] = true
					queue = append(queue, n)
				}
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO Dependencies (Blocker_ID, Blocked_ID) VALUES ($1, $2)
			ON CONFLICT (Blocker_ID, Blocked_ID) DO NOTHING`, blocker, blocked)
		return err
	})
}

// RemoveDependency deletes the edge; it is not an error if it does not exist.
func (s *Store) RemoveDependency(ctx context.Context, blocker, blocked int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM Dependencies WHERE Blocker_ID = $1::bigint AND Blocked_ID = $2::bigint`, blocker, blocked)
	return err
}

// ---------------------------------------------------------------- writing items

// NewItem is the input for CreateItem.
type NewItem struct {
	Type  string
	Patch Patch
}

// userErr turns a failed write's violation of one of the foreign keys to
// Users into the validation error the checks in applyPatch give: the user
// was deleted in the portal between the check and the write.
func userErr(err error, it *Item) error {
	switch constraintOf(err) {
	case "fk_items_owner_id":
		if it.OwnerID != nil {
			return verr("owner %d does not exist", *it.OwnerID)
		}
	case "fk_items_assignee_id":
		if it.AssigneeID != nil {
			return verr("assignee %d does not exist", *it.AssigneeID)
		}
	}
	return err
}

// nextSortOrder is the position after the last item with this parent (nil:
// the top level), deleted ones included.
func nextSortOrder(ctx context.Context, tx pgx.Tx, parent *int64) (int64, error) {
	var order int64
	err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(Sort_Order), -1) + 1 FROM Items WHERE Parent_ID IS NOT DISTINCT FROM $1::int`, parent).Scan(&order)
	return order, err
}

// CreateItem creates an item, assigning the next key for its type, placing it
// last among its siblings and recording its initial status in the history.
//
// It runs under the write lock (the position is read and then written; the
// parent must still be live when the task lands under it). The key's number
// comes from Item_Types.Next_Num, taken and advanced by one UPDATE; since
// that is part of the same transaction, a creation that fails gives its
// number back, and numbers have no gaps.
func (s *Store) CreateItem(ctx context.Context, in NewItem) (*Item, error) {
	if _, ok := keyPrefix[in.Type]; !ok {
		return nil, verr("type must be one of ongoing, project, task")
	}
	p := in.Patch
	if p.Title == nil || strings.TrimSpace(*p.Title) == "" {
		return nil, verr("title is required")
	}
	// Defaults by type.
	if in.Type == TypeTask {
		if p.Urgency == nil {
			d := 5
			p.Urgency = &d
		}
		if p.Importance == nil {
			d := 5
			p.Importance = &d
		}
	}
	if in.Type != TypeOngoing && p.Status == nil {
		d := StatusTodo
		p.Status = &d
	}

	var out *Item
	err := s.write(ctx, func(tx pgx.Tx) error {
		// Validate a provisional item using the shared rules.
		base := &Item{Type: in.Type, Title: ""}
		if err := applyPatch(ctx, tx, base, p); err != nil {
			return err
		}

		// Next key.
		var typeID, num int64
		var prefix string
		if err := tx.QueryRow(ctx, `UPDATE Item_Types SET Next_Num = Next_Num + 1 WHERE Name = $1
			RETURNING ID, Next_Num - 1, Key_Prefix`, in.Type).Scan(&typeID, &num, &prefix); err != nil {
			return err
		}
		key := fmt.Sprintf("%s-%d", prefix, num)

		// Append to end of sibling group.
		order, err := nextSortOrder(ctx, tx, base.ParentID)
		if err != nil {
			return err
		}

		var id int64
		err = tx.QueryRow(ctx, `INSERT INTO Items (Item_Type_ID, Num, Key, Parent_ID, Title, Description, Owner_ID, Assignee_ID,
			Status_ID, Start_Date, Is_Start_Firm, End_Date, Is_End_Firm, Urgency, Importance, Effort_Minutes, Is_Blocked, Color,
			Sort_Order)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8, (SELECT ID FROM Statuses WHERE Name = $9), $10,$11,$12,$13,$14,$15,$16,$17, NULLIF($18, ''), $19)
			RETURNING ID`,
			typeID, num, key, base.ParentID, base.Title, base.Description, base.OwnerID, base.AssigneeID,
			base.Status, dateArg(base.StartDate), base.StartFirm, dateArg(base.EndDate), base.EndFirm,
			base.Urgency, base.Importance, base.Effort, base.Blocked, base.Color, order).Scan(&id)
		if err != nil {
			return userErr(err, base)
		}
		if base.Status != nil {
			if _, err := tx.Exec(ctx, `INSERT INTO Status_History (Item_ID, Status_ID) VALUES ($1, (SELECT ID FROM Statuses WHERE Name = $2))`, id, *base.Status); err != nil {
				return err
			}
		}
		out, err = getItem(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// applyPatch validates p against it (which carries Type and current values)
// and mutates it in place. Must be called within the writing transaction:
// it looks up the parent, the users and the effort options.
func applyPatch(ctx context.Context, tx pgx.Tx, it *Item, p Patch) error {
	isTask := it.Type == TypeTask
	isOngoing := it.Type == TypeOngoing

	if p.Title != nil {
		t := strings.TrimSpace(*p.Title)
		if t == "" {
			return verr("title is required")
		}
		if utf8.RuneCountInString(t) > 255 {
			return verr("title must be at most 255 characters")
		}
		if err := noNUL("title", t); err != nil {
			return err
		}
		it.Title = t
	}
	if p.Description != nil {
		if err := noNUL("description", *p.Description); err != nil {
			return err
		}
		it.Description = *p.Description
	}
	if p.ParentID != nil {
		if !isTask {
			return verr("only tasks may have a parent")
		}
		ptype, err := liveItemType(ctx, tx, *p.ParentID)
		if err != nil {
			return err
		}
		if ptype == "" {
			return verr("parent %d does not exist", *p.ParentID)
		}
		if ptype == TypeTask {
			return verr("a task cannot be the parent of a task")
		}
		it.ParentID = p.ParentID
	}
	if isTask && it.ParentID == nil {
		return verr("a task must have a parent")
	}
	if p.ClearOwner {
		it.OwnerID = nil
	} else if p.OwnerID != nil {
		if err := userExists(ctx, tx, *p.OwnerID); err == ErrNotFound {
			return verr("owner %d does not exist", *p.OwnerID)
		} else if err != nil {
			return err
		}
		it.OwnerID = p.OwnerID
	}
	if p.ClearAssignee {
		it.AssigneeID = nil
	} else if p.AssigneeID != nil {
		if err := userExists(ctx, tx, *p.AssigneeID); err == ErrNotFound {
			return verr("assignee %d does not exist", *p.AssigneeID)
		} else if err != nil {
			return err
		}
		it.AssigneeID = p.AssigneeID
	}
	if p.Status != nil {
		if isOngoing {
			return verr("ongoing items have no status")
		}
		if !validStatuses[*p.Status] {
			return verr("invalid status %q", *p.Status)
		}
		it.Status = p.Status
	}
	if isOngoing {
		if p.StartDate != nil || p.EndDate != nil || p.StartFirm != nil || p.EndFirm != nil {
			return verr("ongoing items have no dates")
		}
	} else {
		if p.ClearStart {
			it.StartDate, it.StartFirm = nil, false
		} else if p.StartDate != nil {
			if !validDate(*p.StartDate) {
				return verr("start_date must be YYYY-MM-DD")
			}
			it.StartDate = p.StartDate
		}
		if p.StartFirm != nil {
			it.StartFirm = *p.StartFirm
		}
		if p.ClearEnd {
			it.EndDate, it.EndFirm = nil, false
		} else if p.EndDate != nil {
			if !validDate(*p.EndDate) {
				return verr("end_date must be YYYY-MM-DD")
			}
			it.EndDate = p.EndDate
		}
		if p.EndFirm != nil {
			it.EndFirm = *p.EndFirm
		}
	}
	if !isTask {
		if p.Urgency != nil || p.Importance != nil || p.Effort != nil || p.ClearEffort || p.Blocked != nil {
			return verr("only tasks have urgency, importance, effort and blocked")
		}
	} else {
		if p.Urgency != nil {
			if *p.Urgency < 0 || *p.Urgency > 10 {
				return verr("urgency must be 0-10")
			}
			it.Urgency = p.Urgency
		}
		if p.Importance != nil {
			if *p.Importance < -1 || *p.Importance > 10 {
				return verr("importance must be -1 to 10")
			}
			it.Importance = p.Importance
		}
		if p.ClearEffort {
			it.Effort = nil
		} else if p.Effort != nil {
			opts, err := effortOptions(ctx, tx)
			if err != nil {
				return err
			}
			if !slices.Contains(opts, *p.Effort) {
				names := make([]string, len(opts))
				for i, o := range opts {
					names[i] = FormatEffort(o)
				}
				return verr("effort must be one of the effort options (%s)", strings.Join(names, ", "))
			}
			it.Effort = p.Effort
		}
		if p.Blocked != nil {
			it.Blocked = *p.Blocked
		}
	}
	if p.Color != nil {
		if isTask {
			return verr("only Ongoing and Project items have a colour")
		}
		if *p.Color != "" && !validColor(*p.Color) {
			return verr("color must be a #rrggbb hex string or empty")
		}
		it.Color = *p.Color
	}
	return nil
}

// UpdateItem applies p to the item. A status change appends to the history.
// Reparenting moves the item to the end of the new sibling group. It runs
// under the write lock, as CreateItem does.
func (s *Store) UpdateItem(ctx context.Context, id int64, p Patch) (*Item, error) {
	var out *Item
	err := s.write(ctx, func(tx pgx.Tx) error {
		cur, err := scanItem(tx.QueryRow(ctx, `SELECT `+itemCols+itemFrom+` WHERE i.ID = $1::bigint AND i.Deleted_UTC IS NULL`, id))
		if isNoRows(err) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		oldStatus := cur.Status
		oldParent := cur.ParentID
		if err := applyPatch(ctx, tx, cur, p); err != nil {
			return err
		}
		order := cur.SortOrder
		if p.ParentID != nil && (oldParent == nil || *oldParent != *p.ParentID) {
			if order, err = nextSortOrder(ctx, tx, p.ParentID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE Items SET Parent_ID=$1, Title=$2, Description=$3, Owner_ID=$4, Assignee_ID=$5,
			Status_ID=(SELECT ID FROM Statuses WHERE Name = $6), Start_Date=$7, Is_Start_Firm=$8, End_Date=$9, Is_End_Firm=$10,
			Urgency=$11, Importance=$12, Effort_Minutes=$13, Is_Blocked=$14, Color=NULLIF($15, ''),
			Sort_Order=$16, Updated_UTC=UTC_Now() WHERE ID = $17`,
			cur.ParentID, cur.Title, cur.Description, cur.OwnerID, cur.AssigneeID,
			cur.Status, dateArg(cur.StartDate), cur.StartFirm, dateArg(cur.EndDate), cur.EndFirm,
			cur.Urgency, cur.Importance, cur.Effort, cur.Blocked, cur.Color, order, id)
		if err != nil {
			return userErr(err, cur)
		}
		if cur.Status != nil && (oldStatus == nil || *oldStatus != *cur.Status) {
			if _, err := tx.Exec(ctx, `INSERT INTO Status_History (Item_ID, Status_ID) VALUES ($1, (SELECT ID FROM Statuses WHERE Name = $2))`, id, *cur.Status); err != nil {
				return err
			}
		}
		out, err = getItem(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// StartDue moves every live Backlog item whose start date has come to To-Do,
// as if someone had changed its status then (the history gets its row), and
// returns the ids of the items it moved.
//
// The day is now's, in now's time zone: the service has to decide when a day
// begins for work nobody is looking at, and it goes by its own clock (the
// machine's time zone). An item is due when its start date is today or
// earlier and it has been in Backlog since before that date began. So one
// put (back) into Backlog on or after its start date stays there, until its
// start date is moved to a later day and that day comes; and the days the
// service was not running are caught up on when it starts.
func (s *Store) StartDue(ctx context.Context, now time.Time) ([]int64, error) {
	var moved []int64
	loc := now.Location()
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC) // a date, as dateArg passes one
	err := s.write(ctx, func(tx pgx.Tx) error {
		moved = nil
		rows, err := tx.Query(ctx, `SELECT i.ID, i.Start_Date,
				(SELECT h.Changed_UTC FROM Status_History h WHERE h.Item_ID = i.ID ORDER BY h.ID DESC LIMIT 1)
			FROM Items i JOIN Statuses s ON s.ID = i.Status_ID
			WHERE s.Name = $1 AND i.Deleted_UTC IS NULL AND i.Start_Date <= $2
			ORDER BY i.ID`, StatusBacklog, today)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var start time.Time
			var since *time.Time // UTC wall time
			if err := rows.Scan(&id, &start, &since); err != nil {
				return err
			}
			// When the start date begins, here.
			begins := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
			if since == nil || utcWall(*since).Before(begins) {
				moved = append(moved, id)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		if len(moved) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE Items SET Status_ID = (SELECT ID FROM Statuses WHERE Name = $1), Updated_UTC = UTC_Now()
			WHERE ID = ANY($2::int[])`, StatusTodo, moved); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO Status_History (Item_ID, Status_ID)
			SELECT x, (SELECT ID FROM Statuses WHERE Name = $1) FROM unnest($2::int[]) AS x ORDER BY x`, StatusTodo, moved)
		return err
	})
	if err != nil {
		return nil, err
	}
	return moved, nil
}

// utcWall reads a *_UTC column's value as the instant it names, whatever
// location the driver gave it.
func utcWall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
}

// deleteSet is what a soft delete does to a row: besides the stamp, the
// owner and assignee are moved aside, so that a deleted item does not keep
// the portal from deleting a user.
const deleteSet = `Deleted_UTC = UTC_Now(), Updated_UTC = UTC_Now(),
	Deleted_Owner_ID = Owner_ID, Deleted_Assignee_ID = Assignee_ID, Owner_ID = NULL, Assignee_ID = NULL`

// DeleteItem soft-deletes an item and, for parents, all of its live children.
func (s *Store) DeleteItem(ctx context.Context, id int64) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE Items SET `+deleteSet+` WHERE ID = $1::bigint AND Deleted_UTC IS NULL`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, `UPDATE Items SET `+deleteSet+`, Is_Deleted_With_Parent = true
			WHERE Parent_ID = $1::bigint AND Deleted_UTC IS NULL`, id)
		return err
	})
}

// RestoreItem undoes a soft delete of an item and of the children that were
// deleted in the same cascade. Restoring a task whose parent is deleted is
// rejected. Restoring a live item is a no-op. An owner or assignee the
// portal has deleted since does not come back: the item is restored
// without.
func (s *Store) RestoreItem(ctx context.Context, id int64) error {
	restore := func(tx pgx.Tx) error {
		var deleted bool
		var parent *int64
		err := tx.QueryRow(ctx, `SELECT Deleted_UTC IS NOT NULL, Parent_ID FROM Items WHERE ID = $1::bigint`, id).Scan(&deleted, &parent)
		if isNoRows(err) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if !deleted {
			return nil
		}
		if parent != nil {
			var parentDeleted bool
			if err := tx.QueryRow(ctx, `SELECT Deleted_UTC IS NOT NULL FROM Items WHERE ID = $1`, *parent).Scan(&parentDeleted); err != nil {
				return err
			}
			if parentDeleted {
				return verr("cannot restore: its parent is deleted")
			}
		}
		_, err = tx.Exec(ctx, `UPDATE Items SET Deleted_UTC = NULL, Is_Deleted_With_Parent = false, Updated_UTC = UTC_Now(),
			Owner_ID    = (SELECT u.ID FROM Users u WHERE u.ID = Items.Deleted_Owner_ID),
			Assignee_ID = (SELECT u.ID FROM Users u WHERE u.ID = Items.Deleted_Assignee_ID),
			Deleted_Owner_ID = NULL, Deleted_Assignee_ID = NULL
			WHERE ID = $1 OR (Parent_ID = $1 AND Deleted_UTC IS NOT NULL AND Is_Deleted_With_Parent)`, id)
		return err
	}
	err := s.write(ctx, restore)
	if c := constraintOf(err); c == "fk_items_owner_id" || c == "fk_items_assignee_id" {
		// A user went in the portal between the statement's look and the
		// foreign key's: the second try no longer finds them.
		err = s.write(ctx, restore)
	}
	return err
}

// Reorder sets the relative order of the given items, which must all be live
// siblings (same parent, or all top-level). Siblings not listed keep their
// positions after the listed ones.
func (s *Store) Reorder(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		var parent *int64
		seen := map[int64]bool{}
		for i, id := range ids {
			if seen[id] {
				return verr("duplicate id %d", id)
			}
			seen[id] = true
			var p *int64
			err := tx.QueryRow(ctx, `SELECT Parent_ID FROM Items WHERE ID = $1::bigint AND Deleted_UTC IS NULL`, id).Scan(&p)
			if isNoRows(err) {
				return verr("item %d does not exist", id)
			} else if err != nil {
				return err
			}
			if i == 0 {
				parent = p
			} else if (parent == nil) != (p == nil) || (parent != nil && *parent != *p) {
				return verr("items must all share the same parent")
			}
		}
		// Collect the full sibling list in current order, then place listed ids
		// first in the requested order followed by the rest.
		rows, err := tx.Query(ctx, `SELECT ID FROM Items WHERE Parent_ID IS NOT DISTINCT FROM $1::int AND Deleted_UTC IS NULL
			ORDER BY Sort_Order, ID`, parent)
		if err != nil {
			return err
		}
		siblings, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		final := slices.Clone(ids)
		for _, id := range siblings {
			if !seen[id] {
				final = append(final, id)
			}
		}
		_, err = tx.Exec(ctx, `UPDATE Items i SET Sort_Order = v.Position - 1
			FROM unnest($1::bigint[]) WITH ORDINALITY AS v (ID, Position) WHERE i.ID = v.ID`, final)
		return err
	})
}

// History returns the status history of an item, oldest first.
func (s *Store) History(ctx context.Context, id int64) ([]StatusChange, error) {
	out := []StatusChange{}
	err := s.read(ctx, func(tx pgx.Tx) error {
		if typ, err := liveItemType(ctx, tx, id); err != nil {
			return err
		} else if typ == "" {
			return ErrNotFound
		}
		rows, err := tx.Query(ctx, `SELECT h.ID, h.Item_ID, s.Name, h.Changed_UTC FROM Status_History h
			JOIN Statuses s ON s.ID = h.Status_ID WHERE h.Item_ID = $1::bigint ORDER BY h.ID`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h StatusChange
			var changed time.Time
			if err := rows.Scan(&h.ID, &h.ItemID, &h.Status, &changed); err != nil {
				return err
			}
			h.ChangedAt = stamp(changed)
			out = append(out, h)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

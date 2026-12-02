package store

import (
	"context"
	"strconv"
	"time"
	"unicode/utf8"
)

// The scratch pad: free-form text panes, one shared by everyone ("global")
// and one per user ("user:<id>"). Each is a single row that the client
// replaces wholesale on every autosave; there is no history. A user's pane
// goes when the portal deletes the user.

// Scratch is the text of one scratch pad. UpdatedAt is "" until the pad has
// been written for the first time.
type Scratch struct {
	Text      string `json:"text"`
	UpdatedAt string `json:"updated_at"`
}

// MaxScratchSize is the largest scratch pad text accepted, in bytes.
const MaxScratchSize = 1 << 20

// GlobalScratchScope names the pane everyone shares in change events.
const GlobalScratchScope = "global"

// UserScratchScope names a user's own pane in change events.
func UserScratchScope(userID int64) string { return "user:" + strconv.FormatInt(userID, 10) }

func checkScratch(text string) error {
	if len(text) > MaxScratchSize {
		return verr("the scratch pad text is larger than the %d MiB limit", MaxScratchSize>>20)
	}
	if !utf8.ValidString(text) {
		return verr("the scratch pad text must be valid UTF-8")
	}
	return noNUL("the scratch pad text", text)
}

// scanScratch reads a pad's row; a pad that was never written is empty.
func scanScratch(r scanner) (*Scratch, error) {
	var sc Scratch
	var updated time.Time
	err := r.Scan(&sc.Text, &updated)
	if isNoRows(err) {
		return &Scratch{}, nil
	}
	if err != nil {
		return nil, err
	}
	sc.UpdatedAt = stamp(updated)
	return &sc, nil
}

// GlobalScratch returns the shared pane.
func (s *Store) GlobalScratch(ctx context.Context) (*Scratch, error) {
	return scanScratch(s.Pool.QueryRow(ctx, `SELECT Content, Updated_UTC FROM Scratch_Pads WHERE User_ID IS NULL`))
}

// SetGlobalScratch replaces the shared pane's text.
func (s *Store) SetGlobalScratch(ctx context.Context, text string) (*Scratch, error) {
	if err := checkScratch(text); err != nil {
		return nil, err
	}
	// The conflict target is the index that allows one shared pad.
	return scanScratch(s.Pool.QueryRow(ctx, `
		INSERT INTO Scratch_Pads (User_ID, Content) VALUES (NULL, $1)
		ON CONFLICT ((User_ID IS NULL)) WHERE User_ID IS NULL
		DO UPDATE SET Content = EXCLUDED.Content, Updated_UTC = UTC_Now()
		RETURNING Content, Updated_UTC`, text))
}

// UserScratch returns a user's own pane; ErrNotFound for an unknown user.
func (s *Store) UserScratch(ctx context.Context, userID int64) (*Scratch, error) {
	if err := userExists(ctx, s.Pool, userID); err != nil {
		return nil, err
	}
	return scanScratch(s.Pool.QueryRow(ctx, `SELECT Content, Updated_UTC FROM Scratch_Pads WHERE User_ID = $1::bigint`, userID))
}

// SetUserScratch replaces a user's own pane; ErrNotFound for an unknown user.
func (s *Store) SetUserScratch(ctx context.Context, userID int64, text string) (*Scratch, error) {
	if err := userExists(ctx, s.Pool, userID); err != nil {
		return nil, err
	}
	if err := checkScratch(text); err != nil {
		return nil, err
	}
	sc, err := scanScratch(s.Pool.QueryRow(ctx, `
		INSERT INTO Scratch_Pads (User_ID, Content) VALUES ($1, $2)
		ON CONFLICT (User_ID)
		DO UPDATE SET Content = EXCLUDED.Content, Updated_UTC = UTC_Now()
		RETURNING Content, Updated_UTC`, userID, text))
	if constraintOf(err) == "fk_scratch_pads_user_id" {
		return nil, ErrNotFound // deleted in the portal just now
	}
	return sc, err
}

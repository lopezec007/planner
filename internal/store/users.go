package store

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ---------------------------------------------------------------- users
//
// The users are the Burrow portal's (its Core schema): they are added,
// renamed, recoloured and deleted there. Planner adds what only it knows
// about one, in User_Profiles: the chip label and the hotkey.

// User is a user as the API lists them.
type User struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Color is the user's colour in the portal, or, when they have none
	// there, one from the palette chosen by their id: never empty.
	Color string `json:"color"`
	// Short is the chip label (1-3 characters) shown in the Owner and
	// Assignee columns; until one is set it is the initials or the start of
	// the name.
	Short string `json:"short"`
	// Hotkey is the letter key (one lower-case letter, or "" for none) that
	// assigns this user as Owner or Assignee from the keyboard in the web
	// UI; no two users share one.
	Hotkey string `json:"hotkey"`
	// CreatedAt is when Planner first kept something about the user (their
	// profile row), or "" when it has not yet.
	CreatedAt string `json:"created_at"`
	// IsVirtual marks an owner that is not a person and cannot log in (a
	// couple's "Joint").
	IsVirtual bool `json:"is_virtual"`
}

// Palette used for auto-assigned user colours; chosen to be distinguishable
// and readable as a background tint in both light and dark themes.
var palette = []string{
	"#4e79a7", "#f28e2b", "#59a14f", "#e15759", "#76b7b2",
	"#edc948", "#b07aa1", "#ff9da7", "#9c755f", "#bab0ac",
}

// PaletteColor is the colour of a user who has none in the portal. It
// depends on the id alone, so the server and every client agree on it.
func PaletteColor(userID int64) string {
	n := int64(len(palette))
	return palette[((userID-1)%n+n)%n]
}

const userCols = `u.ID, u.Name, u.Color, u.Is_Virtual, p.Short, p.Hotkey, p.Created_UTC`
const userFrom = ` FROM Users u LEFT JOIN User_Profiles p ON p.User_ID = u.ID`

func scanUser(r interface{ Scan(dest ...any) error }) (*User, error) {
	var u User
	var color, short, hotkey *string
	var created *time.Time
	if err := r.Scan(&u.ID, &u.Name, &color, &u.IsVirtual, &short, &hotkey, &created); err != nil {
		return nil, err
	}
	if color != nil {
		u.Color = *color
	} else {
		u.Color = PaletteColor(u.ID)
	}
	if short != nil {
		u.Short = *short
	} else {
		u.Short = defaultShort(u.Name)
	}
	if hotkey != nil {
		u.Hotkey = *hotkey
	}
	if created != nil {
		u.CreatedAt = stamp(*created)
	}
	return &u, nil
}

// ListUsers returns every user of the portal, virtual ones included, by name.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+userCols+userFrom+` ORDER BY lower(u.Name), u.ID`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// GetUser returns one user; ErrNotFound when the portal has none with this id.
func (s *Store) GetUser(ctx context.Context, id int64) (*User, error) {
	return getUser(ctx, s.Pool, id)
}

func getUser(ctx context.Context, q querier, id int64) (*User, error) {
	u, err := scanUser(q.QueryRow(ctx, `SELECT `+userCols+userFrom+` WHERE u.ID = $1::bigint`, id))
	if isNoRows(err) {
		return nil, ErrNotFound
	}
	return u, err
}

// userExists is nil when the portal has a user with this id, else ErrNotFound.
func userExists(ctx context.Context, q querier, id int64) error {
	var ok bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM Users WHERE ID = $1::bigint)`, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

func validColor(c string) bool {
	if len(c) != 7 || c[0] != '#' {
		return false
	}
	for _, r := range c[1:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// MaxShort is the length of a user's chip label in characters.
const MaxShort = 3

// defaultShort derives a chip label from a name: the initials of a
// multi-word name (up to MaxShort), else the first MaxShort characters.
func defaultShort(name string) string {
	words := strings.Fields(name)
	if len(words) >= 2 {
		var b strings.Builder
		for i, w := range words {
			if i == MaxShort {
				break
			}
			r, _ := utf8.DecodeRuneInString(w)
			b.WriteString(strings.ToUpper(string(r)))
		}
		return b.String()
	}
	rs := []rune(name)
	if len(rs) > MaxShort {
		rs = rs[:MaxShort]
	}
	return string(rs)
}

func validShort(v string) error {
	n := utf8.RuneCountInString(v)
	if n == 0 || n > MaxShort {
		return verr("short must be 1 to %d characters", MaxShort)
	}
	return nil
}

// normalHotkey returns a hotkey as stored: "" (none) or one lower-case
// letter. Anything else is a ValidationError.
func normalHotkey(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	r, size := utf8.DecodeRuneInString(v)
	if size != len(v) || !unicode.IsLetter(r) {
		return "", verr("hotkey must be a single letter, or empty for none")
	}
	return string(unicode.ToLower(r)), nil
}

// UpdateUserProfile changes a user's chip label and hotkey (nil leaves one
// as it is). A hotkey is stored lower-case; "" removes it, and a letter that
// another user already has is a ValidationError naming that user.
func (s *Store) UpdateUserProfile(ctx context.Context, id int64, short, hotkey *string) (*User, error) {
	if err := userExists(ctx, s.Pool, id); err != nil {
		return nil, err
	}
	var shortArg, hotkeyArg *string
	if short != nil {
		v := strings.TrimSpace(*short)
		if err := validShort(v); err != nil {
			return nil, err
		}
		if err := noNUL("short", v); err != nil {
			return nil, err
		}
		shortArg = &v
	}
	if hotkey != nil {
		v, err := normalHotkey(*hotkey)
		if err != nil {
			return nil, err
		}
		if v != "" {
			if holder, err := s.hotkeyHolder(ctx, v, id); err != nil {
				return nil, err
			} else if holder != "" {
				return nil, verr("%s is already the key of %s", strings.ToUpper(v), holder)
			}
			hotkeyArg = &v
		}
	}
	if short == nil && hotkey == nil {
		return s.GetUser(ctx, id)
	}
	// One statement, so two requests cannot both find a letter free and both
	// take it: the second meets the unique constraint.
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO User_Profiles (User_ID, Short, Hotkey) VALUES ($1, $2, $3)
		ON CONFLICT (User_ID) DO UPDATE
		   SET Short  = CASE WHEN $4 THEN EXCLUDED.Short  ELSE User_Profiles.Short  END,
		       Hotkey = CASE WHEN $5 THEN EXCLUDED.Hotkey ELSE User_Profiles.Hotkey END`,
		id, shortArg, hotkeyArg, short != nil, hotkey != nil)
	switch constraintOf(err) {
	case "un_user_profiles_hotkey":
		holder, herr := s.hotkeyHolder(ctx, *hotkeyArg, id)
		if herr != nil {
			return nil, herr
		}
		if holder == "" {
			holder = "another user"
		}
		return nil, verr("%s is already the key of %s", strings.ToUpper(*hotkeyArg), holder)
	case "fk_user_profiles_user_id":
		return nil, ErrNotFound // deleted in the portal just now
	}
	if err != nil {
		return nil, err
	}
	return s.GetUser(ctx, id)
}

// hotkeyHolder is the name of the user other than `except` whose hotkey is
// key, or "".
func (s *Store) hotkeyHolder(ctx context.Context, key string, except int64) (string, error) {
	var name string
	err := s.Pool.QueryRow(ctx, `
		SELECT u.Name FROM User_Profiles p JOIN Users u ON u.ID = p.User_ID
		 WHERE p.Hotkey = $1 AND p.User_ID <> $2::bigint`, key, except).Scan(&name)
	if isNoRows(err) {
		return "", nil
	}
	return name, err
}

package api

// Who is asking.
//
// Planner does not log anyone in. It runs behind the Burrow portal, which
// authenticates each request (a logged-in browser's session, or an API token
// issued for Planner) and passes on whom it is from; Server.guard, through
// Burrow's app.Guard, refuses a request without that. In development and
// the tests there is no portal, and every request is the dev user's
// (Server.DevUser).
//
//	GET /api/me   {"user": {"id", "name", "color", "is_admin"}}: the logged-in user
//
// Everyone who can log in can do everything: there are no permissions here,
// with one exception. What is only a user's own (their preferences, their
// bookmarked views and their scratch pad, /api/users/{id}/prefs,
// /api/users/{id}/bookmarks and /api/users/{id}/scratch) is theirs alone: a
// session asking for another user's is refused (403).
//
// An API token stands for a program and not a person: the Android app,
// which has no browser session, uses one for the whole API (deploy:
// TOKEN_PATHS="/api/" in the app's registry entry). With a token there is no
// user: GET /api/me answers 401, the phone goes on choosing its account
// from GET /api/users, and it may read and write any user's preferences,
// bookmarks and pad, as every client could before there were logins.
//
// Cross-site requests are the portal's to refuse, and it does, for every
// app behind it.

import (
	"errors"
	"net/http"

	"github.com/lopezec007/burrow/app"
	"github.com/lopezec007/burrow/core"
)

// currentUserID is the id of the logged-in user of the request, or 0 (an
// API token, which is no one).
func currentUserID(r *http.Request) int64 {
	id, _ := app.From(r.Context())
	return id.UserID
}

// ownOnly lets a request for what belongs to user `id` through unless it
// comes from another user's session, which it answers (403) and reports as
// false. A token may ask for anyone's.
func (s *Server) ownOnly(w http.ResponseWriter, r *http.Request, id int64) bool {
	who, _ := app.From(r.Context())
	if who.Auth == app.AuthToken || who.UserID == id {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "that belongs to another user"})
	return false
}

// me is the logged-in user as the title bar needs them. Color is the
// portal's, null when the user has none there (GET /api/users has the colour
// Planner shows them in).
type me struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Color   *string `json:"color"`
	IsAdmin bool    `json:"is_admin"`
}

func (s *Server) getMe(w http.ResponseWriter, r *http.Request) {
	id := currentUserID(r)
	if id == 0 {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not logged in"})
		return
	}
	u, err := core.UserByID(r.Context(), s.St.Pool, id)
	if errors.Is(err, core.ErrNoUser) {
		// Deleted in the portal since the request was let in.
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not logged in"})
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": me{ID: u.ID, Name: u.Name, Color: u.Color, IsAdmin: u.IsAdmin}})
}

package api

import (
	"net/http"
	"strconv"

	"planner/internal/store"
)

// A user's bookmarked views (store.Bookmark), theirs alone like the
// preferences (ownOnly):
//
//	GET    /api/users/{id}/bookmarks          [{id, name, view, pinned, sort_order, created_at, updated_at}], in order
//	POST   /api/users/{id}/bookmarks          {name, view}: added last, not pinned (201)
//	PATCH  /api/users/{id}/bookmarks/{bid}    {name?, view?, pinned?}
//	DELETE /api/users/{id}/bookmarks/{bid}    (204)
//	PUT    /api/users/{id}/bookmarks/order    {ids: [...]}: every bookmark once; returns the list
//
// view is {key: value} with the keys of store.BookmarkKeys and values in
// the preferences' form. Every change is announced as a "bookmarks" event
// scoped "user:<id>", so the user's other pages follow.

// bookmarkPath reads {id} and {bid}, answering the request itself (and
// returning ok false) when they are not ids or the user is another's.
func (s *Server) bookmarkPath(w http.ResponseWriter, r *http.Request, withBID bool) (user, bid int64, ok bool) {
	user, err := pathID(r)
	if err == nil && withBID {
		bid, err = strconv.ParseInt(r.PathValue("bid"), 10, 64)
	}
	if err != nil {
		writeErr(w, store.ErrNotFound)
		return 0, 0, false
	}
	if !s.ownOnly(w, r, user) {
		return 0, 0, false
	}
	return user, bid, true
}

func (s *Server) listBookmarks(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.bookmarkPath(w, r, false)
	if !ok {
		return
	}
	bs, err := s.St.Bookmarks(r.Context(), user)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, bs)
}

func (s *Server) createBookmark(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.bookmarkPath(w, r, false)
	if !ok {
		return
	}
	var in struct {
		Name *string           `json:"name"`
		View map[string]string `json:"view"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if in.Name == nil {
		writeErr(w, &store.ValidationError{Msg: "name is required"})
		return
	}
	b, err := s.St.CreateBookmark(r.Context(), user, *in.Name, in.View)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.publish(r, KindBookmarks, store.BookmarkScope(user))
	writeJSON(w, 201, b)
}

func (s *Server) updateBookmark(w http.ResponseWriter, r *http.Request) {
	user, bid, ok := s.bookmarkPath(w, r, true)
	if !ok {
		return
	}
	var in struct {
		Name   *string                `json:"name"`
		View   Opt[map[string]string] `json:"view"`
		Pinned *bool                  `json:"pinned"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	var view map[string]string
	if in.View.Set {
		if in.View.Val == nil {
			writeErr(w, &store.ValidationError{Msg: "view cannot be null"})
			return
		}
		view = *in.View.Val
		if view == nil {
			view = map[string]string{}
		}
	}
	b, err := s.St.UpdateBookmark(r.Context(), user, bid, in.Name, view, in.Pinned)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.publish(r, KindBookmarks, store.BookmarkScope(user))
	writeJSON(w, 200, b)
}

func (s *Server) deleteBookmark(w http.ResponseWriter, r *http.Request) {
	user, bid, ok := s.bookmarkPath(w, r, true)
	if !ok {
		return
	}
	if err := s.St.DeleteBookmark(r.Context(), user, bid); err != nil {
		writeErr(w, err)
		return
	}
	s.publish(r, KindBookmarks, store.BookmarkScope(user))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) reorderBookmarks(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.bookmarkPath(w, r, false)
	if !ok {
		return
	}
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	bs, err := s.St.ReorderBookmarks(r.Context(), user, in.IDs)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.publish(r, KindBookmarks, store.BookmarkScope(user))
	writeJSON(w, 200, bs)
}

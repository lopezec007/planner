package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/lopezec007/burrow/app"

	"planner/internal/store"
	"planner/internal/testdb"
)

// callAs is callErr with the request made as `who`: a user's id (their
// session), "token" or "nobody".
func callAs(t *testing.T, srv *httptest.Server, who, method, path string, body any) (int, map[string]any, http.Header) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if s, ok := body.(string); ok {
			buf.WriteString(s)
		} else {
			json.NewEncoder(&buf).Encode(body)
		}
	}
	req, _ := http.NewRequest(method, srv.URL+path, &buf)
	req.Header.Set(asHeader, who)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	json.Unmarshal(raw, &out) // a list or an empty body leaves it nil
	return resp.StatusCode, out, resp.Header
}

// Every route needs an identity, except the version; a client cannot give
// itself one.
func TestIdentityRequired(t *testing.T) {
	srv := setup(t)
	evan := addUser(t, srv, "Evan")
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/me"}, {"GET", "/api/users"}, {"GET", "/api/items"}, {"POST", "/api/items"},
		{"GET", "/api/settings"}, {"GET", "/api/scratch"}, {"GET", "/api/events"}, {"PUT", "/api/order"},
		{"GET", "/api/users/" + uid(evan) + "/prefs"}, {"GET", "/api/attachments/1"}, {"GET", "/api/nothing-here"},
	} {
		if c, body, _ := callAs(t, srv, "nobody", route.method, route.path, nil); c != 401 || body["error"] != "not logged in" {
			t.Errorf("%s %s without an identity: %d %v", route.method, route.path, c, body)
		}
	}
	// The stand-in portal drops what the client claims, as the real one does.
	req, _ := http.NewRequest("GET", srv.URL+"/api/items", nil)
	req.Header.Set(asHeader, "nobody")
	req.Header.Set(app.HeaderAuth, app.AuthSession)
	req.Header.Set(app.HeaderUser, uid(evan))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("a forged identity: %d", resp.StatusCode)
	}
	// The version is anyone's: the portal asks for it to see that the app is up.
	c, v, _ := callAs(t, srv, "nobody", "GET", "/api/version", nil)
	if c != 200 || v["version"] != "9.9.9" || v["date"] != "2026-12-01" || v["build"] != "test" || len(v) != 3 {
		t.Fatalf("version: %d %v", c, v)
	}
}

func TestMe(t *testing.T) {
	srv := setup(t)
	evan, sam := addUser(t, srv, "Evan"), addUser(t, srv, "Sam")
	st, _ := pools.Load(srv)
	pool := st.(*store.Store).Pool
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE Users SET Is_Admin = true, Color = '#123456' WHERE ID = $1`, evan["id"]); err != nil {
		t.Fatal(err)
	}
	c, body, _ := callAs(t, srv, uid(evan), "GET", "/api/me", nil)
	u, _ := body["user"].(map[string]any)
	if c != 200 || len(body) != 1 || len(u) != 4 || u["id"] != evan["id"] || u["name"] != "Evan" || u["color"] != "#123456" || u["is_admin"] != true {
		t.Fatalf("me: %d %v", c, body)
	}
	// The colour is the portal's: none there is null here.
	c, body, _ = callAs(t, srv, uid(sam), "GET", "/api/me", nil)
	u, _ = body["user"].(map[string]any)
	if v, ok := u["color"]; c != 200 || !ok || v != nil || u["is_admin"] != false {
		t.Fatalf("me without a colour: %d %v", c, body)
	}
	// A token is no one.
	if c, body, _ := callAs(t, srv, "token", "GET", "/api/me", nil); c != 401 || body["error"] != "not logged in" {
		t.Fatalf("me with a token: %d %v", c, body)
	}
	// Nor is a user deleted since they logged in.
	if _, err := pool.Exec(ctx, `DELETE FROM Users WHERE ID = $1`, sam["id"]); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := callAs(t, srv, uid(sam), "GET", "/api/me", nil); c != 401 {
		t.Fatalf("me of a deleted user: %d", c)
	}
}

// With -dev-user every request is that user's, whatever its headers say.
func TestDevUser(t *testing.T) {
	st := testdb.New(t)
	evan, sam := testdb.AddUser(t, st.Pool, "Evan"), testdb.AddUser(t, st.Pool, "Sam")
	s := New(st)
	s.DevUser = evan
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	for _, hdr := range []map[string]string{nil, {app.HeaderAuth: app.AuthSession, app.HeaderUser: jsonNum(sam)}, {app.HeaderAuth: app.AuthToken, app.HeaderToken: "phone"}} {
		req, _ := http.NewRequest("GET", srv.URL+"/api/me", nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var body struct {
			User struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
			} `json:"user"`
		}
		json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode != 200 || body.User.ID != evan || body.User.Name != "Evan" {
			t.Fatalf("headers %v: %d %+v", hdr, resp.StatusCode, body)
		}
	}
	// The dev user is a user like a logged-in one: their own things only.
	for path, want := range map[string]int{
		"/api/users/" + jsonNum(evan) + "/prefs": 200, "/api/users/" + jsonNum(sam) + "/prefs": 403,
		"/api/users/" + jsonNum(evan) + "/scratch": 200, "/api/users/" + jsonNum(sam) + "/scratch": 403,
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("GET %s as the dev user: %d, want %d", path, resp.StatusCode, want)
		}
	}
}

// Users are the portal's: listed with what Planner adds, changed only in
// that, never added or deleted here.
func TestUsersEndpoints(t *testing.T) {
	srv := setup(t)
	evan, sam := addUser(t, srv, "Evan"), addUser(t, srv, "Sam")
	st, _ := pools.Load(srv)
	pool := st.(*store.Store).Pool
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO Users (Name, Is_Virtual, Color) VALUES ('Joint', true, '#0a0b0c')`); err != nil {
		t.Fatal(err)
	}
	resp := get(t, srv, "/api/users")
	raw, _ := io.ReadAll(resp.Body)
	var us []map[string]any
	if err := json.Unmarshal(raw, &us); err != nil || len(us) != 3 {
		t.Fatalf("list: %s %v", raw, err)
	}
	// Field for field what 1.x listed, and is_virtual after them.
	want := `{"id":` + uid(evan) + `,"name":"Evan","color":"` + store.PaletteColor(int64(evan["id"].(float64))) + `","short":"Eva","hotkey":"","created_at":"","is_virtual":false}`
	if !bytes.Contains(raw, []byte(want)) {
		t.Fatalf("Evan as listed:\n got %s\nwant %s", raw, want)
	}
	if us[1]["name"] != "Joint" || us[1]["is_virtual"] != true || us[1]["color"] != "#0a0b0c" || us[1]["short"] != "Joi" {
		t.Fatalf("a virtual user: %v", us[1])
	}
	for _, u := range us {
		if c, _ := u["color"].(string); len(c) != 7 || c[0] != '#' {
			t.Fatalf("color must never be null or empty: %v", u)
		}
	}

	// What the portal does now is 405 here, with one message.
	refused := func(what string, c int, body map[string]any, h http.Header, allow string) {
		t.Helper()
		if c != 405 || body["error"] != "users are managed in Burrow" || len(body) != 1 || h.Get("Allow") != allow || h.Get("Content-Type") != "application/json" {
			t.Fatalf("%s: %d %v Allow %q", what, c, body, h.Get("Allow"))
		}
	}
	for _, who := range []string{uid(evan), "token"} {
		c, body, h := callAs(t, srv, who, "POST", "/api/users", map[string]any{"name": "Alex"})
		refused("POST as "+who, c, body, h, "GET")
		c, body, h = callAs(t, srv, who, "DELETE", "/api/users/"+uid(sam), nil)
		refused("DELETE as "+who, c, body, h, "PATCH")
		c, body, h = callAs(t, srv, who, "DELETE", "/api/users/999", nil)
		refused("DELETE of no one as "+who, c, body, h, "PATCH")
		for _, b := range []string{`{"name": "Sammy"}`, `{"color": "#112233"}`, `{"short": "S", "name": "Sammy"}`, `{"hotkey": "s", "color": "#112233"}`, `{"name": null}`, `{"color": null}`} {
			c, body, h = callAs(t, srv, who, "PATCH", "/api/users/"+uid(sam), b)
			refused("PATCH "+b+" as "+who, c, body, h, "PATCH")
		}
	}
	if n := len(listUsers(t, srv)); n != 3 {
		t.Fatalf("users after the refusals: %d", n)
	}
	if u := userByID(t, srv, sam); u["name"] != "Sam" || u["short"] != "Sam" || u["hotkey"] != "" {
		t.Fatalf("a refused PATCH must change nothing: %v", u)
	}

	// Short and hotkey are Planner's, and anyone's to set for anyone.
	c, body, _ := callAs(t, srv, uid(evan), "PATCH", "/api/users/"+uid(sam), map[string]any{"short": " SM ", "hotkey": "S"})
	if c != 200 || body["short"] != "SM" || body["hotkey"] != "s" || body["name"] != "Sam" || body["created_at"] == "" || body["is_virtual"] != false || len(body) != 7 {
		t.Fatalf("patch: %d %v", c, body)
	}
	if c, body, _ := callAs(t, srv, "token", "PATCH", "/api/users/"+uid(evan), map[string]any{"hotkey": "s"}); c != 400 || body["error"] != "S is already the key of Sam" {
		t.Fatalf("taken hotkey: %d %v", c, body)
	}
	for b, want := range map[string]int{`{"short": ""}`: 400, `{"short": "LONG"}`: 400, `{"hotkey": "12"}`: 400, `{"shirt": "S"}`: 400, `{}`: 200, `{"short": null}`: 200} {
		if c, body, _ := callAs(t, srv, "token", "PATCH", "/api/users/"+uid(sam), b); c != want {
			t.Errorf("PATCH %s: %d %v, want %d", b, c, body, want)
		}
	}
	if c, _, _ := callAs(t, srv, "token", "PATCH", "/api/users/999", map[string]any{"short": "X"}); c != 404 {
		t.Fatalf("patch of no one: %d", c)
	}
	if c, _, _ := callAs(t, srv, "token", "PATCH", "/api/users/x", map[string]any{"short": "X"}); c != 404 {
		t.Fatalf("patch of a non-id: %d", c)
	}
}

func listUsers(t *testing.T, srv *httptest.Server) []map[string]any {
	t.Helper()
	var us []map[string]any
	if c := call(t, srv, "GET", "/api/users", nil, &us); c != 200 {
		t.Fatalf("list users: %d", c)
	}
	return us
}

func userByID(t *testing.T, srv *httptest.Server, like map[string]any) map[string]any {
	t.Helper()
	for _, u := range listUsers(t, srv) {
		if u["id"] == like["id"] {
			return u
		}
	}
	t.Fatalf("user %v is not listed", like["id"])
	return nil
}

// A user's preferences and scratch pad are theirs: a session reaches only
// its own, a token (the phone, which chooses its account itself) anyone's.
func TestOwnThingsOnly(t *testing.T) {
	srv := setup(t)
	evan, sam := addUser(t, srv, "Evan"), addUser(t, srv, "Sam")
	type req struct {
		method, suffix string
		body           any
	}
	reqs := []req{
		{"GET", "/prefs", nil}, {"PATCH", "/prefs", map[string]string{"view": "matrix"}},
		{"GET", "/scratch", nil}, {"PUT", "/scratch", map[string]string{"text": "note"}},
		{"GET", "/bookmarks", nil}, {"PUT", "/bookmarks/order", map[string]any{"ids": []int{}}},
	}
	for _, rq := range reqs {
		if c, body, _ := callAs(t, srv, uid(evan), rq.method, "/api/users/"+uid(evan)+rq.suffix, rq.body); c != 200 {
			t.Errorf("%s own %s: %d %v", rq.method, rq.suffix, c, body)
		}
		if c, body, _ := callAs(t, srv, uid(sam), rq.method, "/api/users/"+uid(evan)+rq.suffix, rq.body); c != 403 || body["error"] != "that belongs to another user" {
			t.Errorf("%s another's %s: %d %v", rq.method, rq.suffix, c, body)
		}
		// Also for a user who does not exist: nothing about them is told.
		if c, _, _ := callAs(t, srv, uid(sam), rq.method, "/api/users/999"+rq.suffix, rq.body); c != 403 {
			t.Errorf("%s no one's %s as a session: %d", rq.method, rq.suffix, c)
		}
		if c, _, _ := callAs(t, srv, "token", rq.method, "/api/users/"+uid(evan)+rq.suffix, rq.body); c != 200 {
			t.Errorf("%s %s with a token: %d", rq.method, rq.suffix, c)
		}
		if c, _, _ := callAs(t, srv, "token", rq.method, "/api/users/999"+rq.suffix, rq.body); c != 404 {
			t.Errorf("%s no one's %s with a token: %d", rq.method, rq.suffix, c)
		}
	}
	// Sam's refused writes wrote nothing, and Sam's own are apart.
	if c, body, _ := callAs(t, srv, uid(sam), "GET", "/api/users/"+uid(sam)+"/prefs", nil); c != 200 || body["view"] != "table" {
		t.Fatalf("Sam's prefs: %d %v", c, body)
	}
	if c, body, _ := callAs(t, srv, uid(sam), "GET", "/api/users/"+uid(sam)+"/scratch", nil); c != 200 || body["text"] != "" || body["updated_at"] != "" {
		t.Fatalf("Sam's pad: %d %v", c, body)
	}
	// One user's bookmark is not another's: not listed, not found.
	if c, body, _ := callAs(t, srv, uid(evan), "POST", "/api/users/"+uid(evan)+"/bookmarks", map[string]any{"name": "Evan's", "view": map[string]string{}}); c != 201 {
		t.Fatalf("Evan's bookmark: %d %v", c, body)
	} else {
		bid := jsonNum(int64(body["id"].(float64)))
		if c, _, _ := callAs(t, srv, uid(sam), "PATCH", "/api/users/"+uid(evan)+"/bookmarks/"+bid, map[string]string{"name": "x"}); c != 403 {
			t.Errorf("Sam renaming Evan's bookmark: %d", c)
		}
		if c, _, _ := callAs(t, srv, uid(sam), "DELETE", "/api/users/"+uid(sam)+"/bookmarks/"+bid, nil); c != 404 {
			t.Errorf("Sam deleting Evan's bookmark under his own id: %d", c)
		}
		var list []map[string]any
		if c := call(t, srv, "GET", "/api/users/"+uid(sam)+"/bookmarks", nil, &list); c != 200 || len(list) != 0 {
			t.Errorf("Sam's bookmarks: %d %v", c, list)
		}
	}
	// The shared pad and everything else is everyone's.
	if c, _, _ := callAs(t, srv, uid(sam), "PUT", "/api/scratch", map[string]string{"text": "all"}); c != 200 {
		t.Fatalf("shared pad as a session: %d", c)
	}
	if c, body, _ := callAs(t, srv, uid(evan), "GET", "/api/scratch", nil); c != 200 || body["text"] != "all" {
		t.Fatalf("shared pad as another session: %d %v", c, body)
	}
}

// An item on the wire, key for key and null for null as Planner 1.x sent it.
func TestItemJSON(t *testing.T) {
	srv := setup(t)
	evan := addUser(t, srv, "Evan")
	var o, tk map[string]any
	call(t, srv, "POST", "/api/items", map[string]any{"type": "ongoing", "title": "Maint"}, &o)
	call(t, srv, "POST", "/api/items", map[string]any{"type": "task", "title": "Fix", "parent_id": o["id"], "owner_id": evan["id"], "end_date": "2026-11-01"}, &tk)
	stampRE := `"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"`
	for path, want := range map[string]string{
		"/api/items/" + jsonNum(int64(o["id"].(float64))):  `{"id":1,"type":"ongoing","key":"N-1","num":1,"parent_id":null,"title":"Maint","description":"","owner_id":null,"assignee_id":null,"status":null,"start_date":null,"start_firm":false,"end_date":null,"end_firm":false,"urgency":null,"importance":null,"effort":null,"blocked":false,"color":"","sort_order":0,"created_at":STAMP,"updated_at":STAMP,"closed_at":null,"blocked_by":[],"blocks":[],"attachments":[]}`,
		"/api/items/" + jsonNum(int64(tk["id"].(float64))): `{"id":2,"type":"task","key":"T-1","num":1,"parent_id":1,"title":"Fix","description":"","owner_id":` + uid(evan) + `,"assignee_id":null,"status":"todo","start_date":null,"start_firm":false,"end_date":"2026-11-01","end_firm":false,"urgency":5,"importance":5,"effort":null,"blocked":false,"color":"","sort_order":0,"created_at":STAMP,"updated_at":STAMP,"closed_at":null,"blocked_by":[],"blocks":[],"attachments":[]}`,
		"/api/items/2/history":                             `[{"id":1,"item_id":2,"status":"todo","changed_at":STAMP}]`,
		"/api/items/2/attachments":                         `[]`,
		"/api/scratch":                                     `{"text":"","updated_at":""}`,
	} {
		raw, _ := io.ReadAll(get(t, srv, path).Body)
		got := strings.TrimSpace(string(regexpReplace(stampRE, raw, "STAMP")))
		if got != want {
			t.Errorf("GET %s:\n got %s\nwant %s", path, got, want)
		}
	}
}

// The event stream reaches a client through a proxy that serves the app
// under a prefix, as the portal does, over the app's unix socket: event by
// event, uncompressed even for a client that takes gzip.
func TestEventsThroughPortal(t *testing.T) {
	st := testdb.New(t)
	evan := testdb.AddUser(t, st.Pool, "Evan")
	s := New(st)
	ln, err := app.Listen("unix:" + filepath.Join(t.TempDir(), "planner.sock"))
	if err != nil {
		t.Fatal(err)
	}
	appSrv := &http.Server{Handler: s.Handler()}
	go appSrv.Serve(ln)
	t.Cleanup(func() { appSrv.Close() })

	proxy := &httputil.ReverseProxy{
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", ln.Addr().String())
		}},
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = "http", "planner"
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, "/planner")
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Set(app.HeaderAuth, app.AuthSession)
			pr.Out.Header.Set(app.HeaderUser, jsonNum(evan))
		},
	}
	portal := httptest.NewServer(proxy)
	t.Cleanup(portal.Close)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", portal.URL+"/planner/api/events", nil)
	req.Header.Set("Accept-Encoding", "gzip") // set by hand: the transport then leaves the body as it is
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Content-Encoding") != "" ||
		resp.Header.Get("Cache-Control") != "no-cache" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("stream through the portal: %d %v", resp.StatusCode, resp.Header)
	}
	lines := make(chan string, 16)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	next := func(prefix string) string {
		t.Helper()
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatalf("stream closed before a %q line", prefix)
				}
				if strings.HasPrefix(l, prefix) {
					return l
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("no %q line within 5s", prefix)
			}
		}
	}
	next("retry: 2000")
	next(": rev 0")
	// A change made through the portal arrives while the stream stays open.
	for i := 1; i <= 3; i++ {
		post, _ := http.NewRequest("PUT", portal.URL+"/planner/api/scratch", strings.NewReader(`{"text":"hello"}`))
		post.Header.Set(ClientHeader, "page-7")
		pr, err := http.DefaultClient.Do(post)
		if err != nil || pr.StatusCode != 200 {
			t.Fatalf("change through the portal: %v %v", err, pr)
		}
		pr.Body.Close()
		var ev Event
		if err := json.Unmarshal([]byte(strings.TrimPrefix(next("data: "), "data: ")), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Kind != KindScratch || ev.Scope != "global" || ev.Client != "page-7" || ev.Rev != uint64(i) {
			t.Fatalf("event %d: %+v", i, ev)
		}
	}
}

// JSON of some size is compressed for a client that takes it; files are
// sent as they are.
func TestGzip(t *testing.T) {
	srv := setup(t)
	var p map[string]any
	call(t, srv, "POST", "/api/items", map[string]any{"type": "project", "title": "p", "description": strings.Repeat("words and more words. ", 200)}, &p)
	req, _ := http.NewRequest("GET", srv.URL+"/api/items", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" || len(raw) > 1000 || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("items: %v, %d bytes", resp.Header, len(raw))
	}
	// Without the header the client's transport asks for gzip itself and
	// unpacks it: the JSON is what it was.
	var items []map[string]any
	if c := call(t, srv, "GET", "/api/items", nil, &items); c != 200 || len(items) != 1 || len(items[0]["description"].(string)) != 22*200 {
		t.Fatalf("items unpacked: %d", c)
	}
}

func regexpReplace(re string, in []byte, with string) []byte {
	return regexp.MustCompile(re).ReplaceAll(in, []byte(with))
}

package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

type listedFile struct {
	Name, OriginalName, URL, Kind, Mime string
	Size                                int64
	Application                         *string
	CreatedAt                           time.Time
	DurationMS                          *int
	Thumb, HasPassword                  bool
	ExpiresAt                           *time.Time
	MaxViews                            *int
	Views                               int
}

type filePage struct {
	Files []listedFile `json:"files"`
	Next  *string      `json:"next"`
}

func insertListedFile(t *testing.T, e *testutil.Env, user, name, kind, date string, app *string) store.File {
	t.Helper()
	u, err := e.Store.UserByName(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, date)
	if err != nil {
		t.Fatal(err)
	}
	f, err := e.Store.InsertFile(context.Background(), store.NewFile{UserID: u.ID, Name: name, OriginalName: name, Kind: kind, Mime: "application/octet-stream", Size: 12, CreatedAt: &at, Application: app})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func filesJSON(t *testing.T, c *http.Client, endpoint string, target any) {
	t.Helper()
	r := getAs(t, c, endpoint, 200)
	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		t.Fatal(err)
	}
}

func listPage(t *testing.T, e *testutil.Env, c *http.Client, query string) filePage {
	t.Helper()
	var p filePage
	filesJSON(t, c, e.URL+"/api/files?"+query, &p)
	if p.Files == nil {
		t.Fatal("files must be an array, including when empty")
	}
	return p
}

func pageNames(p filePage) []string {
	names := make([]string, 0, len(p.Files))
	for _, f := range p.Files {
		names = append(names, f.Name)
	}
	return names
}

func assertNames(t *testing.T, p filePage, want ...string) {
	t.Helper()
	if got := pageNames(p); !reflect.DeepEqual(got, want) {
		t.Fatalf("files %v, want %v", got, want)
	}
}

func walkFiles(t *testing.T, e *testutil.Env, c *http.Client, query string, sizes ...int) []string {
	t.Helper()
	var names []string
	cursor := ""
	for i, size := range sizes {
		p := listPage(t, e, c, query+"&cursor="+url.QueryEscape(cursor))
		if len(p.Files) != size {
			t.Fatalf("page %d: got %d files, want %d", i, len(p.Files), size)
		}
		names = append(names, pageNames(p)...)
		if i == len(sizes)-1 {
			if p.Next != nil {
				t.Fatalf("final next = %q", *p.Next)
			}
		} else {
			if p.Next == nil || *p.Next == "" {
				t.Fatal("missing next cursor")
			}
			cursor = *p.Next
		}
	}
	return names
}

func TestListNewestFirstAndPaged(t *testing.T) {
	e := testutil.New(t)
	for i := 1; i <= 5; i++ {
		insertListedFile(t, e, "admin", fmt.Sprintf("file%d.txt", i), "text", fmt.Sprintf("2026-11-0%dT00:00:00.123456Z", i), nil)
	}
	c := e.Login(t, "admin", "admin-password")
	got := walkFiles(t, e, c, "limit=2", 2, 2, 1)
	want := []string{"file5.txt", "file4.txt", "file3.txt", "file2.txt", "file1.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("files %v, want %v", got, want)
	}
}

func TestListSameTimestamp(t *testing.T) {
	e := testutil.New(t)
	for _, n := range []string{"one", "two", "three"} {
		insertListedFile(t, e, "admin", n, "other", "2026-11-01T00:00:00.123456Z", nil)
	}
	got := walkFiles(t, e, e.Login(t, "admin", "admin-password"), "limit=1", 1, 1, 1)
	if !reflect.DeepEqual(got, []string{"three", "two", "one"}) {
		t.Fatalf("files %v", got)
	}
}

func TestListKindFilter(t *testing.T) {
	e := testutil.New(t)
	insertListedFile(t, e, "admin", "video.mp4", "video", "2026-11-01T00:00:00Z", nil)
	insertListedFile(t, e, "admin", "image.png", "image", "2026-11-02T00:00:00Z", nil)
	c := e.Login(t, "admin", "admin-password")
	assertNames(t, listPage(t, e, c, "kind=video"), "video.mp4")
	getAs(t, c, e.URL+"/api/files?kind=bogus", 400)
}

func TestListSearch(t *testing.T) {
	e := testutil.New(t)
	insertListedFile(t, e, "admin", "abcshotx.png", "image", "2026-11-01T00:00:00Z", nil)
	u, err := e.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	_, err = e.Store.InsertFile(context.Background(), store.NewFile{UserID: u.ID, Name: "random.png", OriginalName: "Screenshot 1.png", Kind: "image", Mime: "image/png", CreatedAt: &at})
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"percent%.txt", "under_score.txt", `back\slash.txt`, "ordinary.txt"} {
		insertListedFile(t, e, "admin", name, "text", fmt.Sprintf("2026-11-0%dT00:00:00Z", i+3), nil)
	}
	c := e.Login(t, "admin", "admin-password")
	for _, tc := range []struct {
		q    string
		want []string
	}{
		{"SHOT", []string{"random.png", "abcshotx.png"}}, {"%", []string{"percent%.txt"}}, {"_", []string{"under_score.txt"}}, {`\`, []string{`back\slash.txt`}}, {"' OR true --", []string{}},
	} {
		t.Run(tc.q, func(t *testing.T) { assertNames(t, listPage(t, e, c, "q="+url.QueryEscape(tc.q)), tc.want...) })
	}
}

func TestListBefore(t *testing.T) {
	e := testutil.New(t)
	insertListedFile(t, e, "admin", "october", "other", "2026-10-31T23:59:59Z", nil)
	insertListedFile(t, e, "admin", "boundary", "other", "2026-11-01T00:00:00Z", nil)
	insertListedFile(t, e, "admin", "november", "other", "2026-11-02T00:00:00Z", nil)
	insertListedFile(t, e, "admin", "september", "other", "2026-09-01T00:00:00Z", nil)
	got := walkFiles(t, e, e.Login(t, "admin", "admin-password"), "before=2026-11-01T00:00:00Z&limit=1", 1, 1)
	if !reflect.DeepEqual(got, []string{"october", "september"}) {
		t.Fatalf("before pages: %v", got)
	}
}

func TestListApplicationSort(t *testing.T) {
	e := testutil.New(t)
	chrome, discord, empty := "Chrome", "Discord", ""
	for i, row := range []struct {
		app  *string
		date string
	}{
		{nil, "2026-11-03T00:00:00Z"}, {&discord, "2026-11-02T00:00:00Z"},
		{&chrome, "2026-11-01T00:00:00Z"}, {nil, "2026-11-01T00:00:00Z"},
		{&chrome, "2026-11-01T00:00:00Z"}, {&empty, "2026-11-01T00:00:00Z"},
		{&chrome, "2026-11-02T00:00:00Z"}, {nil, "2026-11-02T00:00:00Z"},
	} {
		insertListedFile(t, e, "admin", fmt.Sprintf("f%d", i), "other", row.date, row.app)
	}
	c := e.Login(t, "admin", "admin-password")
	got := walkFiles(t, e, c, "sort=application&limit=1", 1, 1, 1, 1, 1, 1, 1, 1)
	want := []string{"f5", "f6", "f4", "f2", "f1", "f0", "f7", "f3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("files %v, want %v", got, want)
	}
}

func TestListOnlyOwn(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "alice")
	e.NewUser(t, "bob")
	insertListedFile(t, e, "alice", "private", "other", "2026-11-01T00:00:00Z", nil)
	for _, user := range []string{"bob", "admin"} {
		p := listPage(t, e, e.Login(t, user, user+"-password"), "")
		if len(p.Files) != 0 || p.Next != nil {
			t.Fatalf("%s sees %+v", user, p)
		}
	}
}

func TestCounts(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "alice")
	for i, kind := range []string{"image", "image", "gif", "text"} {
		insertListedFile(t, e, "admin", fmt.Sprintf("match%d", i), kind, "2026-11-01T00:00:00Z", nil)
	}
	insertListedFile(t, e, "alice", "match-other-user", "video", "2026-11-01T00:00:00Z", nil)
	c := e.Login(t, "admin", "admin-password")
	for _, query := range []string{"", "?q=MATCH"} {
		var counts map[string]int
		filesJSON(t, c, e.URL+"/api/files/counts"+query, &counts)
		want := map[string]int{"all": 4, "image": 2, "gif": 1, "video": 0, "text": 1, "other": 0}
		if !reflect.DeepEqual(counts, want) {
			t.Fatalf("counts %v, want %v", counts, want)
		}
	}
	var counts map[string]int
	filesJSON(t, c, e.URL+"/api/files/counts?q=%25", &counts)
	if counts["all"] != 0 {
		t.Fatalf("wildcard search: %v", counts)
	}
}

type fileGroup struct {
	Key   *string
	Count int
}

func getGroups(t *testing.T, e *testutil.Env, c *http.Client, query string) []fileGroup {
	t.Helper()
	var groups []fileGroup
	filesJSON(t, c, e.URL+"/api/files/groups?"+query, &groups)
	if groups == nil {
		t.Fatal("groups must be an array")
	}
	return groups
}

func TestGroupsByMonthInZone(t *testing.T) {
	e := testutil.New(t)
	insertListedFile(t, e, "admin", "boundary", "image", "2026-10-31T23:30:00Z", nil)
	c := e.Login(t, "admin", "admin-password")
	for _, tc := range []struct{ tz, key string }{{"", "2026-10"}, {"UTC", "2026-10"}, {"Europe/Helsinki", "2026-11"}} {
		g := getGroups(t, e, c, "by=month&tz="+url.QueryEscape(tc.tz))
		if len(g) != 1 || g[0].Key == nil || *g[0].Key != tc.key || g[0].Count != 1 {
			t.Fatalf("%s: %+v", tc.tz, g)
		}
	}
}

func TestGroupsByWeekKeyIsMonday(t *testing.T) {
	e := testutil.New(t)
	insertListedFile(t, e, "admin", "wednesday", "other", "2026-11-11T12:00:00Z", nil)
	g := getGroups(t, e, e.Login(t, "admin", "admin-password"), "by=week")
	if len(g) != 1 || g[0].Key == nil || *g[0].Key != "2026-11-09" || g[0].Count != 1 {
		t.Fatalf("groups %+v", g)
	}
}

func TestGroupsByApplication(t *testing.T) {
	e := testutil.New(t)
	chrome, discord := "Chrome", "Discord"
	for i, app := range []*string{&chrome, &discord, nil, &chrome, nil, nil} {
		insertListedFile(t, e, "admin", fmt.Sprintf("f%d", i), "other", "2026-11-01T00:00:00Z", app)
	}
	g := getGroups(t, e, e.Login(t, "admin", "admin-password"), "by=application")
	want := []fileGroup{{&chrome, 2}, {&discord, 1}, {nil, 3}}
	if !reflect.DeepEqual(g, want) {
		t.Fatalf("groups %+v, want %+v", g, want)
	}
}

func TestGroupsFiltersAndOrder(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "alice")
	insertListedFile(t, e, "alice", "other-user", "image", "2026-12-01T00:00:00Z", nil)
	insertListedFile(t, e, "admin", "old", "image", "2025-01-01T00:00:00Z", nil)
	insertListedFile(t, e, "admin", "new%", "image", "2026-01-01T00:00:00Z", nil)
	insertListedFile(t, e, "admin", "video", "video", "2024-01-01T00:00:00Z", nil)
	c := e.Login(t, "admin", "admin-password")
	g := getGroups(t, e, c, "by=year&kind=image")
	if len(g) != 2 || *g[0].Key != "2026" || *g[1].Key != "2025" || g[0].Count != 1 || g[1].Count != 1 {
		t.Fatalf("groups %+v", g)
	}
	g = getGroups(t, e, c, "by=year&q=%25")
	if len(g) != 1 || *g[0].Key != "2026" || g[0].Count != 1 {
		t.Fatalf("search groups %+v", g)
	}
	if g = getGroups(t, e, c, "by=year&q=missing"); len(g) != 0 {
		t.Fatalf("groups %+v", g)
	}
}

func TestGroupsBadZone(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	r := getAs(t, c, e.URL+"/api/files/groups?by=month&tz=Mars/Olympus", 400)
	var reply map[string]string
	if err := json.NewDecoder(r.Body).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	if reply["error"] != "Unknown time zone." {
		t.Fatalf("reply %v", reply)
	}
}

func deleteAs(t *testing.T, c *http.Client, endpoint string, status int) {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != status {
		t.Fatalf("DELETE %s = %d, want %d", endpoint, r.StatusCode, status)
	}
}

func TestDeleteFile(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "alice")
	f := insertListedFile(t, e, "alice", "delete.txt", "text", "2026-11-01T00:00:00Z", nil)
	paths := []string{e.Storage.FilePath(f.Name), e.Storage.ThumbPath(f.Name), e.Storage.PreviewPath(f.Name)}
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	getAs(t, e.Client, e.URL+"/i/"+f.Name, 200)
	c := e.Login(t, "alice", "alice-password")
	deleteAs(t, c, e.URL+"/api/files/"+f.Name, 204)
	getAs(t, e.Client, e.URL+"/i/"+f.Name, 404)
	for _, p := range paths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("still exists %s: %v", p, err)
		}
	}
	deleteAs(t, c, e.URL+"/api/files/"+f.Name, 404)
	f = insertListedFile(t, e, "alice", "missing.txt", "text", "2026-11-01T00:00:00Z", nil)
	deleteAs(t, c, e.URL+"/api/files/"+f.Name, 204)
}

func TestDeleteOthersFile(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "alice")
	e.NewUser(t, "bob")
	f := insertListedFile(t, e, "alice", "private.txt", "text", "2026-11-01T00:00:00Z", nil)
	if err := os.WriteFile(e.Storage.FilePath(f.Name), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	deleteAs(t, e.Login(t, "bob", "bob-password"), e.URL+"/api/files/"+f.Name, 404)
	if _, err := e.Store.FileByName(context.Background(), f.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.Storage.FilePath(f.Name)); err != nil {
		t.Fatal(err)
	}
	deleteAs(t, e.Login(t, "admin", "admin-password"), e.URL+"/api/files/"+f.Name, 204)
}

func TestDeleteCleanupFailure(t *testing.T) {
	var logs bytes.Buffer
	e := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(&logs, "", 0) })
	f := insertListedFile(t, e, "admin", "blocked", "other", "2026-11-01T00:00:00Z", nil)
	// A nonempty directory reliably makes os.Remove fail, even as container root.
	p := e.Storage.FilePath(f.Name)
	if err := os.Mkdir(p, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "child"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	deleteAs(t, e.Login(t, "admin", "admin-password"), e.URL+"/api/files/"+f.Name, 204)
	getAs(t, e.Client, e.URL+"/i/"+f.Name, 404)
	if logs.Len() == 0 {
		t.Fatal("cleanup failure was not logged")
	}
}

func TestFilesValidation(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	for _, tc := range []struct{ path, message string }{
		{"?kind=bogus", "Unknown kind."}, {"?sort=bogus", ""}, {"?before=tomorrow", ""}, {"?sort=application&before=2026-11-01T00:00:00Z", ""}, {"?limit=NaN", ""},
		{"?cursor=!!!", "The cursor is not valid."}, {"?cursor=" + base64.RawURLEncoding.EncodeToString([]byte(`{}`)), "The cursor is not valid."},
		{"/groups?by=bogus", ""}, {"/groups?by=month&kind=bogus", "Unknown kind."},
	} {
		r := getAs(t, c, e.URL+"/api/files"+tc.path, 400)
		var reply map[string]string
		if err := json.NewDecoder(r.Body).Decode(&reply); err != nil {
			t.Fatal(err)
		}
		if reply["error"] == "" || (tc.message != "" && reply["error"] != tc.message) {
			t.Fatalf("%s: %v", tc.path, reply)
		}
	}
}

func TestFilesSessionRequired(t *testing.T) {
	e := testutil.New(t)
	for _, p := range []string{"", "/counts", "/groups?by=month"} {
		getAs(t, e.Client, e.URL+"/api/files"+p, 401)
	}
	deleteAs(t, e.Client, e.URL+"/api/files/missing", 401)
	f := insertListedFile(t, e, "admin", "csrf", "other", "2026-11-01T00:00:00Z", nil)
	c := e.Login(t, "admin", "admin-password")
	noXHR := &http.Client{Jar: c.Jar, Transport: e.Client.Transport}
	deleteAs(t, noXHR, e.URL+"/api/files/"+f.Name, 403)
	if _, err := e.Store.FileByName(context.Background(), f.Name); err != nil {
		t.Fatal(err)
	}
}

func TestFilesMalformedCursors(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	for _, data := range []string{
		`not json`, `null`, `[]`, `{}`,
		`{"sort":"application","createdAt":"2026-11-01T00:00:00Z","id":1}`,
		`{"sort":"application","createdAt":"tomorrow","id":1,"application":null}`,
		`{"sort":"application","createdAt":"2026-11-01T00:00:00Z","id":0,"application":null}`,
		`{"sort":"date","createdAt":"2026-11-01T00:00:00Z","id":1,"application":null}`,
		`{"sort":"application","createdAt":"2026-11-01T00:00:00Z","id":1,"application":42}`,
		`{"sort":"application","createdAt":"2026-11-01T00:00:00Z","id":1,"application":"bad\u0000app"}`,
	} {
		t.Run(data, func(t *testing.T) {
			cursor := base64.RawURLEncoding.EncodeToString([]byte(data))
			r := getAs(t, c, e.URL+"/api/files?sort=application&cursor="+cursor, 400)
			var reply map[string]string
			if err := json.NewDecoder(r.Body).Decode(&reply); err != nil {
				t.Fatal(err)
			}
			if reply["error"] != "The cursor is not valid." {
				t.Fatalf("reply %v", reply)
			}
		})
	}
}

func TestListLimits(t *testing.T) {
	e := testutil.New(t)
	for i := 0; i < 201; i++ {
		insertListedFile(t, e, "admin", fmt.Sprintf("f%d", i), "other", "2026-11-01T00:00:00Z", nil)
	}
	c := e.Login(t, "admin", "admin-password")
	for _, tc := range []struct {
		query string
		want  int
	}{{"", 60}, {"limit=0", 1}, {"limit=-2", 1}, {"limit=201", 200}, {"limit=999999999999999999999999", 200}, {"limit=-999999999999999999999999", 1}} {
		p := listPage(t, e, c, tc.query)
		if len(p.Files) != tc.want || p.Next == nil {
			t.Fatalf("%s: %d, next %v", tc.query, len(p.Files), p.Next)
		}
	}
}

func TestListMetadata(t *testing.T) {
	e := testutil.New(t)
	u, err := e.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	app, hash := "Chrome", "secret hash"
	maxViews, duration := 10, 1200
	at := time.Date(2026, 11, 1, 12, 0, 0, 123456000, time.UTC)
	expires := at.Add(time.Hour)
	f, err := e.Store.InsertFile(context.Background(), store.NewFile{UserID: u.ID, Name: "meta.mp4", OriginalName: "Original.mp4", Mime: "video/mp4", Kind: "video", Size: 1234, Application: &app, PasswordHash: &hash, MaxViews: &maxViews, Views: 3, CreatedAt: &at, ExpiresAt: &expires})
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Store.SetThumb(context.Background(), f.ID, "done", &duration); err != nil {
		t.Fatal(err)
	}
	if err = e.Store.AddDomain(context.Background(), "https://files.example/"); err != nil {
		t.Fatal(err)
	}
	if err = e.Store.SetPrimary(context.Background(), "https://files.example"); err != nil {
		t.Fatal(err)
	}
	c := e.Login(t, "admin", "admin-password")
	p := listPage(t, e, c, "")
	want := listedFile{Name: "meta.mp4", OriginalName: "Original.mp4", URL: "https://files.example/i/meta.mp4", Kind: "video", Mime: "video/mp4", Size: 1234, Application: &app, CreatedAt: at, DurationMS: &duration, Thumb: true, HasPassword: true, ExpiresAt: &expires, MaxViews: &maxViews, Views: 3}
	if len(p.Files) != 1 || !reflect.DeepEqual(p.Files[0], want) {
		t.Fatalf("files %+v, want %+v", p.Files, want)
	}
	var raw struct{ Files []map[string]any }
	filesJSON(t, c, e.URL+"/api/files", &raw)
	if len(raw.Files[0]) != 14 {
		t.Fatalf("unexpected fields: %v", raw.Files[0])
	}
	for _, key := range []string{"name", "originalName", "url", "kind", "mime", "size", "application", "createdAt", "durationMs", "thumb", "hasPassword", "expiresAt", "maxViews", "views"} {
		if _, ok := raw.Files[0][key]; !ok {
			t.Fatalf("missing field %s", key)
		}
	}
}

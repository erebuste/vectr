package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

type statsType struct {
	Ext          string
	Files, Bytes int64
}

type statsReply struct {
	Files, Bytes int64
	Types        []statsType
}

func insertStatsFile(t *testing.T, e *testutil.Env, user, name string, size int64) {
	t.Helper()
	u, err := e.Store.UserByName(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Store.InsertFile(context.Background(), store.NewFile{
		UserID: u.ID, Name: name, OriginalName: "original.different", Mime: "application/octet-stream", Kind: "other", Size: size,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertStats(t *testing.T, c *http.Client, endpoint string, want statsReply) {
	t.Helper()
	var got statsReply
	filesJSON(t, c, endpoint, &got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stats %+v, want %+v", got, want)
	}
}

func seedStats(t *testing.T, e *testutil.Env) {
	t.Helper()
	e.NewUser(t, "alice")
	e.NewUser(t, "bob")
	insertStatsFile(t, e, "alice", "first.PNG", 3)
	insertStatsFile(t, e, "alice", "second.png", 5)
	insertStatsFile(t, e, "alice", "video.mp4", 10)
	insertStatsFile(t, e, "bob", "other.png", 7)
}

func TestStatsPerUser(t *testing.T) {
	e := testutil.New(t)
	seedStats(t, e)
	c := e.Login(t, "alice", "alice-password")
	assertStats(t, c, e.URL+"/api/stats?user_id=3", statsReply{3, 18, []statsType{{"png", 2, 8}, {"mp4", 1, 10}}})
	assertStats(t, e.Login(t, "bob", "bob-password"), e.URL+"/api/stats", statsReply{1, 7, []statsType{{"png", 1, 7}}})
}

func TestStatsNoExtension(t *testing.T) {
	e := testutil.New(t)
	insertStatsFile(t, e, "admin", "AbCdEfGh", 4)
	assertStats(t, e.Login(t, "admin", "admin-password"), e.URL+"/api/stats", statsReply{1, 4, []statsType{{"none", 1, 4}}})
}

func TestStatsLastExtensionAndTies(t *testing.T) {
	e := testutil.New(t)
	insertStatsFile(t, e, "admin", "archive.tar.GZ", 1)
	insertStatsFile(t, e, "admin", "image.PNG", 2)
	insertStatsFile(t, e, "admin", "trailing.", 0)
	assertStats(t, e.Login(t, "admin", "admin-password"), e.URL+"/api/stats", statsReply{3, 3, []statsType{{"", 1, 0}, {"gz", 1, 1}, {"png", 1, 2}}})
}

func TestStatsEmpty(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	for _, path := range []string{"/api/stats", "/api/admin/stats"} {
		assertStats(t, c, e.URL+path, statsReply{0, 0, []statsType{}})
	}
}

func TestAdminStatsCoversEveryone(t *testing.T) {
	e := testutil.New(t)
	seedStats(t, e)
	assertStats(t, e.Login(t, "admin", "admin-password"), e.URL+"/api/admin/stats", statsReply{4, 25, []statsType{{"png", 3, 15}, {"mp4", 1, 10}}})
	r := getAs(t, e.Login(t, "alice", "alice-password"), e.URL+"/api/admin/stats", http.StatusForbidden)
	var reply map[string]string
	if err := json.NewDecoder(r.Body).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	if reply["error"] != "Admins only." {
		t.Fatalf("reply %v", reply)
	}
}

func TestStatsSessionRequired(t *testing.T) {
	e := testutil.New(t)
	for _, path := range []string{"/api/stats", "/api/admin/stats"} {
		getAs(t, e.Client, e.URL+path, http.StatusUnauthorized)
		getAs(t, &http.Client{Transport: tokenTransport{e.Client.Transport, e.AdminToken}}, e.URL+path, http.StatusUnauthorized)
	}
}

type tokenTransport struct {
	base  http.RoundTripper
	token string
}

func (tr tokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", tr.token)
	return tr.base.RoundTrip(r)
}

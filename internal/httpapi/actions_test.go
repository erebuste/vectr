package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

func actionRequest(t *testing.T, e *testutil.Env, c *http.Client, method, path, body string, status int) []byte {
	t.Helper()
	r, err := http.NewRequest(method, e.URL+"/api/admin/actions"+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != status {
		t.Fatalf("%s %s: %d want %d: %s", method, path, res.StatusCode, status, b)
	}
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("non-JSON response: %s", b)
	}
	return b
}

func TestActionsAdminOnly(t *testing.T) {
	e := testutil.New(t)
	token := e.NewUser(t, "alice")
	user := e.Login(t, "alice", "alice-password")
	admin := e.Login(t, "admin", "admin-password")
	tokenClient := &http.Client{Transport: tokenTransport{e.Client.Transport, token}}
	for _, endpoint := range []struct{ method, path string }{{"GET", ""}, {"GET", "/zero-files"}, {"POST", "/clear-zero"}, {"POST", "/clear-temp"}, {"POST", "/requery-size"}, {"POST", "/thumbnails"}} {
		for _, client := range []*http.Client{e.Client, tokenClient} {
			actionRequest(t, e, client, endpoint.method, endpoint.path, "{}", 401)
		}
		actionRequest(t, e, user, endpoint.method, endpoint.path, "{}", 403)
		if endpoint.method == "POST" {
			noXHR := &http.Client{Jar: admin.Jar, Transport: e.Client.Transport}
			actionRequest(t, e, noXHR, endpoint.method, endpoint.path, "{}", 403)
		}
	}
	// Denied requests must not have queued destructive work.
	var n int
	if err := e.Store.Pool.QueryRow(context.Background(), "SELECT count(*) FROM jobs").Scan(&n); err != nil || n != 0 {
		t.Fatalf("unauthorized jobs: %d %v", n, err)
	}
}

func TestActionsLifecycle(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	insertExportFile(t, e, "admin", "zero.txt", "", nil)
	insertExportFile(t, e, "admin", "normal.txt", "bytes", nil)
	b := actionRequest(t, e, c, "GET", "/zero-files", "", 200)
	var preview struct{ Count int }
	if err := json.Unmarshal(b, &preview); err != nil || preview.Count != 1 {
		t.Fatalf("preview: %s %v", b, err)
	}
	for _, kind := range []string{"clear-zero", "clear-temp", "requery-size", "thumbnails"} {
		b = actionRequest(t, e, c, "POST", "/"+kind, "{}", 202)
		var j store.Job
		if err := json.Unmarshal(b, &j); err != nil || j.UserID != nil || j.Kind != kind {
			t.Fatalf("accepted: %s %v", b, err)
		}
		e.Jobs.Wait()
		j, err := e.Store.JobByID(context.Background(), j.ID)
		if err != nil || j.State != "done" {
			t.Fatalf("job: %+v %v", j, err)
		}
		var result struct {
			Count int
			Items []string
		}
		if err := json.Unmarshal(j.Result, &result); err != nil || result.Items == nil {
			t.Fatalf("result: %s %v", j.Result, err)
		}
	}
	// A user's exports do not appear in admin action history.
	exportRequest(t, c, "POST", e.URL+"/api/exports", 202)
	e.Jobs.Wait()
	b = actionRequest(t, e, c, "GET", "", "", 200)
	var list []store.Job
	if err := json.Unmarshal(b, &list); err != nil || len(list) != 4 {
		t.Fatalf("history: %s %v", b, err)
	}
	for i, j := range list {
		if j.UserID != nil || j.State != "done" || (i > 0 && list[i-1].ID <= j.ID) {
			t.Fatalf("history: %+v", list)
		}
	}
}

func TestActionParameters(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	for _, tc := range []struct{ kind, body string }{
		{"clear-zero", `{"":true}`},
		{"clear-zero", `{"all":true}`}, {"clear-temp", `{"deleteMissing":true}`},
		{"requery-size", `{"deleteMissing":"yes"}`}, {"thumbnails", `{"all":1}`},
		{"thumbnails", `{"all":null}`}, {"thumbnails", `null`}, {"thumbnails", `[]`},
		{"thumbnails", `{} {}`}, {"thumbnails", `{`}, {"thumbnails", strings.Repeat(" ", 65537) + "{}"},
	} {
		actionRequest(t, e, c, "POST", "/"+tc.kind, tc.body, 400)
	}
	actionRequest(t, e, c, "POST", "/unknown", "{}", 404)
}

func TestActionBusy(t *testing.T) {
	e := testutil.New(t)
	entered, release := make(chan struct{}), make(chan struct{})
	e.Jobs.Register("hold", func(context.Context, store.Job) (any, error) { close(entered); <-release; return nil, nil })
	if _, err := e.Jobs.Start(context.Background(), "hold", nil, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { close(release); e.Jobs.Wait() })
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	c := e.Login(t, "admin", "admin-password")
	actionRequest(t, e, c, "POST", "/clear-temp", "{}", 202)
	b := actionRequest(t, e, c, "POST", "/clear-temp", "{}", 409)
	if !strings.Contains(string(b), "This action is already running.") {
		t.Fatalf("busy error: %s", b)
	}
	// The nil-user lock is per kind, not shared by every administrative action.
	actionRequest(t, e, c, "POST", "/clear-zero", "{}", 202)
}

func TestActionHistoryIsBounded(t *testing.T) {
	e := testutil.New(t)
	_, err := e.Store.Pool.Exec(context.Background(), `INSERT INTO jobs(kind,state,result) SELECT 'clear-temp','done','{"count":0,"items":[]}'::jsonb FROM generate_series(1,105)`)
	if err != nil {
		t.Fatal(err)
	}
	c := e.Login(t, "admin", "admin-password")
	b := actionRequest(t, e, c, "GET", "", "", 200)
	var list []store.Job
	if err := json.Unmarshal(b, &list); err != nil || len(list) != 100 || list[0].ID != 105 || list[99].ID != 6 {
		t.Fatalf("history: %s %v", b, err)
	}
}

func TestRequeryDoesNotDeletePublishingUpload(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	e := testutil.New(t, func(d *httpapi.Deps) {
		d.Thumbs = nil
		d.Rename = func(src, dst string) error { close(entered); <-release; return os.Rename(src, dst) }
	})
	uploaded := make(chan map[string]any, 1)
	uploadDone := make(chan struct{})
	go func() {
		defer close(uploadDone)
		defer close(uploaded)
		_, reply := e.Upload(t, e.AdminToken, "publishing.txt", []byte("keep me"), nil)
		uploaded <- reply
	}()
	t.Cleanup(func() { unblock(); <-uploadDone; e.Jobs.Wait() })
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not reach publication")
	}
	c := e.Login(t, "admin", "admin-password")
	b := actionRequest(t, e, c, "POST", "/requery-size", `{"deleteMissing":true}`, 202)
	var j store.Job
	if err := json.Unmarshal(b, &j); err != nil {
		t.Fatal(err)
	}
	// The job must wait for the current publication rather than deleting its row.
	jobDone := make(chan struct{})
	go func() { e.Jobs.Wait(); close(jobDone) }()
	select {
	case <-jobDone:
		t.Fatal("job raced unfinished upload")
	case <-time.After(250 * time.Millisecond):
	}
	unblock()
	<-uploadDone
	<-jobDone
	reply := <-uploaded
	name, ok := reply["name"].(string)
	if !ok {
		t.Fatalf("upload failed: %v", reply)
	}
	f, err := e.Store.FileByName(context.Background(), name)
	if err != nil || f.Size != 7 {
		t.Fatalf("publishing row lost: %+v %v", f, err)
	}
	b, err = os.ReadFile(e.Storage.FilePath(name))
	if err != nil || string(b) != "keep me" {
		t.Fatalf("publishing bytes lost: %s %v", b, err)
	}
	j, err = e.Store.JobByID(context.Background(), j.ID)
	if err != nil || j.State != "done" {
		t.Fatalf("unexpected job result: %+v %v", j, err)
	}
	var result struct {
		Count int
		Items []string
	}
	if err := json.Unmarshal(j.Result, &result); err != nil || result.Count != 0 || result.Items == nil || len(result.Items) != 0 {
		t.Fatalf("publishing file reported as missing: %s %v", j.Result, err)
	}
}

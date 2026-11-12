package httpapi_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexedwards/argon2id"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/janitor"
	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

// send sends method endpoint with body through c; the reply is returned raw.
func importReq(t *testing.T, c *http.Client, method, endpoint string, body []byte, headers map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, b
}

func importJobs(t *testing.T, c *http.Client, endpoint string) []store.Job {
	t.Helper()
	status, b := importReq(t, c, "GET", endpoint, nil, nil)
	var list []store.Job
	if status != 200 || json.Unmarshal(b, &list) != nil {
		t.Fatalf("GET %s: %d %s", endpoint, status, b)
	}
	return list
}

// exportZip is a Vectr export holding a.txt (10 bytes) and b.txt (20 bytes).
func exportZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"a.txt": "0123456789", "b.txt": "abcdefghijabcdefghij"} {
		w, _ := zw.Create("files/" + name)
		w.Write([]byte(body))
	}
	w, _ := zw.Create("files.json")
	w.Write([]byte(`[{"name":"a.txt","originalName":"a.txt","mime":"text/plain","size":10,"createdAt":"2024-01-01T00:00:00Z"},
		{"name":"b.txt","originalName":"b.txt","mime":"text/plain","size":20,"createdAt":"2024-01-01T00:00:00Z","keepName":true}]`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImportZipNotSizeLimited(t *testing.T) {
	ctx := context.Background()
	env := testutil.New(t, func(d *httpapi.Deps) { d.Config.ChunkBytes = 64 })
	putSettings(t, env, func(m map[string]any) { m["maxUploadBytes"] = 100 })
	z := exportZip(t)
	if len(z) <= 100 {
		t.Fatalf("zip is %d bytes, want more than the limit", len(z))
	}
	c := env.Login(t, "admin", "admin-password")
	start := func(headers map[string]string) (int, map[string]any) {
		body, _ := json.Marshal(map[string]any{"filename": "vectr-export.zip", "size": len(z)})
		status, b := importReq(t, c, "POST", env.URL+"/api/uploads", body, headers)
		var m map[string]any
		json.Unmarshal(b, &m)
		return status, m
	}
	// A plain split upload keeps every check.
	if status, m := start(nil); status != 413 {
		t.Fatalf("plain start: %d %v", status, m)
	}
	putSettings(t, env, func(m map[string]any) { m["maxUploadBytes"] = 100; m["disabledExt"] = []string{"zip"} })
	if status, m := start(nil); status != 400 {
		t.Fatalf("plain start: %d %v", status, m)
	}
	if status, m := start(map[string]string{"X-Vectr-Purpose": "restore"}); status != 400 || m["error"] != "X-Vectr-Purpose is not valid." {
		t.Fatalf("bad purpose: %d %v", status, m)
	}
	body, _ := json.Marshal(map[string]any{"filename": "vectr-export.zip", "size": len(z)})
	if status, b := importReq(t, env.Client, "POST", env.URL+"/api/uploads", body,
		map[string]string{"Authorization": env.AdminToken, "X-Vectr-Purpose": "import"}); status != 403 {
		t.Fatalf("token import: %d %s", status, b)
	}

	status, m := start(map[string]string{"X-Vectr-Purpose": "import"})
	if status != 201 {
		t.Fatalf("import start: %d %v", status, m)
	}
	id := m["id"].(string)
	for i := 0; i*64 < len(z); i++ {
		piece := z[i*64 : min(len(z), (i+1)*64)]
		if status, b := importReq(t, c, "PUT", fmt.Sprintf("%s/api/uploads/%s/%d", env.URL, id, i), piece, nil); status != 204 {
			t.Fatalf("piece %d: %d %s", i, status, b)
		}
	}
	status, b := importReq(t, c, "POST", env.URL+"/api/uploads/"+id+"/complete", nil, nil)
	var j store.Job
	if status != 202 || json.Unmarshal(b, &j) != nil || j.Kind != "import-vectr" {
		t.Fatalf("complete: %d %s", status, b)
	}
	env.Jobs.Wait()
	// A retried complete (say after a proxy timeout) reports the same job.
	status, b = importReq(t, c, "POST", env.URL+"/api/uploads/"+id+"/complete", nil, nil)
	var again store.Job
	if status != 202 || json.Unmarshal(b, &again) != nil || again.ID != j.ID {
		t.Fatalf("complete again: %d %s", status, b)
	}
	list := importJobs(t, c, env.URL+"/api/imports")
	if len(list) != 1 || list[0].State != "done" || count(t, list[0], "imported") != 2 {
		t.Fatalf("imports: %+v %s", list, list[0].Result)
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		if _, err := env.Store.FileByName(ctx, name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if left, _ := os.ReadDir(filepath.Join(env.Storage.Dir, "imports")); len(left) != 0 {
		t.Errorf("zip kept after the job: %v", left)
	}
	if _, err := os.Stat(env.Storage.UploadDir(id)); !os.IsNotExist(err) {
		t.Errorf("pieces kept: %v", err)
	}
}

func TestImportVectrFailureDeletesZipAndKeepsPartial(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.Config.ChunkBytes = 1 << 20
		d.ImportVectr = func(ctx context.Context, zipPath string, userID int64, _ store.ServerSettings, _ int64) (any, error) {
			if _, err := os.Stat(zipPath); err != nil {
				return nil, err
			}
			return map[string]int{"imported": 1}, os.ErrPermission // not user-facing
		}
	})
	c := env.Login(t, "admin", "admin-password")
	z := []byte("PK-not-really")
	body, _ := json.Marshal(map[string]any{"filename": "x.zip", "size": len(z)})
	status, b := importReq(t, c, "POST", env.URL+"/api/uploads", body, map[string]string{"X-Vectr-Purpose": "import"})
	var m map[string]any
	if status != 201 || json.Unmarshal(b, &m) != nil {
		t.Fatalf("start: %d %s", status, b)
	}
	id := m["id"].(string)
	importReq(t, c, "PUT", env.URL+"/api/uploads/"+id+"/0", z, nil)
	if status, b := importReq(t, c, "POST", env.URL+"/api/uploads/"+id+"/complete", nil, nil); status != 202 {
		t.Fatalf("complete: %d %s", status, b)
	}
	env.Jobs.Wait()
	list := importJobs(t, c, env.URL+"/api/imports")
	if len(list) != 1 || list[0].State != "failed" || list[0].Error == nil || *list[0].Error != "The import failed. The server log has details." ||
		count(t, list[0], "imported") != 1 {
		t.Fatalf("imports: %+v", list)
	}
	if left, _ := os.ReadDir(filepath.Join(env.Storage.Dir, "imports")); len(left) != 0 {
		t.Errorf("zip kept after a failed job: %v", left)
	}
}

// zipline makes a Zipline v4.3.2 database (the zipline package's test schema) holding one file
// and returns its URL and uploads folder.
func ziplineSource(t *testing.T, root string) (string, string, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	zURL := testutil.NewDatabase(t)
	schema, err := os.ReadFile(filepath.Join("..", "zipline", "testdata", "zipline-v4.3.2-schema.sql"))
	if err != nil {
		t.Fatal(err)
	}
	z, err := pgxpool.New(ctx, zURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(z.Close)
	if _, err := z.Exec(ctx, string(schema)); err != nil {
		t.Fatal(err)
	}
	created := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
	if _, err := z.Exec(ctx, `INSERT INTO "File" (id, "createdAt", "updatedAt", name, "originalName", size, type)
		VALUES ('zl1', $1, $1, 'zl1.png', 'shot.png', $2, 'image/png')`, created, len(pngBytes)); err != nil {
		t.Fatal(err)
	}
	uploads := filepath.Join(root, "zipline-uploads")
	if err := os.Mkdir(uploads, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uploads, "zl1.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	return zURL, uploads, z
}

func ziplineBody(databaseURL, uploads string, dry bool) []byte {
	b, _ := json.Marshal(map[string]any{"databaseUrl": databaseURL, "uploadsDir": uploads, "user": "admin", "dryRun": dry})
	return b
}

func TestZiplineImportFromPanel(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	env := testutil.New(t, func(d *httpapi.Deps) { d.Config.ImportRoot = root })
	zURL, uploads, z := ziplineSource(t, root)
	a := env.Login(t, "admin", "admin-password")

	status, b := importReq(t, a, "POST", env.URL+"/api/admin/imports/zipline", ziplineBody(zURL, uploads, true), nil)
	if status != 202 {
		t.Fatalf("dry run: %d %s", status, b)
	}
	env.Jobs.Wait()
	var n int
	if err := env.Store.Pool.QueryRow(ctx, "SELECT count(*) FROM files").Scan(&n); err != nil || n != 0 {
		t.Fatalf("dry run wrote %d files (%v)", n, err)
	}
	list := importJobs(t, a, env.URL+"/api/admin/imports")
	if len(list) != 1 || list[0].Kind != "import-zipline" || list[0].State != "done" || count(t, list[0], "found") != 1 {
		t.Fatalf("after dry run: %+v %s", list, list[0].Result)
	}

	if status, b := importReq(t, a, "POST", env.URL+"/api/admin/imports/zipline", ziplineBody(zURL, uploads, false), nil); status != 202 {
		t.Fatalf("import: %d %s", status, b)
	}
	env.Jobs.Wait()
	f, err := env.Store.FileByName(ctx, "zl1.png")
	if err != nil || !f.CreatedAt.Equal(time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)) || f.OriginalName != "shot.png" {
		t.Fatalf("imported row %+v %v", f, err)
	}
	if list = importJobs(t, a, env.URL+"/api/admin/imports"); len(list) != 2 || list[0].State != "done" || count(t, list[0], "imported") != 1 {
		t.Fatalf("after import: %+v", list)
	}
	if err := z.QueryRow(ctx, `SELECT count(*) FROM "File"`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("Zipline rows: %d %v", n, err)
	}
	if b, _ := os.ReadFile(filepath.Join(uploads, "zl1.png")); !bytes.Equal(b, pngBytes) {
		t.Fatal("Zipline file changed")
	}
	// The thumbnail goes through the queue.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if f, _ = env.Store.FileByID(ctx, f.ID); f.ThumbState != "pending" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("thumbnail never processed")
		}
	}
}

func TestZiplineImportAdminOnly(t *testing.T) {
	env := testutil.New(t)
	env.NewUser(t, "bob")
	bob := env.Login(t, "bob", "bob-password")
	body := ziplineBody("zipline", t.TempDir(), true)
	if status, b := importReq(t, bob, "POST", env.URL+"/api/admin/imports/zipline", body, nil); status != 403 {
		t.Fatalf("user: %d %s", status, b)
	}
	if status, b := importReq(t, bob, "GET", env.URL+"/api/admin/imports", nil, nil); status != 403 {
		t.Fatalf("user list: %d %s", status, b)
	}
	if status, b := importReq(t, env.Client, "POST", env.URL+"/api/admin/imports/zipline", body, nil); status != 401 {
		t.Fatalf("anonymous: %d %s", status, b)
	}
	a := env.Login(t, "admin", "admin-password")
	noXHR := &http.Client{Jar: a.Jar, Transport: env.Client.Transport}
	if status, b := importReq(t, noXHR, "POST", env.URL+"/api/admin/imports/zipline", body, nil); status != 403 || !strings.Contains(string(b), "X-Requested-With") {
		t.Fatalf("no XHR: %d %s", status, b)
	}
	for _, bad := range []string{`{}`, `{"databaseUrl":"x","uploadsDir":"","user":"admin"}`, `{"databaseUrl":"x","uploadsDir":"/","user":"nobody"}`, `not json`} {
		if status, b := importReq(t, a, "POST", env.URL+"/api/admin/imports/zipline", []byte(bad), nil); status != 400 {
			t.Errorf("%s: %d %s", bad, status, b)
		}
	}
	if jobs := importJobs(t, a, env.URL+"/api/admin/imports"); len(jobs) != 0 {
		t.Fatalf("jobs started: %+v", jobs)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestZiplineImportUrlNotEchoed(t *testing.T) {
	ctx := context.Background()
	logs := &lockedBuffer{}
	root := t.TempDir()
	env := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(logs, "", 0); d.Config.ImportRoot = root })
	env.Jobs.Logger = log.New(logs, "", 0)
	zURL, uploads, _ := ziplineSource(t, root)
	u, err := url.Parse(zURL)
	if err != nil {
		t.Fatal(err)
	}
	realPassword, _ := u.User.Password()
	const fakePassword = "Sw0rdfish-NOT-ECHOED"
	badURL := "postgres://zipline:" + fakePassword + "@127.0.0.1:1/zipline?connect_timeout=2"
	a := env.Login(t, "admin", "admin-password")
	var seen []string
	for _, dbURL := range []string{zURL, badURL} {
		status, b := importReq(t, a, "POST", env.URL+"/api/admin/imports/zipline", ziplineBody(dbURL, uploads, true), nil)
		if status != 202 {
			t.Fatalf("start: %d %s", status, b)
		}
		seen = append(seen, string(b))
		env.Jobs.Wait()
	}
	_, b := importReq(t, a, "GET", env.URL+"/api/admin/imports", nil, nil)
	seen = append(seen, string(b))
	_, b = importReq(t, a, "GET", env.URL+"/api/admin/actions", nil, nil)
	seen = append(seen, string(b))
	var stored string
	if err := env.Store.Pool.QueryRow(ctx, `SELECT string_agg(params::text || result::text || coalesce(error,''), '|') FROM jobs`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	seen = append(seen, stored, logs.String())
	for i, text := range seen {
		for _, secret := range []string{zURL, badURL, fakePassword, realPassword} {
			if secret != "" && strings.Contains(text, secret) {
				t.Errorf("text %d holds a secret: %s", i, text)
			}
		}
	}
	list := importJobs(t, a, env.URL+"/api/admin/imports")
	if len(list) != 2 || list[1].State != "done" || list[0].State != "failed" || list[0].Error == nil {
		t.Fatalf("jobs: %+v", list)
	}
}

func TestImportZipLeftByRestartIsSwept(t *testing.T) {
	env := testutil.New(t)
	if err := os.MkdirAll(env.Storage.ImportDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	const oldID, youngID = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002"
	for _, id := range []string{oldID, youngID} {
		if err := os.WriteFile(env.Storage.ImportPath(id), []byte("zip"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	long := time.Now().Add(-25 * time.Hour)
	os.Chtimes(env.Storage.ImportPath(oldID), long, long)
	if _, err := janitor.Sweep(context.Background(), env.Store, env.Storage, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(env.Storage.ImportPath(oldID)); !os.IsNotExist(err) {
		t.Errorf("old zip kept: %v", err)
	}
	if _, err := os.Stat(env.Storage.ImportPath(youngID)); err != nil {
		t.Errorf("young zip removed: %v", err)
	}
}

// count is the number key in a job's result.
func count(t *testing.T, j store.Job, key string) float64 {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(j.Result, &m); err != nil {
		t.Fatalf("result %s: %v", j.Result, err)
	}
	n, _ := m[key].(float64)
	return n
}

func TestCheckPasswordRefusesCostlyHash(t *testing.T) {
	for _, c := range []struct {
		p    argon2id.Params
		want bool
	}{
		{argon2id.Params{Memory: 64 * 1024, Iterations: 1, Parallelism: 2, SaltLength: 16, KeyLength: 32}, true}, // Vectr's
		{argon2id.Params{Memory: 64 * 1024, Iterations: 3, Parallelism: 4, SaltLength: 16, KeyLength: 32}, true}, // Zipline's
		{argon2id.Params{Memory: 64 * 1024, Iterations: 5, Parallelism: 1, SaltLength: 16, KeyLength: 32}, false},
		{argon2id.Params{Memory: 128 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}, false},
		{argon2id.Params{Memory: 64 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 4, KeyLength: 32}, false},
		{argon2id.Params{Memory: 64 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 128}, false},
	} {
		hash, err := argon2id.CreateHash("pw-12345678", &c.p)
		if err != nil {
			t.Fatal(err)
		}
		if httpapi.ValidPasswordHash(hash) != c.want || httpapi.CheckPassword("pw-12345678", hash) != c.want {
			t.Errorf("%+v: want %v", c.p, c.want)
		}
	}
}

func importStart(t *testing.T, env *testutil.Env, c *http.Client, size int) (int, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"filename": "export.zip", "size": size})
	status, b := importReq(t, c, "POST", env.URL+"/api/uploads", body, map[string]string{"X-Vectr-Purpose": "import"})
	var m map[string]any
	json.Unmarshal(b, &m)
	return status, m
}

func TestImportUploadDiskBound(t *testing.T) {
	var free atomic.Int64
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.Config.ChunkBytes = 64
		d.FreeBytes = func(dir string) (int64, error) { return free.Load(), nil }
	})
	c := env.Login(t, "admin", "admin-password")
	// The pieces and the joined zip are on disk together, and 1 GiB stays free.
	free.Store(1<<30 + 199)
	if status, m := importStart(t, env, c, 100); status != 507 || m["error"] != "There isn't enough free disk space for this import." {
		t.Fatalf("start: %d %v", status, m)
	}
	free.Store(1<<30 + 200)
	status, m := importStart(t, env, c, 100)
	if status != 201 {
		t.Fatalf("start: %d %v", status, m)
	}
	if status, m := importStart(t, env, c, 100); status != 409 || m["error"] != "An import upload is already in progress. Finish it, or wait a day for it to expire." {
		t.Fatalf("second start: %d %v", status, m)
	}
	// Pieces cannot hold more than the declared total: no index past it, no piece longer than its share.
	id := m["id"].(string)
	if status, _ := importReq(t, c, "PUT", env.URL+"/api/uploads/"+id+"/2", []byte("x"), nil); status != 400 {
		t.Fatalf("piece past the end: %d", status)
	}
	if status, _ := importReq(t, c, "PUT", env.URL+"/api/uploads/"+id+"/1", bytes.Repeat([]byte("x"), 37), nil); status != 400 {
		t.Fatalf("long last piece: %d", status)
	}
	// Another user may start their own.
	env.NewUser(t, "bob")
	if status, m := importStart(t, env, env.Login(t, "bob", "bob-password"), 100); status != 201 {
		t.Fatalf("bob: %d %v", status, m)
	}
}

// importUpload starts an import upload of z and sends its pieces (ChunkBytes must exceed len(z)).
func importUpload(t *testing.T, env *testutil.Env, c *http.Client, z []byte) string {
	t.Helper()
	status, m := importStart(t, env, c, len(z))
	if status != 201 {
		t.Fatalf("start: %d %v", status, m)
	}
	id := m["id"].(string)
	if status, b := importReq(t, c, "PUT", env.URL+"/api/uploads/"+id+"/0", z, nil); status != 204 {
		t.Fatalf("piece: %d %s", status, b)
	}
	return id
}

func TestImportCompleteAssociationFailure(t *testing.T) {
	ctx := context.Background()
	release := make(chan struct{})
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.Config.ChunkBytes = 1 << 20
		d.ImportVectr = func(ctx context.Context, zipPath string, userID int64, _ store.ServerSettings, _ int64) (any, error) {
			<-release
			if _, err := os.Stat(zipPath); err != nil {
				return nil, jobs.SafeError("archive gone")
			}
			return map[string]int{"imported": 1}, nil
		}
	})
	c := env.Login(t, "admin", "admin-password")
	id := importUpload(t, env, c, exportZip(t))
	exec := func(sql string) {
		if _, err := env.Store.Pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE FUNCTION fail_job_link() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$`)
	exec(`CREATE TRIGGER fail_job_link BEFORE UPDATE OF job_id ON uploads FOR EACH ROW EXECUTE FUNCTION fail_job_link()`)
	first, b := importReq(t, c, "POST", env.URL+"/api/uploads/"+id+"/complete", nil, nil)
	exec(`DROP TRIGGER fail_job_link ON uploads`)
	if first == 202 {
		t.Errorf("complete without its job recorded: %d %s", first, b)
	}
	status, b := importReq(t, c, "POST", env.URL+"/api/uploads/"+id+"/complete", nil, nil)
	close(release)
	if status != 202 {
		t.Fatalf("retry: %d %s", status, b)
	}
	env.Jobs.Wait()
	list := importJobs(t, c, env.URL+"/api/imports")
	if len(list) != 1 || list[0].State != "done" {
		t.Fatalf("jobs: %+v", list)
	}
}

func TestImportConcurrentCompletes(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.Config.ChunkBytes = 1 << 20 })
	c := env.Login(t, "admin", "admin-password")
	id := importUpload(t, env, c, exportZip(t))
	var wg sync.WaitGroup
	var got [2]store.Job
	for i := range got {
		wg.Go(func() {
			status, b := importReq(t, c, "POST", env.URL+"/api/uploads/"+id+"/complete", nil, nil)
			if status != 202 || json.Unmarshal(b, &got[i]) != nil {
				t.Errorf("complete %d: %d %s", i, status, b)
			}
		})
	}
	wg.Wait()
	env.Jobs.Wait()
	list := importJobs(t, c, env.URL+"/api/imports")
	if got[0].ID != got[1].ID || len(list) != 1 || list[0].State != "done" || count(t, list[0], "imported") != 2 {
		t.Fatalf("replies %v %v, jobs %+v", got[0].ID, got[1].ID, list)
	}
}

// The panel's Zipline import reads only below the import root: a folder elsewhere (with the
// admin's own database) could turn any readable container file, such as /proc/self/environ,
// into a download.
func TestZiplineImportFolderRestricted(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	env := testutil.New(t, func(d *httpapi.Deps) { d.Config.ImportRoot = root })
	zURL, uploads, _ := ziplineSource(t, root)
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	a := env.Login(t, "admin", "admin-password")
	want := `{"error":"The uploads folder must be inside ` + root + `."}`
	for _, dir := range []string{"/proc/self", root + "/zipline-uploads/../..", filepath.Join(root, "link"), outside, "zipline-uploads", filepath.Join(root, "missing")} {
		status, b := importReq(t, a, "POST", env.URL+"/api/admin/imports/zipline", ziplineBody(zURL, dir, true), nil)
		if status != 400 || strings.TrimSpace(string(b)) != want {
			t.Errorf("%s: %d %s", dir, status, b)
		}
	}
	for _, dir := range []string{uploads, root} {
		if status, b := importReq(t, a, "POST", env.URL+"/api/admin/imports/zipline", ziplineBody(zURL, dir, true), nil); status != 202 {
			t.Fatalf("%s: %d %s", dir, status, b)
		}
		env.Jobs.Wait()
	}
	if list := importJobs(t, a, env.URL+"/api/admin/imports"); len(list) != 2 || list[0].State != "done" || list[1].State != "done" {
		t.Fatalf("jobs: %+v", list)
	}
}

type blockingWriter struct {
	io.Writer
	release chan struct{}
}

func (w blockingWriter) Write(b []byte) (int, error) {
	<-w.release
	return w.Writer.Write(b)
}

// The job checks the folder again before reading it: it may have become a symlink since.
func TestZiplineImportFolderRecheckedInJob(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	release := make(chan struct{})
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.Config.ImportRoot = root
		d.ExportWriter = func(w io.Writer) io.Writer { return blockingWriter{w, release} }
	})
	zURL, uploads, _ := ziplineSource(t, root)
	a := env.Login(t, "admin", "admin-password")
	// An export holds the (serial) runner, so the import waits in the queue.
	if status, b := importReq(t, a, "POST", env.URL+"/api/exports", nil, nil); status != 202 {
		t.Fatalf("export: %d %s", status, b)
	}
	if status, b := importReq(t, a, "POST", env.URL+"/api/admin/imports/zipline", ziplineBody(zURL, uploads, false), nil); status != 202 {
		t.Fatalf("import: %d %s", status, b)
	}
	if err := os.RemoveAll(uploads); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, uploads); err != nil {
		t.Fatal(err)
	}
	close(release)
	env.Jobs.Wait()
	list := importJobs(t, a, env.URL+"/api/admin/imports")
	if len(list) != 1 || list[0].State != "failed" || list[0].Error == nil || *list[0].Error != "The uploads folder must be inside "+root+"." {
		t.Fatalf("jobs: %+v", list)
	}
}

// The import may unpack into the free space minus the reserve, measured when the job runs.
func TestImportVectrGetsFreeSpaceAsRoom(t *testing.T) {
	room := make(chan int64, 1)
	env := testutil.New(t, func(d *httpapi.Deps) {
		d.FreeBytes = func(string) (int64, error) { return 3 << 30, nil }
		d.ImportVectr = func(_ context.Context, _ string, _ int64, _ store.ServerSettings, r int64) (any, error) {
			room <- r
			return nil, nil
		}
	})
	c := env.Login(t, "admin", "admin-password")
	z := []byte("PK-not-really")
	body, _ := json.Marshal(map[string]any{"filename": "x.zip", "size": len(z)})
	status, b := importReq(t, c, "POST", env.URL+"/api/uploads", body, map[string]string{"X-Vectr-Purpose": "import"})
	var m map[string]any
	if status != 201 || json.Unmarshal(b, &m) != nil {
		t.Fatalf("start: %d %s", status, b)
	}
	id := m["id"].(string)
	importReq(t, c, "PUT", env.URL+"/api/uploads/"+id+"/0", z, nil)
	if status, b := importReq(t, c, "POST", env.URL+"/api/uploads/"+id+"/complete", nil, nil); status != 202 {
		t.Fatalf("complete: %d %s", status, b)
	}
	env.Jobs.Wait()
	if got := <-room; got != 2<<30 {
		t.Fatalf("room %d, want %d", got, 2<<30)
	}
}

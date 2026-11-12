// Package testutil builds a throwaway server: its own database, data folder and clock.
package testutil

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/tagged/vectr/internal/config"
	"github.com/tagged/vectr/internal/db"
	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/thumb"
	"github.com/tagged/vectr/internal/vectrimport"
	"github.com/tagged/vectr/internal/zipline"
)

type Env struct {
	URL     string // https; Client trusts the test certificate
	Client  *http.Client
	Store   *store.Store
	Storage *storage.Storage
	Clock   *Clock
	Thumbs  *thumb.Queue
	Jobs    *jobs.Runner
	// AdminToken is the token of the admin user's (admin / admin-password) "Default" uploader.
	AdminToken string
}

// Clock is a settable time source for Deps.Now.
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// New creates database vectr_test_<random> on VECTR_TEST_DATABASE_URL's server, migrates it,
// makes a temp data folder, applies opts to the Deps and starts a server. Cleanup drops it all.
func New(t *testing.T, opts ...func(*httpapi.Deps)) *Env {
	t.Helper()
	ctx := context.Background()
	dbURL := NewDatabase(t)
	pool, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := store.New(pool).SeedSettings(ctx); err != nil {
		t.Fatal(err)
	}

	st, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clock := &Clock{now: time.Now().Truncate(time.Microsecond)} // Postgres keeps microseconds
	deps := httpapi.Deps{
		Store:   store.New(pool),
		Storage: st,
		Config:  config.Config{DatabaseURL: dbURL, DataDir: st.Dir, Listen: ":0", ChunkBytes: 16777216},
		Now:     clock.Now,
	}
	queue := thumb.NewQueue(deps.Store, deps.Storage, 2)
	deps.Thumbs = queue
	// As cmd/vectr wires them.
	deps.ImportVectr = func(ctx context.Context, zipPath string, userID int64, settings store.ServerSettings, room int64) (any, error) {
		return vectrimport.Import(ctx, zipPath, userID, deps.Store, deps.Storage, settings, room)
	}
	deps.ImportZipline = func(ctx context.Context, z httpapi.ZiplineImport) (any, error) {
		return zipline.ImportFrom(ctx, z.DatabaseURL, dbURL, zipline.Options{UploadsDir: z.UploadsDir,
			Store: deps.Store, Storage: deps.Storage, UserID: z.UserID, DryRun: z.DryRun})
	}
	for _, o := range opts {
		o(&deps)
	}
	if deps.Jobs == nil {
		deps.Jobs, err = jobs.New(ctx, deps.Store, deps.Now)
		if err != nil {
			t.Fatal(err)
		}
	}
	hash, err := httpapi.HashPassword("admin-password")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := deps.Store.CreateUser(ctx, "admin", hash, "admin")
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := deps.Store.CreateUploader(ctx, admin.ID, "Default", store.UploaderSettings{})
	if err != nil {
		t.Fatal(err)
	}
	workerCtx, cancel := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); queue.Run(workerCtx) }()
	t.Cleanup(func() { cancel(); <-workerDone })
	srv := httptest.NewUnstartedServer(httpapi.New(deps))
	srv.Listener = httpapi.IdleListener(srv.Listener) // as cmd/vectr wires it
	srv.Config.ConnContext = httpapi.ConnContext
	srv.StartTLS()
	jobDone := make(chan struct{})
	go func() { defer close(jobDone); deps.Jobs.Run(workerCtx) }()
	t.Cleanup(func() { cancel(); <-jobDone })
	t.Cleanup(srv.Close) // registered last, so it runs before the pool and database go away
	return &Env{URL: srv.URL, Client: srv.Client(), Store: deps.Store, Storage: deps.Storage, Clock: clock,
		AdminToken: token, Thumbs: queue, Jobs: deps.Jobs}
}

// NewUser creates a user with password "<username>-password" and returns the token of their
// "Default" uploader.
func (e *Env) NewUser(t *testing.T, username string) string {
	t.Helper()
	ctx := context.Background()
	hash, err := httpapi.HashPassword(username + "-password")
	if err != nil {
		t.Fatal(err)
	}
	u, err := e.Store.CreateUser(ctx, username, hash, "user")
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := e.Store.CreateUploader(ctx, u.ID, "Default", store.UploaderSettings{})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// Upload posts body as multipart field "file" named filename to /api/upload, the way ShareX
// does: Authorization is the bare token (omitted when token is ""), headers are added as given.
func (e *Env) Upload(t *testing.T, token, filename string, body []byte, headers map[string]string) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	w, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(body)
	mw.Close()
	req, err := http.NewRequest(http.MethodPost, e.URL+"/api/upload", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := e.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var reply map[string]any
	if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
		t.Fatalf("upload reply (status %d): %v", res.StatusCode, err)
	}
	return res.StatusCode, reply
}

// NewDatabase creates an empty database vectr_test_<random>, dropped at cleanup, and returns its URL.
func NewDatabase(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	admin := os.Getenv("VECTR_TEST_DATABASE_URL")
	if admin == "" {
		t.Fatal("VECTR_TEST_DATABASE_URL is not set; run tests with bash scripts/test.sh")
	}
	b := make([]byte, 8)
	rand.Read(b)
	name := "vectr_test_" + hex.EncodeToString(b)

	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(ctx, admin)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close(ctx)
		if _, err := c.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})

	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	q := u.Query() // pgx lets these override the path
	q.Del("dbname")
	q.Del("database")
	u.RawQuery = q.Encode()
	return u.String()
}

// Login signs in and returns a client with a cookie jar (the server is TLS, so the Secure
// session cookie is kept) that adds X-Requested-With: vectr to every request.
func (e *Env) Login(t *testing.T, username, password string) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Jar: jar, Transport: xhrTransport{e.Client.Transport}}
	body, _ := json.Marshal(map[string]string{"username": username, "password": password})
	res, err := c.Post(e.URL+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login %s: status %d", username, res.StatusCode)
	}
	return c
}

type xhrTransport struct{ base http.RoundTripper }

func (x xhrTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Requested-With", "vectr")
	return x.base.RoundTrip(r)
}

// Get sends GET URL+path with headers; the body is closed at test cleanup.
func (e *Env) Get(t *testing.T, path string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := e.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

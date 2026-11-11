// Package testutil builds a throwaway server: its own database, data folder and clock.
package testutil

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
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
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

type Env struct {
	URL     string
	Store   *store.Store
	Storage *storage.Storage
	Clock   *Clock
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
	for _, o := range opts {
		o(&deps)
	}
	hash, err := httpapi.HashPassword("admin-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deps.Store.CreateUser(ctx, "admin", hash, "admin"); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(httpapi.New(deps))
	t.Cleanup(srv.Close) // registered last, so it runs before the pool and database go away
	return &Env{URL: srv.URL, Store: deps.Store, Storage: deps.Storage, Clock: clock}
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

// Login signs in and returns a client that sends the session cookie and X-Requested-With: vectr.
// The cookie is Secure, which a cookie jar would not return over the test server's plain http,
// so the client attaches it itself.
func (e *Env) Login(t *testing.T, username, password string) *http.Client {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": username, "password": password})
	res, err := http.Post(e.URL+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("login %s: status %d", username, res.StatusCode)
	}
	for _, c := range res.Cookies() {
		if c.Name == "vectr_session" {
			return &http.Client{Transport: sessionTransport{c}}
		}
	}
	t.Fatal("login set no session cookie")
	return nil
}

type sessionTransport struct{ cookie *http.Cookie }

func (s sessionTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.AddCookie(s.cookie)
	r.Header.Set("X-Requested-With", "vectr")
	return http.DefaultTransport.RoundTrip(r)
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
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

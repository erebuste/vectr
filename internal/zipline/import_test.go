package zipline_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alexedwards/argon2id"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
	"github.com/tagged/vectr/internal/zipline"
)

var (
	pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")
	gifBytes = []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")
	created  = time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
)

type fixture struct {
	env     *testutil.Env
	zURL    string        // admin URL of the Zipline database
	z       *pgxpool.Pool // admin pool, for setting up rows
	uploads string
	userID  int64
}

// setup makes a Vectr test server and a Zipline v4.8.3 database (from testdata) with an empty uploads folder.
func setup(t *testing.T) *fixture {
	t.Helper()
	return setupSchema(t, "zipline-v4.8.3-schema.sql")
}

// setupSchema is setup with the named Zipline schema from testdata.
func setupSchema(t *testing.T, name string) *fixture {
	t.Helper()
	ctx := context.Background()
	env := testutil.New(t)
	zURL := testutil.NewDatabase(t)
	schema, err := os.ReadFile(filepath.Join("testdata", name))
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
	admin, err := env.Store.UserByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{env: env, zURL: zURL, z: z, uploads: t.TempDir(), userID: admin.ID}
}

// addFile inserts a Zipline File row named name, created at created, and writes body to the uploads folder
// (body nil: no file).
func (f *fixture) addFile(t *testing.T, name string, body []byte) {
	t.Helper()
	_, err := f.z.Exec(context.Background(), `INSERT INTO "File" (id, "createdAt", "updatedAt", name, "originalName", size, type)
		VALUES ($1, $2, $2, $1, 'orig-' || $1, $3, 'application/octet-stream')`, name, created, len(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		if err := os.WriteFile(filepath.Join(f.uploads, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *fixture) zexec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.z.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) options(dry bool) zipline.Options {
	return zipline.Options{ZiplineDB: f.z, UploadsDir: f.uploads, Store: f.env.Store, Storage: f.env.Storage,
		UserID: f.userID, DryRun: dry}
}

func (f *fixture) run(t *testing.T, o zipline.Options) zipline.Report {
	t.Helper()
	rep, err := zipline.Import(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func (f *fixture) row(t *testing.T, name string) store.File {
	t.Helper()
	row, err := f.env.Store.FileByName(context.Background(), name)
	if err != nil {
		t.Fatalf("Vectr row %s: %v", name, err)
	}
	return row
}

func wantReport(t *testing.T, got, want zipline.Report) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("report %+v, want %+v", got, want)
	}
}

func TestImportCopiesFileAndKeepsLink(t *testing.T) {
	f := setup(t)
	f.addFile(t, "vdVePSLg.png", pngBytes)
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1, Imported: 1})

	res := f.env.Get(t, "/i/vdVePSLg.png", nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || string(body) != string(pngBytes) {
		t.Fatalf("GET /i/vdVePSLg.png: status %d, %d bytes", res.StatusCode, len(body))
	}
	row := f.row(t, "vdVePSLg.png")
	if !row.CreatedAt.Equal(created) {
		t.Errorf("created_at %v, want %v", row.CreatedAt, created)
	}
	if row.OriginalName != "orig-vdVePSLg.png" || row.Size != int64(len(pngBytes)) || row.Application != nil {
		t.Errorf("row %+v", row)
	}
}

func TestImportIsRepeatable(t *testing.T) {
	f := setup(t)
	f.addFile(t, "a.png", pngBytes)
	f.run(t, f.options(false))
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1, AlreadyPresent: 1})
	var n int
	if err := f.env.Store.Pool.QueryRow(context.Background(), "SELECT count(*) FROM files").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows %d, err %v", n, err)
	}
}

func TestImportPicksUpNewFilesOnSecondRun(t *testing.T) {
	f := setup(t)
	f.addFile(t, "a.png", pngBytes)
	f.run(t, f.options(false))
	f.addFile(t, "b.png", pngBytes)
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 2, Imported: 1, AlreadyPresent: 1})
	f.row(t, "b.png")
}

func TestImportDryRunWritesNothing(t *testing.T) {
	f := setup(t)
	f.addFile(t, "a.png", pngBytes)
	wantReport(t, f.run(t, f.options(true)), zipline.Report{Found: 1, Imported: 1})
	if _, err := f.env.Store.FileByName(context.Background(), "a.png"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("row after dry run: err %v", err)
	}
	for _, dir := range []string{"files", "tmp"} {
		entries, err := os.ReadDir(filepath.Join(f.env.Storage.Dir, dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Name() != "uploads" { // tmp/uploads is part of the layout
				t.Errorf("dry run wrote %s/%s", dir, e.Name())
			}
		}
	}
}

func TestImportMissingSourceFile(t *testing.T) {
	f := setup(t)
	f.addFile(t, "gone.png", nil)
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1,
		Skipped: []zipline.Skip{{Name: "gone.png", Reason: "file missing in the Zipline uploads folder"}}})
	if _, err := f.env.Store.FileByName(context.Background(), "gone.png"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("row for missing file: err %v", err)
	}
}

func TestImportCarriesExpiryAndViewLimit(t *testing.T) {
	f := setup(t)
	f.addFile(t, "a.png", pngBytes)
	deletes := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	f.zexec(t, `UPDATE "File" SET "deletesAt" = $1, "maxViews" = 3, views = 1`, deletes)
	f.run(t, f.options(false))
	row := f.row(t, "a.png")
	if row.ExpiresAt == nil || !row.ExpiresAt.Equal(deletes) || row.MaxViews == nil || *row.MaxViews != 3 || row.Views != 1 {
		t.Fatalf("expires %v max_views %v views %d", row.ExpiresAt, row.MaxViews, row.Views)
	}
}

func TestImportArgon2Password(t *testing.T) {
	f := setup(t)
	f.addFile(t, "a.png", pngBytes)
	// The node "argon2" package's defaults, which Zipline v4.3.2 uses.
	hash, err := argon2id.CreateHash("pw", &argon2id.Params{Memory: 65536, Iterations: 3, Parallelism: 4,
		SaltLength: 16, KeyLength: 32})
	if err != nil {
		t.Fatal(err)
	}
	f.zexec(t, `UPDATE "File" SET password = $1`, hash)
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1, Imported: 1})

	res := f.env.Get(t, "/i/a.png", nil)
	if body, _ := io.ReadAll(res.Body); res.StatusCode != 200 || !strings.Contains(string(body), "<form") {
		t.Fatalf("password page: status %d body %q", res.StatusCode, body)
	}
	c := &http.Client{Transport: f.env.Client.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err = c.PostForm(f.env.URL+"/i/a.png", url.Values{"password": {"pw"}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 303 {
		t.Fatalf("unlock with pw: status %d", res.StatusCode)
	}
}

func TestImportUnknownPasswordForm(t *testing.T) {
	f := setup(t)
	f.addFile(t, "a.png", pngBytes)
	f.zexec(t, `UPDATE "File" SET password = 'plain-or-other'`)
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1,
		Skipped: []zipline.Skip{{Name: "a.png", Reason: "password in a form Vectr cannot check"}}})
	if _, err := f.env.Store.FileByName(context.Background(), "a.png"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("row for unknown password: err %v", err)
	}
}

func TestImportUnsafeName(t *testing.T) {
	f := setup(t)
	f.addFile(t, "..", nil)
	f.addFile(t, "x/y.png", nil)
	f.addFile(t, `x\y.png`, nil)
	rep := f.run(t, f.options(false))
	if rep.Found != 3 || rep.Imported != 0 || len(rep.Skipped) != 3 {
		t.Fatalf("report %+v", rep)
	}
	for _, s := range rep.Skipped {
		if s.Reason != "name is not safe as a file name" {
			t.Errorf("skip %+v", s)
		}
	}
}

// hashDir maps every file name in dir to the SHA-256 of its bytes.
func hashDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	sums := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		sums[e.Name()] = hex.EncodeToString(sum[:])
	}
	return sums
}

func TestImportLeavesZiplineUntouched(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.addFile(t, "a.png", pngBytes)
	f.addFile(t, "b.gif", gifBytes)
	f.addFile(t, "gone.png", nil)

	b := make([]byte, 6)
	rand.Read(b)
	role, pw := "zipline_ro_"+hex.EncodeToString(b), hex.EncodeToString(b)
	dbName := strings.TrimPrefix(mustURL(t, f.zURL).Path, "/")
	f.zexec(t, "CREATE ROLE "+role+" LOGIN PASSWORD '"+pw+"'")
	t.Cleanup(func() {
		// Runs before the database is dropped: release the grants in it, then the cluster-wide role.
		if _, err := f.z.Exec(ctx, "DROP OWNED BY "+role+"; DROP ROLE "+role); err != nil {
			t.Error(err)
		}
	})
	f.zexec(t, "GRANT CONNECT ON DATABASE "+dbName+" TO "+role+"; GRANT USAGE ON SCHEMA public TO "+role+
		"; GRANT SELECT ON ALL TABLES IN SCHEMA public TO "+role)
	u := mustURL(t, f.zURL)
	u.User = url.UserPassword(role, pw)
	ro, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ro.Close)
	if _, err := ro.Exec(ctx, `UPDATE "File" SET views = 1`); err == nil {
		t.Fatal("the read-only role can write; the test proves nothing")
	}

	before := hashDir(t, f.uploads)
	o := f.options(false)
	o.ZiplineDB = ro
	wantReport(t, f.run(t, o), zipline.Report{Found: 3, Imported: 2,
		Skipped: []zipline.Skip{{Name: "gone.png", Reason: "file missing in the Zipline uploads folder"}}})
	if after := hashDir(t, f.uploads); !reflect.DeepEqual(before, after) {
		t.Fatalf("uploads folder changed: %v -> %v", before, after)
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestImportAssignsToChosenUser(t *testing.T) {
	f := setup(t)
	f.env.NewUser(t, "owner")
	owner, err := f.env.Store.UserByName(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	f.zexec(t, `INSERT INTO "User" (id, "updatedAt", username, token) VALUES ('zu1', now(), 'zuser', 'tok')`)
	f.addFile(t, "a.png", pngBytes)
	f.addFile(t, "b.png", pngBytes)
	f.zexec(t, `UPDATE "File" SET "userId" = 'zu1' WHERE name = 'a.png'`)
	o := f.options(false)
	o.UserID = owner.ID
	f.run(t, o)
	for _, name := range []string{"a.png", "b.png"} {
		if row := f.row(t, name); row.UserID != owner.ID {
			t.Errorf("%s user_id %d, want %d", name, row.UserID, owner.ID)
		}
	}
}

// getBytes fetches /i/name and fails unless it serves want.
func (f *fixture) getBytes(t *testing.T, name string, want []byte) {
	t.Helper()
	res := f.env.Get(t, "/i/"+name, nil)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || string(body) != string(want) {
		t.Fatalf("GET /i/%s: status %d, body %q", name, res.StatusCode, body)
	}
}

// A run stopped after placing the bytes but before inserting the row: the rerun imports it.
func TestImportPlacedFileWithoutRow(t *testing.T) {
	f := setup(t)
	f.addFile(t, "a.png", pngBytes)
	if err := os.WriteFile(f.env.Storage.FilePath("a.png"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1, Imported: 1})
	f.getBytes(t, "a.png", pngBytes)
}

// A row whose bytes are gone from Vectr's files folder gets them back from Zipline.
func TestImportRestoresMissingBytes(t *testing.T) {
	f := setup(t)
	f.addFile(t, "a.png", pngBytes)
	f.run(t, f.options(false))
	if err := os.Remove(f.env.Storage.FilePath("a.png")); err != nil {
		t.Fatal(err)
	}
	wantReport(t, f.run(t, f.options(true)), zipline.Report{Found: 1, Imported: 1,
		Notes: []zipline.Note{{Name: "a.png", Text: "restored missing bytes"}}})
	if _, err := os.Stat(f.env.Storage.FilePath("a.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry run restored the bytes: %v", err)
	}
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1, Imported: 1,
		Notes: []zipline.Note{{Name: "a.png", Text: "restored missing bytes"}}})
	f.getBytes(t, "a.png", pngBytes)
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1, AlreadyPresent: 1})
}

func TestImportSymlinkOutsideUploads(t *testing.T) {
	f := setup(t)
	outside := filepath.Join(t.TempDir(), "secret.png")
	if err := os.WriteFile(outside, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	f.addFile(t, "evil.png", nil)
	if err := os.Symlink(outside, filepath.Join(f.uploads, "evil.png")); err != nil {
		t.Fatal(err)
	}
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1,
		Skipped: []zipline.Skip{{Name: "evil.png", Reason: "not a regular file"}}})
	if _, err := os.Lstat(f.env.Storage.FilePath("evil.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published through a symlink: %v", err)
	}
	if _, err := f.env.Store.FileByName(context.Background(), "evil.png"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("row for symlink: %v", err)
	}
}

func TestImportNotesSizeDifference(t *testing.T) {
	f := setup(t)
	f.addFile(t, "a.png", pngBytes)
	f.zexec(t, `UPDATE "File" SET size = 999`)
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1, Imported: 1,
		Notes: []zipline.Note{{Name: "a.png", Text: fmt.Sprintf("size %d bytes, Zipline recorded 999", len(pngBytes))}}})
	if row := f.row(t, "a.png"); row.Size != int64(len(pngBytes)) {
		t.Fatalf("size %d", row.Size)
	}
}

func TestImportRefusesWhileAnotherRuns(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.addFile(t, "a.png", pngBytes)
	other, err := f.env.Store.Pool.Acquire(ctx) // stands in for a running import
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	if _, err := other.Exec(ctx, "SELECT pg_advisory_lock($1)", zipline.LockKey); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		rep, err := zipline.Import(ctx, f.options(dry))
		if err == nil || err.Error() != "Another import is already running." {
			t.Fatalf("dry %v: err %v", dry, err)
		}
		wantReport(t, rep, zipline.Report{})
	}
	if _, err := f.env.Store.FileByName(ctx, "a.png"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("row while locked: %v", err)
	}
	if _, err := os.Lstat(f.env.Storage.FilePath("a.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file while locked: %v", err)
	}
	if _, err := other.Exec(ctx, "SELECT pg_advisory_unlock($1)", zipline.LockKey); err != nil {
		t.Fatal(err)
	}
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1, Imported: 1})
	// The lock is released after the run: another run can take it.
	wantReport(t, f.run(t, f.options(false)), zipline.Report{Found: 1, AlreadyPresent: 1})
}

func TestImportKindComputedByVectr(t *testing.T) {
	f := setup(t)
	f.addFile(t, "a.gif", gifBytes) // Zipline's type column says application/octet-stream
	f.run(t, f.options(false))
	row := f.row(t, "a.gif")
	if row.Kind != "gif" || row.ThumbState != "pending" || row.Mime != "image/gif" {
		t.Fatalf("kind %q thumb_state %q mime %q", row.Kind, row.ThumbState, row.Mime)
	}
}

// An upload that takes the name between the import's check and its placement keeps its bytes.
func TestImportNameTakenDuringImport(t *testing.T) {
	f := setup(t)
	f.addFile(t, "race.png", pngBytes)
	o := f.options(false)
	o.BeforePublish = func(name string) {
		_, err := f.env.Store.InsertFile(context.Background(), store.NewFile{UserID: f.userID, Name: name,
			Mime: "image/gif", Kind: "gif", Size: int64(len(gifBytes))})
		if err == nil {
			err = os.WriteFile(f.env.Storage.FilePath(name), gifBytes, 0o644)
		}
		if err != nil {
			t.Error(err)
		}
	}
	wantReport(t, f.run(t, o), zipline.Report{Found: 1,
		Skipped: []zipline.Skip{{Name: "race.png", Reason: "name was taken during the import"}}})
	f.getBytes(t, "race.png", gifBytes)
	if row := f.row(t, "race.png"); row.Mime != "image/gif" {
		t.Fatalf("row replaced: %+v", row)
	}
}

// v4.3.2 (Prisma) keeps timestamps without a time zone, holding UTC; v4.8.3 (Drizzle) made them
// timestamptz. The same instant must come out of both.
func TestImportReadsBothZiplineSchemas(t *testing.T) {
	for _, schema := range []string{"zipline-v4.3.2-schema.sql", "zipline-v4.8.3-schema.sql"} {
		t.Run(schema, func(t *testing.T) {
			f := setupSchema(t, schema)
			f.addFile(t, "both.txt", []byte("hello"))
			expires := created.Add(48 * time.Hour)
			f.zexec(t, `UPDATE "File" SET "deletesAt" = $1, "maxViews" = 3, views = 1 WHERE name = 'both.txt'`, expires)
			rep := f.run(t, f.options(false))
			if rep.Found != 1 || rep.Imported != 1 {
				t.Fatalf("report %+v", rep)
			}
			row := f.row(t, "both.txt")
			if !row.CreatedAt.Equal(created) {
				t.Errorf("created %v, want %v", row.CreatedAt, created)
			}
			if row.ExpiresAt == nil || !row.ExpiresAt.Equal(expires) {
				t.Errorf("expires %v, want %v", row.ExpiresAt, expires)
			}
		})
	}
}

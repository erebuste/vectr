package janitor_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/janitor"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

func uploadName(t *testing.T, env *testutil.Env, headers map[string]string) string {
	t.Helper()
	status, reply := env.Upload(t, env.AdminToken, "shot.png", []byte("png bytes"), headers)
	name, _ := reply["name"].(string)
	if status != 200 || name == "" {
		t.Fatalf("upload: status %d %v", status, reply)
	}
	return name
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestSweepRemovesDeadFiles(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	expired := uploadName(t, env, map[string]string{"X-Vectr-Expires": "1h"})
	usedUp := uploadName(t, env, map[string]string{"X-Vectr-Max-Views": "1"})
	live := uploadName(t, env, nil)
	if _, err := env.Store.Pool.Exec(ctx, "UPDATE files SET views = 1 WHERE name = $1", usedUp); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{env.Storage.ThumbPath(expired), env.Storage.PreviewPath(expired)} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	removed, err := janitor.Sweep(ctx, env.Store, env.Storage, env.Clock.Now().Add(2*time.Hour))
	if err != nil || removed != 2 {
		t.Fatalf("removed %d, err %v; want 2", removed, err)
	}
	for _, name := range []string{expired, usedUp} {
		if _, err := env.Store.FileByName(ctx, name); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: row still there (%v)", name, err)
		}
		for _, p := range []string{env.Storage.FilePath(name), env.Storage.ThumbPath(name), env.Storage.PreviewPath(name)} {
			if exists(p) {
				t.Errorf("%s still on disk", p)
			}
		}
	}
	if _, err := env.Store.FileByName(ctx, live); err != nil || !exists(env.Storage.FilePath(live)) {
		t.Errorf("live file harmed: %v", err)
	}
}

func TestSweepRemovesStaleUploads(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	admin, err := env.Store.UserByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	now := env.Clock.Now()
	ids := map[string]time.Duration{
		"00000000-0000-0000-0000-000000000001": 25 * time.Hour,
		"00000000-0000-0000-0000-000000000002": time.Hour,
	}
	for id, age := range ids {
		if _, err := env.Store.Pool.Exec(ctx, `INSERT INTO uploads (id, user_id, filename, size, chunk_bytes, created_at)
			VALUES ($1, $2, 'big.mp4', 100, 10, $3)`, id, admin.ID, now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		dir := env.Storage.UploadDir(id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "0"), []byte("piece"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	removed, err := janitor.Sweep(ctx, env.Store, env.Storage, now)
	if err != nil || removed != 1 {
		t.Fatalf("removed %d, err %v; want 1", removed, err)
	}
	for id, age := range ids {
		var n int
		if err := env.Store.Pool.QueryRow(ctx, "SELECT count(*) FROM uploads WHERE id = $1", id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		stale := age > 24*time.Hour
		if (n == 0) != stale || exists(env.Storage.UploadDir(id)) == stale {
			t.Errorf("upload %s (age %v): row count %d, folder exists %v", id, age, n, exists(env.Storage.UploadDir(id)))
		}
	}
}

func writeAged(t *testing.T, path string, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

// Interrupted uploads leave temp files and row-less piece folders behind; only old ones go.
func TestSweepRemovesStrandedTemp(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	now := env.Clock.Now()
	old, fresh := now.Add(-25*time.Hour), now.Add(-23*time.Hour)
	tmp := env.Storage.TmpDir()
	oldTemp, freshTemp := filepath.Join(tmp, "upload-old"), filepath.Join(tmp, "upload-fresh")
	writeAged(t, oldTemp, old)
	writeAged(t, freshTemp, fresh)

	admin, err := env.Store.UserByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	live, err := env.Store.CreateUpload(ctx, admin.ID, "big.mp4", 100, 10, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	orphan, young := env.Storage.UploadDir("00000000-0000-0000-0000-00000000000a"), env.Storage.UploadDir("not-a-uuid")
	for path, at := range map[string]time.Time{env.Storage.UploadDir(live.ID): old, orphan: old, young: fresh} {
		writeAged(t, filepath.Join(path, "0"), at)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(env.Storage.Dir, "stray")
	writeAged(t, outside, old)

	if _, err := janitor.Sweep(ctx, env.Store, env.Storage, now); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{oldTemp: false, orphan: false, freshTemp: true, young: true,
		env.Storage.UploadDir(live.ID): true, outside: true, filepath.Join(tmp, "uploads"): true} {
		if exists(path) != want {
			t.Errorf("%s exists %v, want %v", path, !want, want)
		}
	}
}

// Bytes whose row is gone (a failed remove after delete) are swept once they are old.
func TestSweepOrphansRemovesOldRowlessFiles(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	now := env.Clock.Now()
	live := uploadName(t, env, nil)
	if err := os.Chtimes(env.Storage.FilePath(live), now.Add(-48*time.Hour), now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	oldOrphan, freshOrphan := env.Storage.FilePath("gone.png"), env.Storage.FilePath("placing.png")
	writeAged(t, oldOrphan, now.Add(-25*time.Hour))
	writeAged(t, env.Storage.ThumbPath("gone.png"), now.Add(-25*time.Hour))
	writeAged(t, freshOrphan, now.Add(-time.Hour))

	removed, err := janitor.SweepOrphans(ctx, env.Store, env.Storage, now)
	if err != nil || removed != 1 {
		t.Fatalf("removed %d, err %v; want 1", removed, err)
	}
	for path, want := range map[string]bool{oldOrphan: false, env.Storage.ThumbPath("gone.png"): false,
		freshOrphan: true, env.Storage.FilePath(live): true} {
		if exists(path) != want {
			t.Errorf("%s exists %v, want %v", path, !want, want)
		}
	}
}

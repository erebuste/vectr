package actions_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/actions"
	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
	"github.com/tagged/vectr/internal/thumb"
)

func fixture(t *testing.T, e *testutil.Env, name, kind, body string, size int64) store.File {
	t.Helper()
	u, err := e.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	f, err := e.Store.InsertFile(context.Background(), store.NewFile{UserID: u.ID, Name: name, OriginalName: name, Kind: kind, Mime: "application/octet-stream", Size: size})
	if err != nil {
		t.Fatal(err)
	}
	write(t, e.Storage.FilePath(name), []byte(body))
	return f
}

func write(t *testing.T, path string, body []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
}

func run(t *testing.T, e *testutil.Env, kind, params string) actions.Result {
	t.Helper()
	s := actions.New(e.Store, e.Storage, e.Thumbs, e.Clock.Now)
	r, err := s.Run(context.Background(), store.Job{Kind: kind, Params: json.RawMessage(params)})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("still exists: %s (%v)", path, err)
	}
}

func TestClearZero(t *testing.T) {
	e := testutil.New(t)
	for _, name := range []string{"zero1.txt", "zero2.txt"} {
		fixture(t, e, name, "other", "", 0)
		write(t, e.Storage.ThumbPath(name), []byte("thumb"))
		write(t, e.Storage.PreviewPath(name), []byte("preview"))
	}
	fixture(t, e, "keep.txt", "other", "keep", 4)
	// The recorded size is stale: the bytes on disk are real and must survive.
	fixture(t, e, "stale.txt", "other", "real bytes", 0)
	if n, err := actions.New(e.Store, e.Storage, nil, e.Clock.Now).ZeroCount(context.Background()); err != nil || n != 2 {
		t.Fatalf("preview count %d %v, want 2", n, err)
	}
	r := run(t, e, "clear-zero", "{}")
	if r.Count != 2 || len(r.Items) != 3 || r.Items[2] != "stale.txt: not empty on disk, run Re-check file sizes" {
		t.Fatalf("result: %+v", r)
	}
	if b, err := os.ReadFile(e.Storage.FilePath("stale.txt")); err != nil || string(b) != "real bytes" {
		t.Fatalf("stale.txt: %q %v", b, err)
	}
	if _, err := e.Store.FileByName(context.Background(), "stale.txt"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"zero1.txt", "zero2.txt"} {
		if _, err := e.Store.FileByName(context.Background(), name); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("row remains: %s %v", name, err)
		}
		for _, path := range []string{e.Storage.FilePath(name), e.Storage.ThumbPath(name), e.Storage.PreviewPath(name)} {
			absent(t, path)
		}
	}
	if _, err := os.Stat(e.Storage.FilePath("keep.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.FileByName(context.Background(), "keep.txt"); err != nil {
		t.Fatal(err)
	}
}

// Without thumbnail generation, the other actions still finish (no Backfill on a nil queue).
func TestClearZeroWithoutThumbs(t *testing.T) {
	e := testutil.New(t)
	fixture(t, e, "zero.txt", "other", "", 0)
	r, err := actions.New(e.Store, e.Storage, nil, e.Clock.Now).Run(context.Background(), store.Job{Kind: "clear-zero", Params: json.RawMessage(`{}`)})
	if err != nil || r.Count != 1 {
		t.Fatalf("result: %+v %v", r, err)
	}
}

func TestClearTempKeepsLiveWork(t *testing.T) {
	e := testutil.New(t)
	now := e.Clock.Now()
	u, err := e.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	live, err := e.Store.CreateUpload(context.Background(), u.ID, "live.txt", 20, 10, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	orphan := e.Storage.UploadDir("00000000-0000-0000-0000-000000000001")
	old := filepath.Join(e.Storage.TmpDir(), "old")
	fresh := filepath.Join(e.Storage.TmpDir(), "fresh")
	export := filepath.Join(e.Storage.TmpDir(), "export-1.zip.building")
	exportName := filepath.Join(e.Storage.TmpDir(), "report-export-cache")
	outside := e.Storage.ExportPartialPath(1)
	for _, path := range []string{old, fresh, export, exportName, outside, filepath.Join(orphan, "0"), filepath.Join(e.Storage.UploadDir(live.ID), "0")} {
		write(t, path, []byte("bytes"))
		at := now.Add(-2 * time.Hour)
		if path == fresh {
			at = now.Add(-30 * time.Minute)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{orphan, e.Storage.UploadDir(live.ID)} {
		if err := os.Chtimes(path, now.Add(-2*time.Hour), now.Add(-2*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	r := run(t, e, "clear-temp", "{}")
	if r.Count != 2 || len(r.Items) != 2 {
		t.Fatalf("result: %+v", r)
	}
	absent(t, old)
	absent(t, orphan)
	for _, path := range []string{fresh, export, exportName, outside, e.Storage.UploadDir(live.ID)} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("live work removed: %s: %v", path, err)
		}
	}
}

func TestClearTempSkipsSymlink(t *testing.T) {
	e := testutil.New(t)
	target := filepath.Join(e.Storage.Dir, "private")
	link := filepath.Join(e.Storage.TmpDir(), "link")
	write(t, target, []byte("keep target"))
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(e.Storage.TmpDir(), "orphan")
	write(t, orphan, []byte("remove orphan"))
	// Both the symlink itself and the ordinary file have exceeded the cutoff.
	s := actions.New(e.Store, e.Storage, e.Thumbs, func() time.Time { return time.Now().Add(2 * time.Hour) })
	r, err := s.Run(context.Background(), store.Job{Kind: "clear-temp", Params: json.RawMessage(`{}`)})
	if err != nil || r.Count != 1 || len(r.Items) != 1 || r.Items[0] != "orphan" {
		t.Fatalf("symlink counted as removable: %+v %v", r, err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink removed: %v", err)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "keep target" {
		t.Fatalf("symlink target changed: %q %v", b, err)
	}
	absent(t, orphan)
}

func TestRequerySize(t *testing.T) {
	e := testutil.New(t)
	fixture(t, e, "wrong.txt", "other", "12345", 99)
	fixture(t, e, "missing.txt", "other", "", 1)
	if err := os.Remove(e.Storage.FilePath("missing.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, e.Storage.ThumbPath("missing.txt"), []byte("thumb"))
	write(t, e.Storage.PreviewPath("missing.txt"), []byte("preview"))
	r := run(t, e, "requery-size", `{"deleteMissing":false}`)
	if r.Count != 2 || len(r.Items) != 1 || r.Items[0] != "missing.txt" {
		t.Fatalf("result: %+v", r)
	}
	f, err := e.Store.FileByName(context.Background(), "wrong.txt")
	if err != nil || f.Size != 5 {
		t.Fatalf("size: %+v %v", f, err)
	}
	if _, err := e.Store.FileByName(context.Background(), "missing.txt"); err != nil {
		t.Fatal(err)
	}
	r = run(t, e, "requery-size", `{"deleteMissing":true}`)
	if r.Count != 1 || len(r.Items) != 1 || r.Items[0] != "missing.txt" {
		t.Fatalf("delete result: %+v", r)
	}
	if _, err := e.Store.FileByName(context.Background(), "missing.txt"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing row remains: %v", err)
	}
	absent(t, e.Storage.ThumbPath("missing.txt"))
	absent(t, e.Storage.PreviewPath("missing.txt"))
}

// A redo over more files than the queue's 1024 slots finishes at once; the queue works the
// backlog in the background, and a fresh upload goes ahead of it instead of being dropped.
func TestThumbnailsBulkDoesNotBlock(t *testing.T) {
	e := testutil.New(t)
	ctx := context.Background()
	q := thumb.NewQueue(e.Store, e.Storage, 1)
	u, err := e.Store.UserByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	const bulk = 1100
	for i := range bulk { // no originals: each bulk job fails quickly, which is fine here
		if _, err := e.Store.InsertFile(ctx, store.NewFile{UserID: u.ID, Name: fmt.Sprintf("bulk%d.png", i), OriginalName: "bulk.png", Kind: "image", Mime: "image/png", Size: 1}); err != nil {
			t.Fatal(err)
		}
	}
	s := actions.New(e.Store, e.Storage, q, e.Clock.Now)
	finished := make(chan error, 1)
	go func() {
		r, err := s.Run(ctx, store.Job{Kind: "thumbnails", Params: json.RawMessage(`{"all":true}`)})
		if err == nil && r.Count != bulk {
			err = fmt.Errorf("count %d, want %d", r.Count, bulk)
		}
		finished <- err
	}()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the action waited on the thumbnail queue")
	}
	data, err := os.ReadFile("../thumb/testdata/sample.png")
	if err != nil {
		t.Fatal(err)
	}
	fresh := fixture(t, e, "fresh.png", "image", string(data), int64(len(data)))
	q.Enqueue(fresh.ID)
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); q.Run(runCtx) }()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(10 * time.Second)
	for {
		f, err := e.Store.FileByID(ctx, fresh.ID)
		if err != nil {
			t.Fatal(err)
		}
		if f.ThumbState == "done" {
			break
		}
		if f.ThumbState != "pending" || time.Now().After(deadline) {
			t.Fatalf("fresh upload thumbnail: %q", f.ThumbState)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pending, err := e.Store.PendingThumbs(ctx); err != nil || len(pending) < bulk/2 {
		t.Fatalf("fresh upload waited behind the backlog: %d pending, %v", len(pending), err)
	}
}

func TestThumbnailsMissingVsAll(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "all"}[all], func(t *testing.T) {
			e := testutil.New(t)
			q := thumb.NewQueue(e.Store, e.Storage, 1)
			data, err := os.ReadFile("../thumb/testdata/sample.png")
			if err != nil {
				t.Fatal(err)
			}
			for name, state := range map[string]string{"failed.png": "failed", "pending.png": "pending", "done.png": "done", "lost.png": "done"} {
				f := fixture(t, e, name, "image", string(data), int64(len(data)))
				if err := e.Store.SetThumb(context.Background(), f.ID, state, nil); err != nil {
					t.Fatal(err)
				}
				if name == "done.png" {
					write(t, e.Storage.ThumbPath(name), []byte("old thumbnail"))
				}
			}
			fixture(t, e, "document.txt", "other", "text", 4)
			s := actions.New(e.Store, e.Storage, q, e.Clock.Now)
			r, err := s.Run(context.Background(), store.Job{Kind: "thumbnails", Params: json.RawMessage(map[bool]string{false: `{"all":false}`, true: `{"all":true}`}[all])})
			want := 3
			if all {
				want = 4
			}
			if err != nil || r.Count != want || len(r.Items) != want {
				t.Fatalf("result: %+v %v", r, err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); q.Run(ctx) }()
			t.Cleanup(func() { cancel(); <-done })
			q.Wait()
			for _, name := range []string{"failed.png", "pending.png", "lost.png", "done.png"} {
				f, err := e.Store.FileByName(context.Background(), name)
				if err != nil || f.ThumbState != "done" {
					t.Fatalf("thumbnail: %+v %v", f, err)
				}
				b, err := os.ReadFile(e.Storage.ThumbPath(name))
				if err != nil {
					t.Fatal(err)
				}
				if name == "done.png" && !all && string(b) != "old thumbnail" {
					t.Fatal("existing thumbnail was redone")
				}
				if (name != "done.png" || all) && (len(b) < 2 || b[0] != 0xff || b[1] != 0xd8) {
					t.Fatalf("thumbnail not generated: %s", name)
				}
			}
		})
	}
}

func TestResultLimitAndStreaming(t *testing.T) {
	e := testutil.New(t)
	fixture(t, e, "present", "other", "bytes", 5)
	_, err := e.Store.Pool.Exec(context.Background(), `INSERT INTO files(user_id,name,original_name,mime,kind,size)
		SELECT (SELECT id FROM users WHERE username='admin'), 'missing-'||n, 'missing-'||n, 'text/plain', 'other', 1 FROM generate_series(1,1005) n`)
	if err != nil {
		t.Fatal(err)
	}
	r := run(t, e, "requery-size", `{"deleteMissing":true}`)
	if r.Count != 1005 || len(r.Items) != 1000 || r.Note == "" {
		t.Fatalf("unbounded/incomplete result: count=%d items=%d note=%q", r.Count, len(r.Items), r.Note)
	}
	var n int
	if err := e.Store.Pool.QueryRow(context.Background(), "SELECT count(*) FROM files").Scan(&n); err != nil || n != 1 {
		t.Fatalf("batch skipped rows: %d %v", n, err)
	}
}

func TestRequeryMissingFilesFolderDeletesNothing(t *testing.T) {
	e := testutil.New(t)
	f := fixture(t, e, "missing", "other", "", 1)
	if err := os.RemoveAll(filepath.Dir(e.Storage.FilePath(f.Name))); err != nil {
		t.Fatal(err)
	}
	s := actions.New(e.Store, e.Storage, e.Thumbs, e.Clock.Now)
	r, err := s.Run(context.Background(), store.Job{Kind: "requery-size", Params: json.RawMessage(`{"deleteMissing":true}`)})
	var safe jobs.SafeError
	if !errors.As(err, &safe) || !strings.Contains(safe.Error(), "nothing was deleted") || r.Count != 0 {
		t.Fatalf("missing folder was not safely rejected: %+v %v", r, err)
	}
	if _, err := e.Store.FileByID(context.Background(), f.ID); err != nil {
		t.Fatalf("missing folder caused deletion: %v", err)
	}
}

func TestRequeryEveryFileMissingDeletesNothing(t *testing.T) {
	e := testutil.New(t)
	for _, name := range []string{"missing1", "missing2"} {
		fixture(t, e, name, "other", "", 1)
		if err := os.Remove(e.Storage.FilePath(name)); err != nil {
			t.Fatal(err)
		}
		write(t, e.Storage.ThumbPath(name), []byte("keep thumb"))
	}
	r := run(t, e, "requery-size", `{"deleteMissing":true}`)
	if r.Count != 2 || len(r.Items) != 2 || !strings.Contains(r.Note, "every file was missing") || !strings.Contains(r.Note, "Nothing was deleted") {
		t.Fatalf("missing mass-delete guard: %+v", r)
	}
	for _, name := range []string{"missing1", "missing2"} {
		if _, err := e.Store.FileByName(context.Background(), name); err != nil {
			t.Fatalf("row deleted when every file was missing: %v", err)
		}
		if b, err := os.ReadFile(e.Storage.ThumbPath(name)); err != nil || string(b) != "keep thumb" {
			t.Fatalf("derivative deleted: %q %v", b, err)
		}
	}
}

func TestRequeryUnreadableFilesFolderDeletesNothing(t *testing.T) {
	e := testutil.New(t)
	f := fixture(t, e, "missing", "other", "", 1)
	if err := os.Remove(e.Storage.FilePath(f.Name)); err != nil {
		t.Fatal(err)
	}
	s := actions.New(e.Store, e.Storage, e.Thumbs, e.Clock.Now)
	s.OpenDir = func(path string) (*os.File, error) {
		return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EACCES}
	}
	_, err := s.Run(context.Background(), store.Job{Kind: "requery-size", Params: json.RawMessage(`{"deleteMissing":true}`)})
	var safe jobs.SafeError
	if !errors.As(err, &safe) || !strings.Contains(safe.Error(), "nothing was deleted") {
		t.Fatalf("unreadable folder was not safely rejected: %v", err)
	}
	if _, err := e.Store.FileByID(context.Background(), f.ID); err != nil {
		t.Fatalf("unreadable folder caused deletion: %v", err)
	}
}

func TestClearZeroSkipsNonRegularFile(t *testing.T) {
	e := testutil.New(t)
	f := fixture(t, e, "blocked", "other", "", 0)
	if err := os.Remove(e.Storage.FilePath(f.Name)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.Storage.FilePath(f.Name), "child"), []byte("blocks removal even as root"))
	fixture(t, e, "later", "other", "", 0)
	s := actions.New(e.Store, e.Storage, e.Thumbs, e.Clock.Now)
	r, err := s.Run(context.Background(), store.Job{Kind: "clear-zero", Params: json.RawMessage(`{}`)})
	if err != nil || r.Count != 1 || len(r.Items) != 2 || r.Items[0] != "blocked: not a regular file" || r.Items[1] != "later" {
		t.Fatalf("non-regular entry was not skipped: %+v %v", r, err)
	}
	if _, err := e.Store.FileByID(context.Background(), f.ID); err != nil {
		t.Fatalf("non-regular entry lost its row: %v", err)
	}
	if _, err := e.Store.FileByName(context.Background(), "later"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("later row was not removed: %v", err)
	}
}

func TestUnsafeStoredNamesDoNotEscapeStorage(t *testing.T) {
	for _, kind := range []string{"clear-zero", "requery-size", "thumbnails"} {
		t.Run(kind, func(t *testing.T) {
			e := testutil.New(t)
			u, err := e.Store.UserByName(context.Background(), "admin")
			if err != nil {
				t.Fatal(err)
			}
			_, err = e.Store.InsertFile(context.Background(), store.NewFile{UserID: u.ID, Name: "../outside", OriginalName: "bad", Mime: "image/png", Kind: "image", Size: 0})
			if err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(e.Storage.Dir, "outside")
			write(t, outside, []byte("private"))
			s := actions.New(e.Store, e.Storage, e.Thumbs, e.Clock.Now)
			if kind == "thumbnails" {
				if _, err := s.Run(context.Background(), store.Job{Kind: kind, Params: json.RawMessage(`{}`)}); err == nil {
					t.Fatal("unsafe stored name accepted")
				}
			} else {
				fixture(t, e, "later", "other", map[string]string{"clear-zero": "", "requery-size": "bytes"}[kind], 0)
				r, err := s.Run(context.Background(), store.Job{Kind: kind, Params: json.RawMessage(`{}`)})
				if err != nil || r.Count != 1 || len(r.Items) < 1 || r.Items[0] != "../outside: unsafe stored name" {
					t.Fatalf("unsafe row stopped scan: %+v %v", r, err)
				}
			}
			b, err := os.ReadFile(outside)
			if err != nil || string(b) != "private" {
				t.Fatalf("outside file changed: %s %v", b, err)
			}
		})
	}
}

func TestActionsSkipStatErrors(t *testing.T) {
	for _, kind := range []string{"clear-zero", "requery-size"} {
		for _, statErr := range []error{syscall.EACCES, syscall.EIO} {
			t.Run(kind+"/"+statErr.Error(), func(t *testing.T) {
				e := testutil.New(t)
				bad := fixture(t, e, "unreadable", "other", "private", 0)
				fixture(t, e, "later", "other", map[string]string{"clear-zero": "", "requery-size": "bytes"}[kind], 0)
				s := actions.New(e.Store, e.Storage, e.Thumbs, e.Clock.Now)
				s.Stat = func(path string) (os.FileInfo, error) {
					if path == e.Storage.FilePath(bad.Name) {
						return nil, &os.PathError{Op: "lstat", Path: path, Err: statErr}
					}
					return os.Lstat(path)
				}
				r, err := s.Run(context.Background(), store.Job{Kind: kind, Params: json.RawMessage(`{"deleteMissing":true}`)})
				if err != nil || r.Count != 1 || len(r.Items) < 1 || !strings.HasPrefix(r.Items[0], "unreadable: ") {
					t.Fatalf("stat error stopped scan or counted as missing: %+v %v", r, err)
				}
				if _, err := e.Store.FileByID(context.Background(), bad.ID); err != nil {
					t.Fatalf("unreadable row deleted: %v", err)
				}
				if b, err := os.ReadFile(e.Storage.FilePath(bad.Name)); err != nil || string(b) != "private" {
					t.Fatalf("unreadable bytes deleted: %q %v", b, err)
				}
				later, err := e.Store.FileByName(context.Background(), "later")
				if kind == "clear-zero" && !errors.Is(err, store.ErrNotFound) || kind == "requery-size" && (err != nil || later.Size != 5) {
					t.Fatalf("later row not processed: %+v %v", later, err)
				}
			})
		}
	}
}

func TestRequerySkipsNonRegularFile(t *testing.T) {
	e := testutil.New(t)
	f := fixture(t, e, "directory", "other", "", 0)
	if err := os.Remove(e.Storage.FilePath(f.Name)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(e.Storage.FilePath(f.Name), 0700); err != nil {
		t.Fatal(err)
	}
	fixture(t, e, "later", "other", "bytes", 0)
	r := run(t, e, "requery-size", `{"deleteMissing":true}`)
	if r.Count != 1 || len(r.Items) != 1 || r.Items[0] != "directory: not a regular file" {
		t.Fatalf("non-regular row stopped scan: %+v", r)
	}
	if _, err := e.Store.FileByID(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
}

func TestFailedActionKeepsPartialResult(t *testing.T) {
	e := testutil.New(t)
	removed := fixture(t, e, "removed-first", "other", "", 0)
	blocked := fixture(t, e, "blocked-second", "other", "", 0)
	// A derivative cleanup failure happens after the first row was removed.
	write(t, filepath.Join(e.Storage.ThumbPath(blocked.Name), "child"), []byte("blocks removal"))
	j, err := e.Jobs.Start(context.Background(), "clear-zero", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	j, err = e.Store.JobByID(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	var r actions.Result
	if err := json.Unmarshal(j.Result, &r); err != nil {
		t.Fatal(err)
	}
	if j.State != "failed" || j.Error == nil || *j.Error != "The job failed unexpectedly." || r.Count != 1 || len(r.Items) != 1 || r.Items[0] != removed.Name {
		t.Fatalf("partial progress lost: job=%+v result=%+v", j, r)
	}
	if _, err := e.Store.FileByID(context.Background(), removed.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("first row was not removed: %v", err)
	}
	if _, err := e.Store.FileByID(context.Background(), blocked.ID); err != nil {
		t.Fatalf("failed row no longer retryable: %v", err)
	}
}

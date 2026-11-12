package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/janitor"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

func exportRequest(t *testing.T, c *http.Client, method, endpoint string, status int) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	if res.StatusCode != status {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("%s %s: status %d, want %d; %s", method, endpoint, res.StatusCode, status, b)
	}
	return res
}

func TestExportLifecycle(t *testing.T) {
	e := testutil.New(t)
	f := insertExportFile(t, e, "admin", "private.txt", "protected bytes", nil)
	expires := e.Clock.Now().Add(time.Hour)
	if _, err := e.Store.Pool.Exec(context.Background(), `UPDATE files SET expires_at=$2, max_views=9, views=3, password_hash='hash', keep_name=true WHERE id=$1`, f.ID, expires); err != nil {
		t.Fatal(err)
	}
	c := e.Login(t, "admin", "admin-password")
	res := exportRequest(t, c, "POST", e.URL+"/api/exports", http.StatusAccepted)
	var job store.Job
	if err := json.NewDecoder(res.Body).Decode(&job); err != nil {
		t.Fatal(err)
	}
	if job.State != "queued" || job.Kind != "export" {
		t.Fatalf("job: %v", job)
	}
	e.Jobs.Wait()
	res = exportRequest(t, c, "GET", e.URL+"/api/exports", http.StatusOK)
	var listed []store.Job
	if err := json.NewDecoder(res.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != job.ID || listed[0].State != "done" || listed[0].Size == nil || *listed[0].Size < 1 || listed[0].FinishedAt == nil {
		t.Fatalf("listed: %+v", listed)
	}
	endpoint := fmt.Sprintf("%s/api/exports/%d", e.URL, job.ID)
	r := exportRequest(t, c, "GET", endpoint+"/download", http.StatusOK)
	disposition, params, err := mime.ParseMediaType(r.Header.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != "vectr-export-admin-"+e.Clock.Now().UTC().Format("2006-01-02")+".zip" {
		t.Fatalf("disposition: %v %v %v", disposition, params, err)
	}
	r.Body.Close()
	_, entries := readExport(t, c, endpoint+"/download")
	if string(entries["files/private.txt"]) != "protected bytes" {
		t.Fatalf("entries: %v", entries)
	}
	var metadata []map[string]any
	if err := json.Unmarshal(entries["files.json"], &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata) != 1 || metadata[0]["maxViews"] != float64(9) || metadata[0]["views"] != float64(3) || metadata[0]["passwordHash"] != "hash" || metadata[0]["keepName"] != true {
		t.Fatalf("protections: %v", metadata)
	}
	got, err := time.Parse(time.RFC3339Nano, metadata[0]["expiresAt"].(string))
	if err != nil || !got.Equal(expires) {
		t.Fatalf("expiry: %v %v", got, err)
	}
	path := filepath.Join(e.Storage.Dir, "exports", fmt.Sprintf("%d.zip", job.ID))
	info, err := os.Stat(path)
	if err != nil || info.Size() != *listed[0].Size {
		t.Fatalf("file size: %v %v", info, err)
	}
	exportRequest(t, c, "DELETE", endpoint, http.StatusNoContent)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("export bytes remain: %v", err)
	}
	if _, err := e.Store.JobByID(context.Background(), job.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("row remains: %v", err)
	}
}

type failingExportWriter struct{ err error }

func (w failingExportWriter) Write([]byte) (int, error) { return 0, w.err }

func TestExportDiskFull(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"disk_full", &os.PathError{Op: "write", Path: "private-path", Err: syscall.ENOSPC}, "The server is out of disk space."},
		{"write_failure", errors.New("injected I/O failure"), "Could not write the export."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := testutil.New(t, func(d *httpapi.Deps) {
				d.Logger = log.New(io.Discard, "", 0)
				d.ExportWriter = func(io.Writer) io.Writer { return failingExportWriter{tc.err} }
			})
			c := e.Login(t, "admin", "admin-password")
			res := exportRequest(t, c, "POST", e.URL+"/api/exports", http.StatusAccepted)
			var j store.Job
			if err := json.NewDecoder(res.Body).Decode(&j); err != nil {
				t.Fatal(err)
			}
			e.Jobs.Wait()
			j, err := e.Store.JobByID(context.Background(), j.ID)
			if err != nil || j.State != "failed" || j.Error == nil || *j.Error != tc.want || j.FinishedAt == nil {
				t.Fatalf("failed job: %+v, %v", j, err)
			}
			entries, err := os.ReadDir(filepath.Join(e.Storage.Dir, "exports"))
			if err != nil || len(entries) != 0 {
				t.Fatalf("partial files: %v %v", entries, err)
			}
			exportRequest(t, c, "GET", fmt.Sprintf("%s/api/exports/%d/download", e.URL, j.ID), http.StatusNotFound)
		})
	}
}

func TestExportPanicRemovesPartial(t *testing.T) {
	e := testutil.New(t, func(d *httpapi.Deps) {
		d.ExportWriter = func(io.Writer) io.Writer { panic("injected handler failure") }
	})
	c := e.Login(t, "admin", "admin-password")
	res := exportRequest(t, c, "POST", e.URL+"/api/exports", http.StatusAccepted)
	var j store.Job
	if err := json.NewDecoder(res.Body).Decode(&j); err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	j, err := e.Store.JobByID(context.Background(), j.ID)
	if err != nil || j.State != "failed" || j.Error == nil || *j.Error != "The job failed unexpectedly." {
		t.Fatalf("panic outcome: %+v %v", j, err)
	}
	entries, err := os.ReadDir(filepath.Join(e.Storage.Dir, "exports"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("panic left partials: %v %v", entries, err)
	}
}

func TestExportRenameFailureRemovesPartial(t *testing.T) {
	e := testutil.New(t, func(d *httpapi.Deps) {
		d.Logger = log.New(io.Discard, "", 0)
		d.Rename = func(string, string) error { return syscall.ENOSPC }
	})
	c := e.Login(t, "admin", "admin-password")
	res := exportRequest(t, c, "POST", e.URL+"/api/exports", http.StatusAccepted)
	var j store.Job
	if err := json.NewDecoder(res.Body).Decode(&j); err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	j, err := e.Store.JobByID(context.Background(), j.ID)
	if err != nil || j.State != "failed" || j.Error == nil || *j.Error != "The server is out of disk space." {
		t.Fatalf("rename outcome: %+v %v", j, err)
	}
	entries, err := os.ReadDir(filepath.Join(e.Storage.Dir, "exports"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("rename left partials: %v %v", entries, err)
	}
}

func TestExportExpiresAfter7Days(t *testing.T) {
	e := testutil.New(t)
	c := e.Login(t, "admin", "admin-password")
	res := exportRequest(t, c, "POST", e.URL+"/api/exports", http.StatusAccepted)
	var j store.Job
	if err := json.NewDecoder(res.Body).Decode(&j); err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	ctx := context.Background()
	var failedID, actionID int64
	if err := e.Store.Pool.QueryRow(ctx, `INSERT INTO jobs(kind,state,finished_at) VALUES('export','failed',$1) RETURNING id`, e.Clock.Now().Add(-time.Hour)).Scan(&failedID); err != nil {
		t.Fatal(err)
	}
	failedPartial := filepath.Join(e.Storage.Dir, "exports", fmt.Sprintf("%d.zip.building", failedID))
	if err := os.WriteFile(failedPartial, []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.Pool.QueryRow(ctx, `INSERT INTO jobs(kind,state,finished_at) VALUES('action','done',$1) RETURNING id`, e.Clock.Now().Add(-8*24*time.Hour)).Scan(&actionID); err != nil {
		t.Fatal(err)
	}
	if _, err := janitor.Sweep(ctx, e.Store, e.Storage, e.Clock.Now().Add(7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.JobByID(ctx, j.ID); err != nil {
		t.Fatalf("deleted at boundary: %v", err)
	}
	if _, err := e.Store.JobByID(ctx, failedID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired failed job remains: %v", err)
	}
	if _, err := os.Stat(failedPartial); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired partial remains: %v", err)
	}
	if _, err := e.Store.JobByID(ctx, actionID); err != nil {
		t.Fatalf("janitor deleted another job kind: %v", err)
	}
	if _, err := janitor.Sweep(ctx, e.Store, e.Storage, e.Clock.Now().Add(7*24*time.Hour+time.Microsecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.JobByID(ctx, j.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expired row remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.Storage.Dir, "exports", fmt.Sprintf("%d.zip", j.ID))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired bytes remain: %v", err)
	}
}

func TestExportDeletedUserBytesExpire(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "alice")
	c := e.Login(t, "alice", "alice-password")
	res := exportRequest(t, c, "POST", e.URL+"/api/exports", http.StatusAccepted)
	var j store.Job
	if err := json.NewDecoder(res.Body).Decode(&j); err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	ctx := context.Background()
	path := filepath.Join(e.Storage.Dir, "exports", fmt.Sprintf("%d.zip", j.ID))
	if _, err := janitor.SweepOrphans(ctx, e.Store, e.Storage, e.Clock.Now().Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("orphan sweep removed an export with a job row: %v", err)
	}
	if _, err := e.Store.DeleteUser(ctx, *j.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := janitor.SweepOrphans(ctx, e.Store, e.Storage, e.Clock.Now().Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted user's old export remains: %v", err)
	}
}

func TestExportOtherUser404(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "alice")
	alice := e.Login(t, "alice", "alice-password")
	admin := e.Login(t, "admin", "admin-password")
	res := exportRequest(t, alice, "POST", e.URL+"/api/exports", http.StatusAccepted)
	var j store.Job
	if err := json.NewDecoder(res.Body).Decode(&j); err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	endpoint := fmt.Sprintf("%s/api/exports/%d", e.URL, j.ID)
	exportRequest(t, admin, "GET", endpoint+"/download", http.StatusNotFound)
	exportRequest(t, admin, "DELETE", endpoint, http.StatusNotFound)
	res = exportRequest(t, admin, "GET", e.URL+"/api/exports", http.StatusOK)
	var list []store.Job
	if err := json.NewDecoder(res.Body).Decode(&list); err != nil || len(list) != 0 {
		t.Fatalf("other user's exports listed: %v %v", list, err)
	}
	for _, id := range []string{"0", "-1", "bogus", "9223372036854775808"} {
		exportRequest(t, alice, "DELETE", e.URL+"/api/exports/"+id, http.StatusNotFound)
	}
}

func TestExportSessionAndXHRRequired(t *testing.T) {
	e := testutil.New(t)
	exportRequest(t, e.Client, "POST", e.URL+"/api/exports", http.StatusUnauthorized)
	c := e.Login(t, "admin", "admin-password")
	noXHR := &http.Client{Jar: c.Jar, Transport: e.Client.Transport}
	exportRequest(t, noXHR, "POST", e.URL+"/api/exports", http.StatusForbidden)
	exportRequest(t, noXHR, "DELETE", e.URL+"/api/exports/1", http.StatusForbidden)
	exportRequest(t, &http.Client{Transport: tokenTransport{e.Client.Transport, e.AdminToken}}, "GET", e.URL+"/api/exports", http.StatusUnauthorized)
}

func TestExportUsesInjectedClock(t *testing.T) {
	now := time.Date(2025, 2, 3, 4, 5, 6, 0, time.UTC)
	e := testutil.New(t, func(d *httpapi.Deps) { d.Now = func() time.Time { return now } })
	c := e.Login(t, "admin", "admin-password")
	res := exportRequest(t, c, "POST", e.URL+"/api/exports", http.StatusAccepted)
	var j store.Job
	if err := json.NewDecoder(res.Body).Decode(&j); err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	j, err := e.Store.JobByID(context.Background(), j.ID)
	if err != nil || !j.CreatedAt.Equal(now) || j.FinishedAt == nil || !j.FinishedAt.Equal(now) {
		t.Fatalf("export ignored injected clock: %+v %v", j, err)
	}
}

func TestExportRunningCannotDeleteOrDownload(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	e := testutil.New(t, func(d *httpapi.Deps) {
		d.ExportWriter = func(w io.Writer) io.Writer { close(entered); <-release; return w }
	})
	// Release before Env cleanup, even if an assertion fails.
	t.Cleanup(func() { close(release); e.Jobs.Wait() })
	c := e.Login(t, "admin", "admin-password")
	res := exportRequest(t, c, "POST", e.URL+"/api/exports", http.StatusAccepted)
	var j store.Job
	if err := json.NewDecoder(res.Body).Decode(&j); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	endpoint := fmt.Sprintf("%s/api/exports/%d", e.URL, j.ID)
	res = exportRequest(t, c, "POST", e.URL+"/api/exports", http.StatusConflict)
	b, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(b), "An export is already running.") {
		t.Fatalf("busy: %s", b)
	}
	res = exportRequest(t, c, "DELETE", endpoint, http.StatusConflict)
	b, _ = io.ReadAll(res.Body)
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") || !strings.Contains(string(b), `"error":"An export is still running."`) {
		t.Fatalf("delete: %s %s", res.Header.Get("Content-Type"), b)
	}
	exportRequest(t, c, "GET", endpoint+"/download", http.StatusNotFound)
	partial := filepath.Join(e.Storage.Dir, "exports", fmt.Sprintf("%d.zip.building", j.ID))
	if _, err := os.Stat(partial); err != nil {
		t.Fatalf("building export must be outside tmp: %v", err)
	}
	if _, err := janitor.Sweep(context.Background(), e.Store, e.Storage, e.Clock.Now().Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := janitor.SweepOrphans(context.Background(), e.Store, e.Storage, e.Clock.Now().Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(partial); err != nil {
		t.Fatalf("janitor deleted active export: %v", err)
	}
	active, err := e.Store.JobByID(context.Background(), j.ID)
	if err != nil || active.State != "running" {
		t.Fatalf("janitor changed active export: %+v %v", active, err)
	}
}

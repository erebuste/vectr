package httpapi_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

func insertExportFile(t *testing.T, e *testutil.Env, user, name, body string, app *string) store.File {
	t.Helper()
	u, err := e.Store.UserByName(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 5, 1, 2, 4, 123456000, time.FixedZone("fixture", 3*60*60))
	f, err := e.Store.InsertFile(context.Background(), store.NewFile{UserID: u.ID, Name: name,
		OriginalName: "original " + name, Mime: "text/plain", Kind: "text", Size: int64(len(body)), Application: app, CreatedAt: &at})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.Storage.FilePath(name), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return f
}

func readExport(t *testing.T, c *http.Client, endpoint string) (*zip.Reader, map[string][]byte) {
	t.Helper()
	r := getAs(t, c, endpoint, http.StatusOK)
	if r.Header.Get("Content-Type") != "application/zip" || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("export headers: %v", r.Header)
	}
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	entries := make(map[string][]byte)
	for _, f := range zr.File {
		if _, exists := entries[f.Name]; exists {
			t.Fatalf("duplicate ZIP entry %q", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		closeErr := rc.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("read ZIP entry: %v, close: %v", err, closeErr)
		}
		entries[f.Name] = data
		if strings.HasPrefix(f.Name, "files/") {
			if f.Method != zip.Store || !f.Modified.Equal(time.Date(2026, 10, 4, 22, 2, 4, 0, time.UTC)) {
				t.Fatalf("entry %s method=%d modified=%s", f.Name, f.Method, f.Modified)
			}
		}
	}
	if len(zr.File) == 0 || zr.File[len(zr.File)-1].Name != "files.json" {
		t.Fatal("files.json must be the last entry")
	}
	return zr, entries
}

func TestExportContainsOwnFilesOnly(t *testing.T) {
	e := testutil.New(t)
	e.NewUser(t, "alice")
	e.NewUser(t, "bob")
	app := "ShareX"
	insertExportFile(t, e, "alice", "first.txt", "hello", &app)
	insertExportFile(t, e, "alice", "second.txt", "world\x00", nil)
	insertExportFile(t, e, "bob", "private.txt", "secret", nil)
	_, entries := readExport(t, e.Login(t, "alice", "alice-password"), e.URL+"/api/export?user_id=3")
	if len(entries) != 3 || string(entries["files/first.txt"]) != "hello" || string(entries["files/second.txt"]) != "world\x00" {
		t.Fatalf("entries %v", entries)
	}
	var metadata []map[string]any
	if err := json.Unmarshal(entries["files.json"], &metadata); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"name": "first.txt", "originalName": "original first.txt", "mime": "text/plain", "size": float64(5), "createdAt": "2026-10-04T22:02:04Z", "application": "ShareX", "expiresAt": nil, "maxViews": nil, "views": float64(0), "passwordHash": nil, "keepName": false},
		{"name": "second.txt", "originalName": "original second.txt", "mime": "text/plain", "size": float64(6), "createdAt": "2026-10-04T22:02:04Z", "application": nil, "expiresAt": nil, "maxViews": nil, "views": float64(0), "passwordHash": nil, "keepName": false},
	}
	if !reflect.DeepEqual(metadata, want) {
		t.Fatalf("metadata %v, want %v", metadata, want)
	}
	// Even an administrator's personal export cannot include other users' files.
	_, entries = readExport(t, e.Login(t, "admin", "admin-password"), e.URL+"/api/export")
	if len(entries) != 1 || strings.TrimSpace(string(entries["files.json"])) != "[]" {
		t.Fatalf("admin export %v", entries)
	}
}

func TestExportEmptyAccount(t *testing.T) {
	e := testutil.New(t)
	_, entries := readExport(t, e.Login(t, "admin", "admin-password"), e.URL+"/api/export")
	if len(entries) != 1 || strings.TrimSpace(string(entries["files.json"])) != "[]" {
		t.Fatalf("empty export %v", entries)
	}
}

func TestExportIncludesFilesBeyondListLimit(t *testing.T) {
	e := testutil.New(t)
	for i := 0; i < 201; i++ {
		insertExportFile(t, e, "admin", fmt.Sprintf("file%03d.txt", i), "x", nil)
	}
	_, entries := readExport(t, e.Login(t, "admin", "admin-password"), e.URL+"/api/export")
	var metadata []map[string]any
	if err := json.Unmarshal(entries["files.json"], &metadata); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 202 || len(metadata) != 201 || string(entries["files/file200.txt"]) != "x" {
		t.Fatalf("export omitted files: %d entries, %d metadata rows", len(entries), len(metadata))
	}
}

func TestExportMissingFileOnDisk(t *testing.T) {
	e := testutil.New(t)
	insertExportFile(t, e, "admin", "present.txt", "here", nil)
	f := insertExportFile(t, e, "admin", "missing.txt", "gone", nil)
	if err := os.Remove(e.Storage.FilePath(f.Name)); err != nil {
		t.Fatal(err)
	}
	_, entries := readExport(t, e.Login(t, "admin", "admin-password"), e.URL+"/api/export")
	if len(entries) != 2 || string(entries["files/present.txt"]) != "here" {
		t.Fatalf("entries %v", entries)
	}
	var metadata []map[string]any
	if err := json.Unmarshal(entries["files.json"], &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata) != 2 || metadata[1]["name"] != "missing.txt" || metadata[1]["missing"] != true {
		t.Fatalf("missing metadata %v", metadata)
	}
	if _, exists := metadata[0]["missing"]; exists {
		t.Fatalf("present file has missing flag: %v", metadata[0])
	}
}

func TestExportFilename(t *testing.T) {
	now := time.Date(2026, 11, 12, 1, 30, 0, 0, time.FixedZone("fixture", 2*60*60))
	e := testutil.New(t, func(d *httpapi.Deps) { d.Now = func() time.Time { return now } })
	e.NewUser(t, "Alice_1-test")
	r := getAs(t, e.Login(t, "Alice_1-test", "Alice_1-test-password"), e.URL+"/api/export", http.StatusOK)
	disposition, params, err := mime.ParseMediaType(r.Header.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != "vectr-export-Alice_1-test-2026-11-11.zip" {
		t.Fatalf("Content-Disposition = %q (%v)", r.Header.Get("Content-Disposition"), err)
	}
	if _, err := io.Copy(io.Discard, r.Body); err != nil {
		t.Fatal(err)
	}
}

func TestExportSessionRequired(t *testing.T) {
	e := testutil.New(t)
	getAs(t, e.Client, e.URL+"/api/export", http.StatusUnauthorized)
	getAs(t, &http.Client{Transport: tokenTransport{e.Client.Transport, e.AdminToken}}, e.URL+"/api/export", http.StatusUnauthorized)
}

func TestExportReadErrorAborts(t *testing.T) {
	var logs bytes.Buffer
	e := testutil.New(t, func(d *httpapi.Deps) { d.Logger = log.New(&logs, "", 0) })
	// Enough bytes to reach the client before the next file fails: this also
	// proves the archive is streamed before all input files have been read.
	insertExportFile(t, e, "admin", "first.txt", strings.Repeat("x", 64<<10), nil)
	f := insertExportFile(t, e, "admin", "unreadable.txt", "x", nil)
	if err := os.Remove(e.Storage.FilePath(f.Name)); err != nil {
		t.Fatal(err)
	}
	// A directory opens successfully but fails on read, including as container root.
	if err := os.Mkdir(e.Storage.FilePath(f.Name), 0700); err != nil {
		t.Fatal(err)
	}
	c := e.Login(t, "admin", "admin-password")
	r := getAs(t, c, e.URL+"/api/export", http.StatusOK)
	b, readErr := io.ReadAll(r.Body)
	if _, zipErr := zip.NewReader(bytes.NewReader(b), int64(len(b))); zipErr == nil || readErr == nil {
		t.Fatalf("read failure did not abort: read=%v ZIP=%v", readErr, zipErr)
	}
	if !strings.Contains(logs.String(), "export") {
		t.Fatalf("read error not logged: %q", logs.String())
	}
}

// Zipline import keeps names with ':' (legal in a ZIP); names that could escape files/ are skipped,
// listed in files.json, and never abort the export.
func TestExportSkipsUnsafeStoredNames(t *testing.T) {
	e := testutil.New(t)
	insertExportFile(t, e, "admin", "shot 12:30.png", "colon", nil)
	for _, name := range []string{"../outside", `a\b`, ".."} {
		insertStatsFile(t, e, "admin", name, 1)
	}
	_, entries := readExport(t, e.Login(t, "admin", "admin-password"), e.URL+"/api/export")
	if len(entries) != 2 || string(entries["files/shot 12:30.png"]) != "colon" {
		t.Fatalf("entries %v", entries)
	}
	var metadata []map[string]any
	if err := json.Unmarshal(entries["files.json"], &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata) != 4 {
		t.Fatalf("metadata %v", metadata)
	}
	for _, m := range metadata {
		if m["name"] == "shot 12:30.png" {
			if _, exists := m["missing"]; exists {
				t.Fatalf("colon name marked missing: %v", m)
			}
			continue
		}
		if m["missing"] != true || m["skipped"] != "name is not safe in a zip" {
			t.Fatalf("unsafe name not skipped: %v", m)
		}
	}
}

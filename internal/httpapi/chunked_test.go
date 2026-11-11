package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/janitor"
	"github.com/tagged/vectr/internal/testutil"
)

func splitEnv(t *testing.T, opts ...func(*httpapi.Deps)) *testutil.Env {
	return testutil.New(t, append([]func(*httpapi.Deps){func(d *httpapi.Deps) { d.Config.ChunkBytes = 4 }}, opts...)...)
}

// call sends method path with body and the upload token; the reply is decoded when there is one.
func call(t *testing.T, env *testutil.Env, token, method, path string, body []byte, headers map[string]string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, env.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := env.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode, decode(t, res)
}

func startSplit(t *testing.T, env *testutil.Env, token, filename string, size int, headers map[string]string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"filename": filename, "size": size})
	status, reply := call(t, env, token, "POST", "/api/uploads", body, headers)
	if status != 201 || reply["chunkBytes"] != float64(4) {
		t.Fatalf("start: %d %v", status, reply)
	}
	return reply["id"].(string)
}

func putPiece(t *testing.T, env *testutil.Env, id string, index int, piece string) (int, map[string]any) {
	t.Helper()
	return call(t, env, env.AdminToken, "PUT", fmt.Sprintf("/api/uploads/%s/%d", id, index), []byte(piece), nil)
}

func mustPut(t *testing.T, env *testutil.Env, id string, index int, piece string) {
	t.Helper()
	if status, reply := putPiece(t, env, id, index, piece); status != 204 {
		t.Fatalf("piece %d: %d %v", index, status, reply)
	}
}

func complete(t *testing.T, env *testutil.Env, id string) (int, map[string]any) {
	t.Helper()
	return call(t, env, env.AdminToken, "POST", "/api/uploads/"+id+"/complete", nil, nil)
}

// served fetches the finished file's bytes through its link.
func served(t *testing.T, env *testutil.Env, reply map[string]any) string {
	t.Helper()
	res := env.Get(t, "/i/"+nameOf(t, reply), nil)
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("GET link: %d %s", res.StatusCode, b)
	}
	return string(b)
}

func countUploads(t *testing.T, env *testutil.Env) int {
	t.Helper()
	var n int
	if err := env.Store.Pool.QueryRow(context.Background(), "SELECT count(*) FROM uploads").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSplitUploadRoundTrip(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 10, nil)
	mustPut(t, env, id, 0, "abcd")
	mustPut(t, env, id, 1, "efgh")
	mustPut(t, env, id, 2, "ij")
	status, reply := complete(t, env, id)
	if status != 200 || !strings.HasPrefix(reply["url"].(string), "https://i.tagged.icu/i/") {
		t.Fatalf("complete: %d %v", status, reply)
	}
	if got := served(t, env, reply); got != "abcdefghij" {
		t.Fatalf("served %q", got)
	}
	if f := fileRow(t, env, nameOf(t, reply)); f.OriginalName != "big.txt" || f.Size != 10 {
		t.Fatalf("row %+v", f)
	}
	u, err := env.Store.UploadByID(context.Background(), id) // kept for retries; the janitor removes it
	if err != nil || u.FileName == nil || *u.FileName != nameOf(t, reply) {
		t.Fatalf("uploads row %+v %v", u, err)
	}
	if _, err := os.Stat(env.Storage.UploadDir(id)); !os.IsNotExist(err) {
		t.Fatalf("upload folder left behind: %v", err)
	}
	assertTmpEmpty(t, env)
}

func TestSplitUploadCompleteTwice(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 2, nil)
	mustPut(t, env, id, 0, "ab")
	status1, reply1 := complete(t, env, id)
	status2, reply2 := complete(t, env, id)
	if status1 != 200 || status2 != 200 || reply1["url"] != reply2["url"] || reply1["name"] != reply2["name"] {
		t.Fatalf("got %d %v then %d %v", status1, reply1, status2, reply2)
	}
	if countFiles(t, env) != 1 {
		t.Fatalf("%d files rows, want 1", countFiles(t, env))
	}

	status, reply := call(t, env, env.AdminToken, "GET", "/api/uploads/"+id, nil, nil)
	done, _ := reply["done"].(map[string]any)
	if status != 200 || fmt.Sprint(reply["received"]) != "[]" || done["url"] != reply1["url"] || done["name"] != reply1["name"] {
		t.Fatalf("GET after complete: %d %v", status, reply)
	}
	status, reply = putPiece(t, env, id, 0, "ab")
	wantRefusal(t, status, reply, 409, "This upload is already finished.")

	// Once the finished file is deleted, a retry has nothing to return.
	f := fileRow(t, env, nameOf(t, reply1))
	if err := env.Store.DeleteFile(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	status, reply = complete(t, env, id)
	wantRefusal(t, status, reply, 404, "Upload not found.")
}

func TestSplitUploadTooManyPieces(t *testing.T) {
	env := splitEnv(t)
	body := []byte(`{"filename":"big.bin","size":400004}`) // 100001 pieces of 4 bytes
	status, reply := call(t, env, env.AdminToken, "POST", "/api/uploads", body, nil)
	wantRefusal(t, status, reply, 400, "This file needs too many pieces. Ask the admin to raise VECTR_CHUNK_BYTES.")
	if countUploads(t, env) != 0 {
		t.Fatal("an uploads row was written")
	}
	startSplit(t, env, env.AdminToken, "big.bin", 400000, nil) // exactly 100000 is fine
}

// The piece count must not overflow when chunkBytes is near MaxInt64.
func TestSplitUploadHugeChunk(t *testing.T) {
	env := testutil.New(t, func(d *httpapi.Deps) { d.Config.ChunkBytes = math.MaxInt64 })
	body, _ := json.Marshal(map[string]any{"filename": "a.txt", "size": 2})
	status, reply := call(t, env, env.AdminToken, "POST", "/api/uploads", body, nil)
	if status != 201 {
		t.Fatalf("start: %d %v", status, reply)
	}
	id := reply["id"].(string)
	if status, reply := putPiece(t, env, id, 1, "ab"); status != 400 {
		t.Fatalf("piece 1 of a one-piece upload: %d %v", status, reply)
	}
	mustPut(t, env, id, 0, "ab")
	if status, reply := complete(t, env, id); status != 200 || served(t, env, reply) != "ab" {
		t.Fatalf("complete: %d %v", status, reply)
	}
}

// A folder that could not be removed at complete is removed by the janitor's sweep.
func TestSplitUploadLeftoverFolderSwept(t *testing.T) {
	env := splitEnv(t, func(d *httpapi.Deps) {
		d.RemoveAll = func(string) error { return errors.New("boom") }
	})
	id := startSplit(t, env, env.AdminToken, "big.txt", 2, nil)
	mustPut(t, env, id, 0, "ab")
	if status, reply := complete(t, env, id); status != 200 {
		t.Fatalf("complete: %d %v", status, reply)
	}
	if countUploads(t, env) != 1 {
		t.Fatal("uploads row gone")
	}
	if _, err := os.Stat(env.Storage.UploadDir(id)); err != nil {
		t.Fatalf("folder should still be there: %v", err)
	}
	if _, err := janitor.Sweep(context.Background(), env.Store, env.Storage, time.Now().Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(env.Storage.UploadDir(id)); !os.IsNotExist(err) {
		t.Fatalf("folder survived the sweep: %v", err)
	}
	if countUploads(t, env) != 0 {
		t.Fatal("uploads row survived the sweep")
	}
	if countFiles(t, env) != 1 {
		t.Fatal("the finished file was swept")
	}
}

func TestSplitUploadResume(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 10, nil)
	mustPut(t, env, id, 0, "abcd")
	mustPut(t, env, id, 2, "ij")
	status, reply := call(t, env, env.AdminToken, "GET", "/api/uploads/"+id, nil, nil)
	if status != 200 || fmt.Sprint(reply["received"]) != "[0 2]" || reply["chunkBytes"] != float64(4) {
		t.Fatalf("GET: %d %v", status, reply)
	}
	status, reply = complete(t, env, id)
	if status != 409 || reply["error"] != "Pieces are missing." || fmt.Sprint(reply["missing"]) != "[1]" {
		t.Fatalf("complete: %d %v", status, reply)
	}
	mustPut(t, env, id, 1, "efgh")
	status, reply = complete(t, env, id)
	if status != 200 || served(t, env, reply) != "abcdefghij" {
		t.Fatalf("complete: %d %v", status, reply)
	}
}

func TestSplitUploadNothingReceived(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 10, nil)
	status, reply := call(t, env, env.AdminToken, "GET", "/api/uploads/"+id, nil, nil)
	if status != 200 || fmt.Sprint(reply["received"]) != "[]" {
		t.Fatalf("GET: %d %v", status, reply)
	}
}

func TestSplitUploadPieceTwice(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 10, nil)
	mustPut(t, env, id, 0, "XXXX")
	mustPut(t, env, id, 0, "abcd")
	mustPut(t, env, id, 1, "efgh")
	mustPut(t, env, id, 2, "ij")
	status, reply := complete(t, env, id)
	if status != 200 || served(t, env, reply) != "abcdefghij" {
		t.Fatalf("complete: %d %v", status, reply)
	}
}

func TestSplitUploadOutOfOrder(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 10, nil)
	mustPut(t, env, id, 2, "ij")
	mustPut(t, env, id, 0, "abcd")
	mustPut(t, env, id, 1, "efgh")
	status, reply := complete(t, env, id)
	if status != 200 || served(t, env, reply) != "abcdefghij" {
		t.Fatalf("complete: %d %v", status, reply)
	}
}

func TestSplitUploadWrongPieceSize(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 10, nil)
	status, reply := putPiece(t, env, id, 0, "abc")
	wantRefusal(t, status, reply, 400, "Piece 0 has the wrong size.")
	status, reply = putPiece(t, env, id, 0, "abcde")
	wantRefusal(t, status, reply, 400, "Piece 0 has the wrong size.")
	status, reply = putPiece(t, env, id, 2, "ijk")
	wantRefusal(t, status, reply, 400, "Piece 2 has the wrong size.")
	_, reply = call(t, env, env.AdminToken, "GET", "/api/uploads/"+id, nil, nil)
	if fmt.Sprint(reply["received"]) != "[]" {
		t.Fatalf("refused pieces were kept: %v", reply)
	}
	if entries, _ := os.ReadDir(env.Storage.UploadDir(id)); len(entries) != 0 {
		t.Fatalf("upload folder holds %v", entries)
	}
}

func TestSplitUploadIndexPastEnd(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 10, nil)
	for _, index := range []string{"3", "-1", "x"} {
		status, _ := call(t, env, env.AdminToken, "PUT", "/api/uploads/"+id+"/"+index, []byte("ab"), nil)
		if status != 400 {
			t.Errorf("index %s: status %d, want 400", index, status)
		}
	}
}

func TestSplitUploadOverLimit(t *testing.T) {
	env := splitEnv(t)
	if err := env.Store.SetSetting(context.Background(), "max_upload_bytes", "5"); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"filename": "big.txt", "size": 10})
	status, reply := call(t, env, env.AdminToken, "POST", "/api/uploads", body, nil)
	wantRefusal(t, status, reply, 413, "File is larger than the limit of 5 B.")
	if countUploads(t, env) != 0 {
		t.Fatal("an uploads row was written")
	}
}

func TestSplitUploadBadStart(t *testing.T) {
	env := splitEnv(t)
	for _, body := range []string{`{"filename":"a.txt","size":0}`, `{"filename":"a.txt"}`, `not json`} {
		if status, reply := call(t, env, env.AdminToken, "POST", "/api/uploads", []byte(body), nil); status != 400 {
			t.Errorf("%s: %d %v", body, status, reply)
		}
	}
	body := []byte(`{"filename":"a.txt","size":10}`)
	status, reply := call(t, env, env.AdminToken, "POST", "/api/uploads", body, map[string]string{"X-Vectr-Max-Views": "0"})
	wantRefusal(t, status, reply, 400, "X-Vectr-Max-Views is not a valid view limit.")
	status, reply = call(t, env, "wrong", "POST", "/api/uploads", body, nil)
	wantRefusal(t, status, reply, 401, "Upload token is missing or wrong.")
	if countUploads(t, env) != 0 {
		t.Fatal("an uploads row was written")
	}
}

func TestSplitUploadOtherUser(t *testing.T) {
	env := splitEnv(t)
	other := env.NewUser(t, "bob")
	id := startSplit(t, env, env.AdminToken, "big.txt", 10, nil)
	mustPut(t, env, id, 0, "abcd")
	mustPut(t, env, id, 1, "efgh")
	mustPut(t, env, id, 2, "ij")
	for _, c := range []struct{ method, path string }{
		{"PUT", "/api/uploads/" + id + "/0"}, {"GET", "/api/uploads/" + id}, {"POST", "/api/uploads/" + id + "/complete"},
	} {
		status, reply := call(t, env, other, c.method, c.path, []byte("XXXX"), nil)
		wantRefusal(t, status, reply, 404, "Upload not found.")
	}
	status, reply := complete(t, env, id)
	if status != 200 || served(t, env, reply) != "abcdefghij" {
		t.Fatalf("owner complete: %d %v", status, reply)
	}
}

func TestSplitUploadUnknownID(t *testing.T) {
	env := splitEnv(t)
	for _, id := range []string{"not-a-uuid", "00000000-0000-0000-0000-000000000000"} {
		for _, c := range []struct{ method, path string }{
			{"PUT", "/api/uploads/" + id + "/0"}, {"GET", "/api/uploads/" + id}, {"POST", "/api/uploads/" + id + "/complete"},
		} {
			status, reply := call(t, env, env.AdminToken, c.method, c.path, []byte("abcd"), nil)
			wantRefusal(t, status, reply, 404, "Upload not found.")
		}
	}
}

func TestSplitUploadKeepsOptions(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 2, map[string]string{
		"X-Vectr-Max-Views": "2", "X-Vectr-Password": "secret-pw", "X-Vectr-Application": "Rust",
	})
	var options string
	if err := env.Store.Pool.QueryRow(context.Background(), "SELECT options::text FROM uploads").Scan(&options); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(options, "secret-pw") {
		t.Fatalf("plain password stored in uploads.options: %s", options)
	}
	mustPut(t, env, id, 0, "ab")
	status, reply := complete(t, env, id)
	if status != 200 {
		t.Fatalf("complete: %d %v", status, reply)
	}
	f := fileRow(t, env, nameOf(t, reply))
	if f.MaxViews == nil || *f.MaxViews != 2 {
		t.Errorf("max_views %v", f.MaxViews)
	}
	if f.PasswordHash == nil || !httpapi.CheckPassword("secret-pw", *f.PasswordHash) {
		t.Errorf("password_hash %v", f.PasswordHash)
	}
	if f.Application == nil || *f.Application != "Rust" {
		t.Errorf("application %v", f.Application)
	}
}

func TestSplitUploadWithSession(t *testing.T) {
	env := splitEnv(t)
	c := env.Login(t, "admin", "admin-password")
	res, err := c.Post(env.URL+"/api/uploads", "application/json", strings.NewReader(`{"filename":"a.txt","size":2}`))
	if err != nil {
		t.Fatal(err)
	}
	reply := decode(t, res)
	res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatalf("start: %d %v", res.StatusCode, reply)
	}
	id := reply["id"].(string)
	req, _ := http.NewRequest("PUT", env.URL+"/api/uploads/"+id+"/0", strings.NewReader("ab"))
	if res, err = c.Do(req); err != nil || res.StatusCode != 204 {
		t.Fatalf("put: %v %v", res, err)
	}
	res.Body.Close()
	if res, err = c.Post(env.URL+"/api/uploads/"+id+"/complete", "", nil); err != nil || res.StatusCode != 200 {
		t.Fatalf("complete: %v %v", res, err)
	}
	res.Body.Close()
}

// Completes at once make one file, and all of them get its link.
func TestSplitUploadConcurrentComplete(t *testing.T) {
	env := splitEnv(t)
	id := startSplit(t, env, env.AdminToken, "big.txt", 10, nil)
	mustPut(t, env, id, 0, "abcd")
	mustPut(t, env, id, 1, "efgh")
	mustPut(t, env, id, 2, "ij")
	var wg sync.WaitGroup
	statuses := make([]int, 4)
	urls := make([]any, 4)
	for i := range statuses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var reply map[string]any
			statuses[i], reply = complete(t, env, id)
			urls[i] = reply["url"]
		}()
	}
	wg.Wait()
	for i := range statuses {
		if statuses[i] != 200 || urls[i] != urls[0] {
			t.Fatalf("statuses %v, urls %v", statuses, urls)
		}
	}
	if countFiles(t, env) != 1 {
		t.Fatalf("%d files rows, want 1", countFiles(t, env))
	}
}

// A failed join or finalize leaves the upload resumable.
func TestSplitUploadDiskFullStaysResumable(t *testing.T) {
	var full atomic.Bool
	full.Store(true)
	env := splitEnv(t, func(d *httpapi.Deps) {
		d.Rename = func(from, to string) error {
			if full.Load() {
				return &os.LinkError{Op: "rename", Old: from, New: to, Err: syscall.ENOSPC}
			}
			return os.Rename(from, to)
		}
	})
	id := startSplit(t, env, env.AdminToken, "big.txt", 10, nil)
	mustPut(t, env, id, 0, "abcd")
	mustPut(t, env, id, 1, "efgh")
	mustPut(t, env, id, 2, "ij")
	status, reply := complete(t, env, id)
	wantRefusal(t, status, reply, 507, "The server is out of disk space.")
	if countFiles(t, env) != 0 || countUploads(t, env) != 1 {
		t.Fatal("upload not left as it was")
	}
	assertTmpEmpty(t, env)
	full.Store(false)
	status, reply = complete(t, env, id)
	if status != 200 || served(t, env, reply) != "abcdefghij" {
		t.Fatalf("retry: %d %v", status, reply)
	}
}

// Until file_name is saved, complete reports failure and keeps the pieces, so a retry can still get a
// link (possibly as a second copy of the file).
func TestSplitUploadFinishNotSavedKeepsPieces(t *testing.T) {
	env := splitEnv(t)
	ctx := context.Background()
	id := startSplit(t, env, env.AdminToken, "big.txt", 2, nil)
	mustPut(t, env, id, 0, "ab")
	if _, err := env.Store.Pool.Exec(ctx, `CREATE FUNCTION refuse() RETURNS trigger LANGUAGE plpgsql AS
		$$BEGIN RAISE EXCEPTION 'injected'; END$$;
		CREATE TRIGGER refuse BEFORE UPDATE ON uploads FOR EACH ROW EXECUTE FUNCTION refuse();`); err != nil {
		t.Fatal(err)
	}
	status, reply := complete(t, env, id)
	wantRefusal(t, status, reply, 500, "The file could not be saved.")
	if _, err := os.Stat(env.Storage.UploadDir(id) + "/0"); err != nil {
		t.Fatalf("pieces gone: %v", err)
	}
	if u, err := env.Store.UploadByID(ctx, id); err != nil || u.FileName != nil {
		t.Fatalf("uploads row %+v %v", u, err)
	}
	if _, err := env.Store.Pool.Exec(ctx, "DROP TRIGGER refuse ON uploads"); err != nil {
		t.Fatal(err)
	}
	status, reply = complete(t, env, id)
	if status != 200 || served(t, env, reply) != "ab" {
		t.Fatalf("retry: %d %v", status, reply)
	}
}

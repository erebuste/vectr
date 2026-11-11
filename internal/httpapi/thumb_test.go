package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "thumb", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func getAs(t *testing.T, client *http.Client, url string, status int) *http.Response {
	t.Helper()
	r, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Body.Close() })
	if r.StatusCode != status {
		t.Fatalf("GET %s = %d, want %d", url, r.StatusCode, status)
	}
	return r
}

func TestUploadThenThumb(t *testing.T) {
	env := testutil.New(t)
	status, reply := env.Upload(t, env.AdminToken, "sample.png", fixture(t, "sample.png"), nil)
	if status != 200 {
		t.Fatalf("upload %d %v", status, reply)
	}
	name := nameOf(t, reply)
	env.Thumbs.Wait()
	if f := fileRow(t, env, name); f.ThumbState != "done" || f.DurationMS != nil {
		t.Fatalf("row %+v", f)
	}
	admin := env.Login(t, "admin", "admin-password")
	r := getAs(t, admin, env.URL+"/api/files/"+name+"/thumb", 200)
	if r.Header.Get("Content-Type") != "image/jpeg" || r.Header.Get("Cache-Control") != "private, max-age=86400" {
		t.Fatalf("headers %v", r.Header)
	}
	if _, err := jpeg.Decode(r.Body); err != nil {
		t.Fatal(err)
	}
	getAs(t, admin, env.URL+"/api/files/"+name+"/preview", 404)
}

func TestCorruptUploadStillSucceeds(t *testing.T) {
	env := testutil.New(t)
	b := fixture(t, "broken.png")
	status, reply := env.Upload(t, env.AdminToken, "broken.png", b, nil)
	if status != 200 || reply["url"] == nil {
		t.Fatalf("upload %d %v", status, reply)
	}
	name := nameOf(t, reply)
	env.Thumbs.Wait()
	if f := fileRow(t, env, name); f.ThumbState != "failed" {
		t.Fatalf("row %+v", f)
	}
	r := env.Get(t, "/i/"+name, nil)
	got, err := io.ReadAll(r.Body)
	if err != nil || r.StatusCode != 200 || !bytes.Equal(got, b) {
		t.Fatalf("original %d %q %v", r.StatusCode, got, err)
	}
	getAs(t, env.Login(t, "admin", "admin-password"), env.URL+"/api/files/"+name+"/thumb", 404)
}

func TestThumbOwnerOnly(t *testing.T) {
	env := testutil.New(t)
	token := env.NewUser(t, "alice")
	env.NewUser(t, "bob")
	status, reply := env.Upload(t, token, "sample.mp4", fixture(t, "sample.mp4"), nil)
	if status != 200 {
		t.Fatalf("upload %d %v", status, reply)
	}
	name := nameOf(t, reply)
	env.Thumbs.Wait()
	owner := env.Login(t, "alice", "alice-password")
	other := env.Login(t, "bob", "bob-password")
	admin := env.Login(t, "admin", "admin-password")
	for _, suffix := range []string{"thumb", "preview"} {
		url := env.URL + "/api/files/" + name + "/" + suffix
		getAs(t, other, url, 404)
		getAs(t, owner, url, 200)
		getAs(t, admin, url, 200)
		getAs(t, env.Client, url, 401)
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("Authorization", token)
		r, err := env.Client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 401 {
			t.Fatalf("token-only access: %d", r.StatusCode)
		}
	}
	if f := fileRow(t, env, name); f.DurationMS == nil || *f.DurationMS < 1800 || f.Views != 0 {
		t.Fatalf("row %+v", f)
	}
	req, _ := http.NewRequest("GET", env.URL+"/api/files/"+name+"/preview", nil)
	req.Header.Set("Range", "bytes=5-14")
	r, err := owner.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil || r.StatusCode != 206 || len(b) != 10 || r.Header.Get("Content-Type") != "video/mp4" || r.Header.Get("Cache-Control") != "private, max-age=86400" {
		t.Fatalf("range %d %v %v", r.StatusCode, r.Header, err)
	}
}

func TestPendingThumbsPickedUpAtStart(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	admin, err := env.Store.UserByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	f, err := env.Store.InsertFile(ctx, store.NewFile{UserID: admin.ID, Name: "pending.png", OriginalName: "sample.png", Kind: "image", Mime: "image/png", Size: int64(len(fixture(t, "sample.png")))})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env.Storage.FilePath(f.Name), fixture(t, "sample.png"), 0o600); err != nil {
		t.Fatal(err)
	}
	ids, err := env.Store.PendingThumbs(ctx)
	if err != nil || len(ids) != 1 || ids[0] != f.ID {
		t.Fatalf("pending %v %v", ids, err)
	}
	for _, id := range ids {
		env.Thumbs.Enqueue(id)
	}
	env.Thumbs.Wait()
	got, err := env.Store.FileByID(ctx, f.ID)
	if err != nil || got.ThumbState != "done" {
		t.Fatalf("row %+v %v", got, err)
	}
	ids, err = env.Store.PendingThumbs(ctx)
	if err != nil || len(ids) != 0 {
		t.Fatalf("pending %v %v", ids, err)
	}
}

func TestThumbRequiresDoneAndExistingOutput(t *testing.T) {
	env := testutil.New(t)
	status, reply := env.Upload(t, env.AdminToken, "sample.png", fixture(t, "sample.png"), nil)
	if status != 200 {
		t.Fatalf("upload %d", status)
	}
	name := nameOf(t, reply)
	env.Thumbs.Wait()
	admin := env.Login(t, "admin", "admin-password")
	url := env.URL + "/api/files/" + name + "/thumb"
	f := fileRow(t, env, name)
	for _, state := range []string{"pending", "failed", "none"} {
		if err := env.Store.SetThumb(context.Background(), f.ID, state, nil); err != nil {
			t.Fatal(err)
		}
		getAs(t, admin, url, 404)
	}
	if err := env.Store.SetThumb(context.Background(), f.ID, "done", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(env.Storage.ThumbPath(name)); err != nil {
		t.Fatal(err)
	}
	getAs(t, admin, url, 404)
	getAs(t, admin, env.URL+"/api/files/missing.png/thumb", 404)
}

func TestSplitUploadThenThumb(t *testing.T) {
	env := testutil.New(t)
	b := fixture(t, "sample.png")
	start, err := json.Marshal(map[string]any{"filename": "sample.png", "size": len(b)})
	if err != nil {
		t.Fatal(err)
	}
	status, reply := call(t, env, env.AdminToken, "POST", "/api/uploads", start, nil)
	if status != 201 {
		t.Fatalf("start %d %v", status, reply)
	}
	id := reply["id"].(string)
	status, reply = call(t, env, env.AdminToken, "PUT", "/api/uploads/"+id+"/0", b, nil)
	if status != 204 {
		t.Fatalf("piece %d %v", status, reply)
	}
	status, reply = complete(t, env, id)
	if status != 200 {
		t.Fatalf("complete %d %v", status, reply)
	}
	name := nameOf(t, reply)
	env.Thumbs.Wait()
	if f := fileRow(t, env, name); f.ThumbState != "done" {
		t.Fatalf("row %+v", f)
	}
	getAs(t, env.Login(t, "admin", "admin-password"), env.URL+"/api/files/"+name+"/thumb", 200)
}

// The panel's GIF hover uses /raw: it must not spend views or stop at the password page.
func TestOwnerRawSkipsViewsAndPassword(t *testing.T) {
	env := testutil.New(t)
	token := env.NewUser(t, "alice")
	env.NewUser(t, "bob")
	b := fixture(t, "sample.gif")
	status, reply := env.Upload(t, token, "sample.gif", b, map[string]string{"X-Vectr-Max-Views": "1", "X-Vectr-Password": "secret"})
	if status != 200 {
		t.Fatalf("upload %d %v", status, reply)
	}
	name := nameOf(t, reply)
	url := env.URL + "/api/files/" + name + "/raw"
	owner := env.Login(t, "alice", "alice-password")
	for range 3 {
		r := getAs(t, owner, url, 200)
		got, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Equal(got, b) {
			t.Fatalf("raw body %d bytes, %v", len(got), err)
		}
		h := r.Header
		if h.Get("Content-Type") != "image/gif" || h.Get("Content-Security-Policy") != "sandbox" ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "private, max-age=86400" {
			t.Fatalf("headers %v", h)
		}
	}
	getAs(t, env.Login(t, "admin", "admin-password"), url, 200)
	getAs(t, env.Login(t, "bob", "bob-password"), url, 404)
	getAs(t, env.Client, url, 401)
	getAs(t, owner, env.URL+"/api/files/missing.gif/raw", 404)
	if f := fileRow(t, env, name); f.Views != 0 {
		t.Fatalf("raw counted %d views", f.Views)
	}
}

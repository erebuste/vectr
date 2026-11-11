package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/store"
)

// TestResolveOrder sets each option at exactly one layer (upload, uploader, user, server) and
// checks that layer's value is used; the server layer always has its own defaults.
func TestResolveOrder(t *testing.T) {
	on, off := true, false
	three := 3
	st := store.DefaultServerSettings() // random, png, no default expiration
	type layers struct {
		req  requested
		up   store.UploaderSettings
		user store.UploadDefaults
		st   store.ServerSettings
	}
	week := 7 * 24 * time.Hour
	for _, c := range []struct {
		name  string
		in    layers
		check func(UploadOptions) bool
	}{
		{"nothing set: server defaults", layers{st: st}, func(o UploadOptions) bool {
			return o.NameFormat == "random" && o.Convert == "png" && !o.KeepName && o.Expires == nil &&
				o.MaxViews == nil && o.Password == "" && o.PasswordHash == ""
		}},
		{"name format: upload", layers{req: requested{UploaderSettings: store.UploaderSettings{NameFormat: "date"}}, up: store.UploaderSettings{NameFormat: "gfycat"}, user: store.UploadDefaults{NameFormat: "filename"}, st: st},
			func(o UploadOptions) bool { return o.NameFormat == "date" }},
		{"name format: uploader", layers{up: store.UploaderSettings{NameFormat: "gfycat"}, user: store.UploadDefaults{NameFormat: "filename"}, st: st},
			func(o UploadOptions) bool { return o.NameFormat == "gfycat" }},
		{"name format: user", layers{user: store.UploadDefaults{NameFormat: "filename"}, st: st},
			func(o UploadOptions) bool { return o.NameFormat == "filename" }},
		{"convert: upload", layers{req: requested{UploaderSettings: store.UploaderSettings{Convert: "off"}}, up: store.UploaderSettings{Convert: "jpg"}, user: store.UploadDefaults{Convert: "webp"}, st: st},
			func(o UploadOptions) bool { return o.Convert == "off" }},
		{"convert: uploader", layers{up: store.UploaderSettings{Convert: "jpg"}, user: store.UploadDefaults{Convert: "webp"}, st: st},
			func(o UploadOptions) bool { return o.Convert == "jpg" }},
		{"convert: user", layers{user: store.UploadDefaults{Convert: "webp"}, st: st},
			func(o UploadOptions) bool { return o.Convert == "webp" }},
		{"keep name: upload off beats uploader on", layers{req: requested{UploaderSettings: store.UploaderSettings{KeepName: &off}}, up: store.UploaderSettings{KeepName: &on}, st: st},
			func(o UploadOptions) bool { return !o.KeepName }},
		{"keep name: uploader", layers{up: store.UploaderSettings{KeepName: &on}, user: store.UploadDefaults{KeepName: &off}, st: st},
			func(o UploadOptions) bool { return o.KeepName }},
		{"keep name: user", layers{user: store.UploadDefaults{KeepName: &on}, st: st},
			func(o UploadOptions) bool { return o.KeepName }},
		{"expires: upload", layers{req: requested{UploaderSettings: store.UploaderSettings{Expires: "1h"}}, up: store.UploaderSettings{Expires: "7d"}, st: withExpiration(st, "30d")},
			func(o UploadOptions) bool { return o.Expires != nil && *o.Expires == time.Hour }},
		{"expires: uploader", layers{up: store.UploaderSettings{Expires: "7d"}, st: withExpiration(st, "30d")},
			func(o UploadOptions) bool { return o.Expires != nil && *o.Expires == week }},
		{"expires: server default", layers{st: withExpiration(st, "7d")},
			func(o UploadOptions) bool { return o.Expires != nil && *o.Expires == week }},
		{"expires: upload never beats uploader and server", layers{req: requested{UploaderSettings: store.UploaderSettings{Expires: "never"}}, up: store.UploaderSettings{Expires: "7d"}, st: withExpiration(st, "30d")},
			func(o UploadOptions) bool { return o.Expires == nil }},
		{"expires: uploader never beats server", layers{up: store.UploaderSettings{Expires: "never"}, st: withExpiration(st, "30d")},
			func(o UploadOptions) bool { return o.Expires == nil }},
		{"max views: upload", layers{req: requested{UploaderSettings: store.UploaderSettings{MaxViews: &three}}, up: store.UploaderSettings{MaxViews: new(9)}, st: st},
			func(o UploadOptions) bool { return o.MaxViews != nil && *o.MaxViews == 3 }},
		{"max views: uploader", layers{up: store.UploaderSettings{MaxViews: &three}, st: st},
			func(o UploadOptions) bool { return o.MaxViews != nil && *o.MaxViews == 3 }},
		{"password: upload beats uploader", layers{req: requested{Password: "pw"}, up: store.UploaderSettings{PasswordHash: "uploader-hash"}, st: st},
			func(o UploadOptions) bool { return o.Password == "pw" && o.PasswordHash == "" }},
		{"password: uploader hash used as-is", layers{up: store.UploaderSettings{PasswordHash: "uploader-hash"}, st: st},
			func(o UploadOptions) bool { return o.Password == "" && o.PasswordHash == "uploader-hash" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			if o := mergeOptions(c.in.req, c.in.up, c.in.user, c.in.st); !c.check(o) {
				t.Fatalf("%+v", o)
			}
		})
	}
}

func withExpiration(st store.ServerSettings, d string) store.ServerSettings {
	st.DefaultExpiration = d
	return st
}

func TestParseOptionHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("X-Vectr-Name-Format", "gfycat")
	h.Set("X-Vectr-Convert", "webp")
	h.Set("X-Vectr-Keep-Name", "on")
	h.Set("X-Vectr-Domain", "HTTPS://FILES.EXAMPLE/")
	h.Set("X-Vectr-Expires", "never")
	req, msg := parseOptions(h)
	if msg != "" || req.NameFormat != "gfycat" || req.Convert != "webp" || req.KeepName == nil || !*req.KeepName ||
		req.Domain != "https://files.example" || req.Expires != "never" {
		t.Fatalf("%q %+v", msg, req)
	}
	h.Set("X-Vectr-Keep-Name", "off")
	if req, _ = parseOptions(h); req.KeepName == nil || *req.KeepName {
		t.Fatalf("keep-name off: %+v", req.KeepName)
	}
	if req, _ = parseOptions(http.Header{}); req.KeepName != nil || req.Expires != "" || req.Domain != "" {
		t.Fatalf("absent headers: %+v", req)
	}
}

package httpapi_test

import (
	"testing"

	"github.com/tagged/vectr/internal/httpapi"
)

func TestKindOf(t *testing.T) {
	for _, c := range []struct{ mime, name, want string }{
		{"image/png", "a.png", "image"},
		{"image/gif", "a.gif", "gif"},
		{"video/mp4", "a.mp4", "video"},
		{"text/plain", "a.txt", "text"},
		{"text/plain; charset=utf-8", "a.txt", "text"},
		{"application/json", "a.json", "text"},
		{"", "main.go", "text"},
		{"image/svg+xml", "a.svg", "image"},
		{"application/zip", "a.zip", "other"},
	} {
		if got := httpapi.KindOf(c.mime, c.name); got != c.want {
			t.Errorf("KindOf(%q, %q) = %q, want %q", c.mime, c.name, got, c.want)
		}
	}
}

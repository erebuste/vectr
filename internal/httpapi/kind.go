package httpapi

import (
	"strings"

	"github.com/alecthomas/chroma/v2/lexers"
)

// KindOf sorts a file into image, gif, video, text or other, from its MIME type (parameters
// such as "; charset=utf-8" are ignored) and, for code, its name.
func KindOf(mime, name string) string {
	mt, _, _ := strings.Cut(mime, ";")
	mt = strings.ToLower(strings.TrimSpace(mt))
	switch {
	case mt == "image/gif":
		return "gif"
	case strings.HasPrefix(mt, "image/"):
		return "image"
	case strings.HasPrefix(mt, "video/"):
		return "video"
	case strings.HasPrefix(mt, "text/"), lexers.Match(name) != nil:
		return "text"
	}
	return "other"
}

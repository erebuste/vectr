package convert

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/tagged/vectr/internal/procutil"
)

func TestCheckProbe(t *testing.T) {
	// The shape of ffprobe's JSON for a tiled HEIF/AVIF: the tiles are small streams, the whole
	// image is only in the stream group's component.
	grid := func(w, h string) string {
		return `{"stream_groups":[{"type":"Tile Grid","components":[{"coded_width":` + w + `,"coded_height":` + h +
			`,"width":` + w + `,"height":` + h + `}]}],"streams":[{"width":512,"height":512},{"width":512,"height":512}]}`
	}
	for _, c := range []struct {
		name, out string
		grid      bool
		err       string
	}{
		{"small grid", grid("1024", "768"), true, ""},
		{"huge grid", grid("20000", "20000"), true, "megapixels"},
		{"plain", `{"streams":[{"width":64,"height":48}]}`, false, ""},
		{"video with audio", `{"streams":[{"codec_type":"video","width":64,"height":48},{"codec_type":"audio"}]}`, false, ""},
		{"audio only", `{"streams":[{"codec_type":"audio"}]}`, false, "size could not be read"},
		{"huge plain", `{"streams":[{"width":20000,"height":10000}]}`, false, "megapixels"},
		{"size unread", `{"streams":[{"width":0,"height":0}]}`, false, "size could not be read"},
		{"no streams", `{"streams":[]}`, false, "size could not be read"},
		{"not json", `width=1|height=1`, false, "ffprobe"},
	} {
		g, err := checkProbe([]byte(c.out))
		switch {
		case c.err == "" && (err != nil || g != c.grid):
			t.Errorf("%s: grid %v err %v, want grid %v", c.name, g, err, c.grid)
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%s: err %v, want %q", c.name, err, c.err)
		}
	}
}

// with runs f with maxPixels and procutil.MemLimit set for the test.
func with(t *testing.T, pixels, mem int64, f func()) {
	t.Helper()
	oldP, oldM := maxPixels, procutil.MemLimit
	maxPixels, procutil.MemLimit = pixels, mem
	defer func() { maxPixels, procutil.MemLimit = oldP, oldM }()
	f()
}

// An HEVC frame cropped for display: ffprobe's width/height are 128×48, but the decoder works
// on the coded 320×240, and that is what must be counted.
func TestImageCountsCodedSize(t *testing.T) {
	with(t, 10_000, procutil.MemLimit, func() {
		dir := t.TempDir()
		if _, err := Image(context.Background(), "testdata/cropped.mp4", dir, "png"); err == nil ||
			!strings.Contains(err.Error(), "320×240") {
			t.Fatalf("err %v, want the coded size refused", err)
		}
	})
}

// testdata/nested-grid.avif is grid.avif with a new primary item: a 12×12 grid of the 2×2 grid,
// 12288×9216 (113 megapixels) in 8 KB, and no miaf brand (which would forbid nesting). ffprobe
// sees only the inner 1024×768 grid; heif-dec decodes the whole primary image. Every converter
// runs under procutil.MemLimit, so the decode fails instead of taking the memory.
func TestImageMemoryLimitStopsNestedGrid(t *testing.T) {
	with(t, maxPixels, 512<<20, func() {
		dir := t.TempDir()
		if _, err := Image(context.Background(), "testdata/nested-grid.avif", dir, "jpg"); err == nil ||
			!strings.Contains(err.Error(), "heif-dec") {
			t.Fatalf("err %v, want heif-dec stopped by the memory limit", err)
		}
		if out, err := Image(context.Background(), "testdata/grid.avif", dir, "png"); err != nil {
			t.Fatalf("an ordinary grid under the same limit: %v", err)
		} else {
			os.Remove(out)
		}
	})
}

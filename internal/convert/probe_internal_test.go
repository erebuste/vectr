package convert

import (
	"strings"
	"testing"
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

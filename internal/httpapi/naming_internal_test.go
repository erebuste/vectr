package httpapi

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/store"
)

func TestFileNameStem(t *testing.T) {
	long := strings.Repeat("a", 100) + ".png"
	for _, c := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"My Trip.mp4", "My-Trip", true},
		{"снимок.png", "", false},
		{"  .png", "", false},
		{"---.jpg", "", false},
		{long, strings.Repeat("a", 64), true},
		{"a  --  b.txt", "a-b", true},
		{"_.notes_.md", "notes", true},
		{"README", "README", true},
		{"a/b.png", "", false},
		{"a%20b.png", "", false},
	} {
		got, ok := fileNameStem(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("fileNameStem(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
	// a cut that ends on a separator is trimmed again
	if got, _ := fileNameStem(strings.Repeat("a", 63) + "-b.png"); got != strings.Repeat("a", 63) {
		t.Errorf("cut at a hyphen: %q", got)
	}
}

func TestFormatDate(t *testing.T) {
	// 2026-11-11T13:04:05 in the server's zone (UTC in the test container)
	at := time.Date(2026, 11, 11, 13, 4, 5, 0, time.Local)
	for _, in := range []time.Time{at.UTC(), at.In(time.FixedZone("x", 5*3600))} {
		if got := formatDate(in, "YYYY-MM-DD_HH-mm-ss"); got != "2026-11-11_13-04-05" {
			t.Errorf("formatDate(%v) = %q", in, got)
		}
	}
	if got := formatDate(at, "YYYY.MM.DD_HHmmss.x"); got != "2026.11.11_130405.x" {
		t.Errorf("custom pattern: %q", got)
	}
}

// Settings that slipped past validation still never give an unusable name.
func TestCandidateSafetyNet(t *testing.T) {
	s := &server{Deps: Deps{Now: time.Now}}
	random := regexp.MustCompile(`^[A-Za-z0-9]{8}$`)
	for _, pattern := range []string{".", "..", strings.Repeat("YYYY", 51)} {
		st := store.DefaultServerSettings()
		st.DatePattern = pattern
		if n := s.candidateName("date", "notes", "", 0, st); !random.MatchString(n) {
			t.Errorf("pattern %q: %q", pattern, n)
		}
	}
	if n := s.candidateName("", "notes", "", 0, store.DefaultServerSettings()); !random.MatchString(n) {
		t.Errorf("legacy empty format: %q", n)
	}
}

func TestGfycatShapes(t *testing.T) {
	dashed := regexp.MustCompile(`^[a-z]+(-[a-z]+){2}$`)
	camel := regexp.MustCompile(`^([A-Z][a-z]+){3}$`)
	for range 200 {
		if n := gfycatName(2, "-"); !dashed.MatchString(n) {
			t.Fatalf("gfycatName(2, -) = %q", n)
		} else if w := strings.Split(n, "-"); w[0] == w[1] {
			t.Fatalf("repeated adjective in %q", n)
		}
		if n := gfycatName(2, ""); !camel.MatchString(n) {
			t.Fatalf("gfycatName(2, \"\") = %q", n)
		}
	}
	if n := gfycatName(5, "_"); len(strings.Split(n, "_")) != 6 {
		t.Fatalf("gfycatName(5, _) = %q", n)
	}
}

func TestWordLists(t *testing.T) {
	word := regexp.MustCompile(`^[a-z]+$`)
	for name, list := range map[string][]string{"adjectives": adjectives, "animals": animals} {
		if len(list) < 100 {
			t.Errorf("%s: %d words, want >= 100", name, len(list))
		}
		seen := map[string]bool{}
		for _, w := range list {
			if !word.MatchString(w) || seen[w] {
				t.Errorf("%s: bad or repeated word %q", name, w)
			}
			seen[w] = true
		}
	}
}

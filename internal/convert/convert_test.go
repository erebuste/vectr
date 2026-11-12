package convert_test

import (
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/convert"
)

func checkEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%s holds %d entries, want none", dir, len(entries))
	}
}

func TestImageWebpToPNG(t *testing.T) {
	dir := t.TempDir()
	out, err := convert.Image(context.Background(), "testdata/photo.webp", dir, "png")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(out) != dir {
		t.Fatalf("output %q is not in %q", out, dir)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	im, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if im.Bounds().Dx() != 64 || im.Bounds().Dy() != 48 {
		t.Fatalf("bounds %v, want 64x48", im.Bounds())
	}
}

func TestImageJPGAndWebp(t *testing.T) {
	for target, magic := range map[string]string{"jpg": "\xff\xd8\xff", "webp": "RIFF"} {
		out, err := convert.Image(context.Background(), "testdata/photo.webp", t.TempDir(), target)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		b, _ := os.ReadFile(out)
		if len(b) < 4 || string(b[:len(magic)]) != magic {
			t.Fatalf("%s: output starts %q", target, b[:min(len(b), 4)])
		}
	}
}

func TestImageBroken(t *testing.T) {
	dir := t.TempDir()
	if _, err := convert.Image(context.Background(), "testdata/broken.webp", dir, "png"); err == nil {
		t.Fatal("no error")
	}
	checkEmpty(t, dir)
}

// The context ends while ffmpeg is running: the process is killed and no output is left behind.
func TestImageTimeout(t *testing.T) {
	bin := t.TempDir()
	started := filepath.Join(bin, "started")
	// Stands in for a slow conversion; exec makes sleep the process CommandContext must kill.
	script := "#!/bin/sh\ntouch '" + started + "'\nexec /bin/sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := convert.Image(ctx, "testdata/photo.webp", dir, "png")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Fatalf("error = %v, elapsed %v", err, time.Since(start))
	}
	if _, err := os.Stat(started); err != nil {
		t.Fatalf("ffmpeg never ran: %v", err)
	}
	checkEmpty(t, dir)
}

// ffmpeg decodes only the first tile of a tiled HEIF/AVIF (how phones store photos): converting it
// would silently crop the picture, so it is refused and the upload keeps the original.
func TestImageTileGrid(t *testing.T) {
	dir := t.TempDir()
	if _, err := convert.Image(context.Background(), "testdata/grid.avif", dir, "png"); err == nil {
		t.Fatal("no error")
	}
	checkEmpty(t, dir)
}

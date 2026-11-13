package convert_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// ffmpeg decodes only the first tile of a tiled HEIF/AVIF (how phones store photos), so those go
// through libheif's heif-dec: the whole 1024x768 picture, not one 512x512 tile.
func TestImageTileGrid(t *testing.T) {
	if _, err := exec.LookPath("heif-dec"); err != nil {
		t.Skip("heif-dec is not installed")
	}
	for target, decode := range map[string]func(io.Reader) (image.Image, error){"png": png.Decode, "jpg": jpeg.Decode} {
		dir := t.TempDir()
		out, err := convert.Image(context.Background(), "testdata/grid.avif", dir, target)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		f, err := os.Open(out)
		if err != nil {
			t.Fatal(err)
		}
		im, err := decode(f)
		f.Close()
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if im.Bounds().Dx() != 1024 || im.Bounds().Dy() != 768 {
			t.Fatalf("%s: bounds %v, want 1024x768", target, im.Bounds())
		}
		os.Remove(out)
		checkEmpty(t, dir) // no intermediate PNG left behind
	}
}

// pathWith puts only ffprobe, ffmpeg and the given scripts on PATH.
func pathWith(t *testing.T, scripts map[string]string) {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{"ffprobe", "ffmpeg"} {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, script := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}

// Without heif-dec a tiled image is refused rather than cropped; the upload keeps the original.
func TestImageTileGridWithoutHeifDec(t *testing.T) {
	pathWith(t, nil)
	dir := t.TempDir()
	if _, err := convert.Image(context.Background(), "testdata/grid.avif", dir, "png"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("error = %v, want heif-dec not found", err)
	}
	checkEmpty(t, dir)
}

// A file with several top-level images makes heif-dec write numbered outputs (<out>-1.png,
// <out>-2.png) and succeed. That is refused (the upload keeps the original), with nothing left.
func TestImageTileGridSeveralImages(t *testing.T) {
	pathWith(t, map[string]string{"heif-dec": "#!/bin/sh\nfor i in 1 2; do echo image > \"${2%.png}-$i.png\"; done\n"})
	for _, target := range []string{"png", "webp"} {
		dir := t.TempDir()
		if out, err := convert.Image(context.Background(), "testdata/grid.avif", dir, target); err == nil {
			t.Fatalf("%s: converted to %s", target, out)
		}
		checkEmpty(t, dir)
	}
}

// heif-dec failing after writing part of its output leaves nothing behind, for every target.
func TestImageTileGridHeifDecFails(t *testing.T) {
	pathWith(t, map[string]string{"heif-dec": "#!/bin/sh\necho partial > \"$2\"\necho broken >&2\nexit 1\n"})
	for _, target := range []string{"png", "webp"} {
		dir := t.TempDir()
		if _, err := convert.Image(context.Background(), "testdata/grid.avif", dir, target); err == nil {
			t.Fatalf("%s: no error", target)
		}
		checkEmpty(t, dir)
	}
}

// hugePNG is a valid-looking 1-bit grayscale PNG header for w×h pixels with one row of data: the
// probe reads the size without decoding the image.
func hugePNG(t *testing.T, w, h uint32) string {
	t.Helper()
	return writePNG(t, w, h, 1, 0, 1+(w+7)/8)
}

// writePNG writes a PNG of w×h at the given bit depth and colour type holding one row of
// rowBytes (filter byte included) of zeros.
func writePNG(t *testing.T, w, h uint32, depth, colorType byte, rowBytes uint32) string {
	t.Helper()
	chunk := func(typ string, data []byte) []byte {
		b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
		b = append(append(b, typ...), data...)
		return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	}
	ihdr := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)
	ihdr = append(ihdr, depth, colorType, 0, 0, 0)
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(make([]byte, rowBytes))
	zw.Close()
	b := append([]byte("\x89PNG\r\n\x1a\n"), chunk("IHDR", ihdr)...)
	b = append(append(b, chunk("IDAT", z.Bytes())...), chunk("IEND", nil)...)
	path := filepath.Join(t.TempDir(), "huge.png")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A decompression bomb (here 20000×10000, 200 megapixels) is refused before any decoding.
func TestImageRefusesHugeImages(t *testing.T) {
	dir := t.TempDir()
	_, err := convert.Image(context.Background(), hugePNG(t, 20000, 10000), dir, "jpg")
	if err == nil || !strings.Contains(err.Error(), "megapixels") {
		t.Fatalf("err %v, want a size refusal", err)
	}
	checkEmpty(t, dir)
}

// Without a pixel limit ffprobe allocates a whole 20000×10000 RGBA16 frame (1.6 GB) to probe
// this file. With -max_pixels its decoder refuses first, the size comes back unknown, and
// the conversion fails closed.
func TestImageProbeDoesNotDecodeHugeImages(t *testing.T) {
	dir := t.TempDir()
	path := writePNG(t, 20000, 10000, 16, 6, 1+20000*8)
	_, err := convert.Image(context.Background(), path, dir, "jpg")
	if err == nil || !strings.Contains(err.Error(), "size could not be read") {
		t.Fatalf("err %v, want the probe's pixel limit to refuse it", err)
	}
	checkEmpty(t, dir)
}

// Under the production memory limit the nested grid decodes (113 megapixels fit), but its real
// size is then read from heif-dec's output and refused before anything is kept.
func TestImageRefusesNestedGridOverLimit(t *testing.T) {
	dir := t.TempDir()
	_, err := convert.Image(context.Background(), "testdata/nested-grid.avif", dir, "png")
	if err == nil || !strings.Contains(err.Error(), "12288×9216") {
		t.Fatalf("err %v, want the decoded size refused", err)
	}
	checkEmpty(t, dir)
}

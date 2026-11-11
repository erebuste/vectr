package gps_test

import (
	"bytes"
	"encoding/binary"
	"flag"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/tagged/vectr/internal/gps"
)

// order is a byte order that can also append.
type order interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

var update = flag.Bool("update", false, "regenerate testdata (needs ffmpeg; run in the test container)")

// latitude is the GPSLatitude value in the fixtures (51/1, 30/1, 2610/100) in each byte order.
func latitude(bo order) []byte {
	var b []byte
	for _, v := range []uint32{51, 1, 30, 1, 2610, 100} {
		b = bo.AppendUint32(b, v)
	}
	return b
}

// buildTIFF is an EXIF block: IFD0 (Make "Vectr", GPS pointer, XPTitle) → IFD1 (Compression),
// and a GPS IFD with version, latitude and longitude. tiffLen bytes long.
func buildTIFF(bo order) []byte {
	t := make([]byte, tiffLen)
	if bo == order(binary.LittleEndian) {
		copy(t, "II*\x00")
	} else {
		copy(t, "MM\x00*")
	}
	u32 := func(v uint32) []byte { return bo.AppendUint32(nil, v) }
	ifd := func(at, n int, next uint32) {
		bo.PutUint16(t[at:], uint16(n))
		bo.PutUint32(t[at+2+12*n:], next)
	}
	entry := func(at int, tag, typ uint16, count uint32, val []byte) {
		bo.PutUint16(t[at:], tag)
		bo.PutUint16(t[at+2:], typ)
		bo.PutUint32(t[at+4:], count)
		copy(t[at+8:at+12], val)
	}
	bo.PutUint32(t[4:], 8)
	ifd(8, 3, 56)
	entry(10, 0x010F, 2, 6, u32(50))
	copy(t[50:], "Vectr\x00")
	entry(22, 0x8825, 4, 1, u32(74))
	entry(34, 0x9C9B, 1, 4, []byte("Hi\x00\x00"))
	ifd(56, 1, 0)
	entry(58, 0x0103, 3, 1, bo.AppendUint16(nil, 6))
	ifd(74, 5, 0)
	entry(76, 0x0000, 1, 4, []byte{2, 3, 0, 0})
	entry(88, 0x0001, 2, 2, []byte("N\x00"))
	entry(100, 0x0002, 5, 3, u32(140))
	entry(112, 0x0003, 2, 2, []byte("E\x00"))
	entry(124, 0x0004, 5, 3, u32(164))
	copy(t[140:], latitude(bo))
	for i, v := range []uint32{13, 1, 24, 1, 1234, 100} {
		bo.PutUint32(t[164+4*i:], v)
	}
	return t
}

const tiffLen = 188

func testImage() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for x := range 16 {
		for y := range 16 {
			img.Set(x, y, color.RGBA{uint8(x * 16), uint8(y * 16), 128, 255})
		}
	}
	return img
}

// TestGenerateFixtures rewrites testdata: go test ./internal/gps -run TestGenerateFixtures -update
func TestGenerateFixtures(t *testing.T) {
	if !*update {
		t.Skip("run with -update to regenerate testdata")
	}
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join("testdata", name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var plain bytes.Buffer
	if err := jpeg.Encode(&plain, testImage(), nil); err != nil {
		t.Fatal(err)
	}
	write("plain.jpg", plain.Bytes())
	// JPEG: an APP1 Exif segment right after SOI.
	app1 := append([]byte("Exif\x00\x00"), buildTIFF(binary.LittleEndian)...)
	seg := binary.BigEndian.AppendUint16([]byte{0xFF, 0xE1}, uint16(len(app1)+2))
	gpsJPEG := append(append(append([]byte{}, plain.Bytes()[:2]...), append(seg, app1...)...), plain.Bytes()[2:]...)
	write("gps.jpg", gpsJPEG)
	write("truncated.jpg", gpsJPEG[:60]) // cut inside the Exif segment
	// PNG: an eXIf chunk (big-endian TIFF) after IHDR.
	var p bytes.Buffer
	if err := png.Encode(&p, testImage()); err != nil {
		t.Fatal(err)
	}
	tiff := buildTIFF(binary.BigEndian)
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(tiff)))
	chunk = append(append(chunk, "eXIf"...), tiff...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	write("gps.png", append(append(append([]byte{}, p.Bytes()[:33]...), chunk...), p.Bytes()[33:]...))
	// WebP: ffmpeg's simple VP8 file, extended with VP8X (EXIF flag) and an EXIF chunk.
	src := filepath.Join(t.TempDir(), "a.webp")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=16x16",
		"-frames:v", "1", "-c:v", "libwebp", src).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	simple, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if string(simple[12:16]) != "VP8 " {
		t.Fatalf("ffmpeg wrote chunk %q, want a simple VP8 file", simple[12:16])
	}
	vp8x := append([]byte("VP8X"), 10, 0, 0, 0, 0x08, 0, 0, 0, 15, 0, 0, 15, 0, 0)
	exif := binary.LittleEndian.AppendUint32([]byte("EXIF"), uint32(len(app1)-6))
	exif = append(exif, buildTIFF(binary.LittleEndian)...)
	body := append(append(append([]byte("WEBP"), vp8x...), simple[12:]...), exif...)
	riff := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body)))
	write("gps.webp", append(riff, body...))
}

func fixture(t *testing.T, name string) (orig []byte, path string) {
	t.Helper()
	orig, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	return orig, path
}

// assertStripped checks Strip(path) changed only the EXIF block of orig (which starts at the
// TIFF header and is tiffLen long, plus extra bytes after it), removed the GPS data and kept
// the rest of the metadata; it returns the new bytes.
func assertStripped(t *testing.T, orig []byte, path string, bo order, extra int) []byte {
	t.Helper()
	changed, err := gps.Strip(path)
	if err != nil || !changed {
		t.Fatalf("Strip: %v %v", changed, err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	header := "II*\x00"
	if bo == order(binary.BigEndian) {
		header = "MM\x00*"
	}
	start := bytes.Index(orig, []byte(header))
	if start < 0 || len(got) != len(orig) {
		t.Fatalf("TIFF at %d; length %d → %d", start, len(orig), len(got))
	}
	for i := range orig {
		if orig[i] != got[i] && (i < start || i >= start+tiffLen+extra) {
			t.Fatalf("byte %d outside the EXIF block changed", i)
		}
	}
	if bytes.Contains(got, latitude(bo)) || !bytes.Contains(orig, latitude(bo)) {
		t.Fatal("the latitude is still there")
	}
	if !bytes.Contains(got, []byte("Vectr\x00")) {
		t.Fatal("other metadata was removed")
	}
	if changed, err := gps.Strip(path); changed || err != nil { // re-parse: no GPS pointer left
		t.Fatalf("second Strip: %v %v", changed, err)
	}
	return got
}

func TestStripJPEG(t *testing.T) {
	orig, path := fixture(t, "gps.jpg")
	got := assertStripped(t, orig, path, binary.LittleEndian, 0)
	if _, err := jpeg.Decode(bytes.NewReader(got)); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// IFD0 lost one entry; the link to IFD1 moved up with it.
	tiff := got[bytes.Index(got, []byte("II*\x00")):]
	n := binary.LittleEndian.Uint16(tiff[8:])
	if next := binary.LittleEndian.Uint32(tiff[8+2+12*int(n):]); n != 2 || next != 56 {
		t.Fatalf("IFD0 has %d entries, next IFD %d", n, next)
	}
}

func TestStripNoExif(t *testing.T) {
	orig, path := fixture(t, "plain.jpg")
	if changed, err := gps.Strip(path); changed || err != nil {
		t.Fatalf("Strip: %v %v", changed, err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, orig) {
		t.Fatal("file changed")
	}
}

func TestStripPNG(t *testing.T) {
	orig, path := fixture(t, "gps.png")
	got := assertStripped(t, orig, path, binary.BigEndian, 4)   // + the chunk's CRC
	if _, err := png.Decode(bytes.NewReader(got)); err != nil { // checks every chunk's CRC
		t.Fatalf("decode: %v", err)
	}
}

func TestStripWebP(t *testing.T) {
	orig, path := fixture(t, "gps.webp")
	assertStripped(t, orig, path, binary.LittleEndian, 0)
}

func TestStripTruncated(t *testing.T) {
	orig, path := fixture(t, "truncated.jpg")
	if _, err := gps.Strip(path); err == nil {
		t.Fatal("no error")
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, orig) {
		t.Fatal("file changed")
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("%d files left in the folder", len(entries))
	}
}

// Malformed EXIF (offsets past the end) is refused without touching the file.
func TestStripBadOffsets(t *testing.T) {
	for _, at := range []int{4, 22 + 8, 100 + 8} { // IFD0 offset, GPS IFD offset, latitude offset
		orig, path := fixture(t, "gps.jpg")
		start := bytes.Index(orig, []byte("II*\x00"))
		bad := bytes.Clone(orig)
		binary.LittleEndian.PutUint32(bad[start+at:], 0xFFFFFFF0)
		if err := os.WriteFile(path, bad, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := gps.Strip(path); err == nil {
			t.Fatalf("offset at %d: no error", at)
		}
		if got, _ := os.ReadFile(path); !bytes.Equal(got, bad) {
			t.Fatalf("offset at %d: file changed", at)
		}
	}
}

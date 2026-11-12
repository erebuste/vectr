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
	"time"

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

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// strip writes b to a temp file and runs Strip on it; it also checks no temp file is left.
func strip(t *testing.T, b []byte) (changed bool, got []byte, err error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err = gps.Strip(path)
	got, rerr := os.ReadFile(path)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("%d files left in the folder", len(entries))
	}
	return changed, got, err
}

// refused checks Strip fails on b and leaves it byte-identical.
func refused(t *testing.T, name string, b []byte) {
	t.Helper()
	changed, got, err := strip(t, b)
	if err == nil {
		t.Errorf("%s: no error (changed %v)", name, changed)
	}
	if !bytes.Equal(got, b) {
		t.Errorf("%s: file changed", name)
	}
}

// jpegWith is plain.jpg with one APP1 Exif segment per tiff, right after SOI.
func jpegWith(t *testing.T, tiffs ...[]byte) []byte {
	t.Helper()
	plain := readFixture(t, "plain.jpg")
	out := append([]byte{}, plain[:2]...)
	for _, tiff := range tiffs {
		app1 := append([]byte("Exif\x00\x00"), tiff...)
		out = binary.BigEndian.AppendUint16(append(out, 0xFF, 0xE1), uint16(len(app1)+2))
		out = append(out, app1...)
	}
	return append(out, plain[2:]...)
}

// chain is a little-endian TIFF of n linked IFDs with no entries.
func chain(n int) []byte {
	le := binary.LittleEndian
	t := make([]byte, 8+6*n)
	copy(t, "II*\x00")
	le.PutUint32(t[4:], 8)
	for i := range n - 1 {
		le.PutUint32(t[8+6*i+2:], uint32(8+6*(i+1)))
	}
	return t
}

// Offsets inside the block that would make Strip clear TIFF structures, and invalid TIFF
// fields, are refused (offsets as laid out by buildTIFF).
func TestStripRefusesBadTIFF(t *testing.T) {
	le := binary.LittleEndian
	u16 := func(at int, v uint16) func([]byte) { return func(b []byte) { le.PutUint16(b[at:], v) } }
	u32 := func(at int, v uint32) func([]byte) { return func(b []byte) { le.PutUint32(b[at:], v) } }
	for name, edits := range map[string][]func([]byte){
		"GPS IFD aliases IFD0":     {u32(30, 8)},
		"GPS IFD aliases IFD1":     {u32(30, 56)},
		"GPS IFD in the header":    {u32(30, 0)},
		"GPS value at the header":  {u32(108, 0)},
		"GPS value in the GPS IFD": {u32(108, 74)},
		"GPS value overlaps IFD0":  {u32(108, 40)},
		"GPS values overlap":       {u32(132, 148)},
		"pointer type SHORT":       {u16(24, 3)},
		"pointer count 2":          {u32(26, 2)},
		"GPS entry type 99":        {u16(78, 99)},
		"GPS entry type 0":         {u16(78, 0)},
		"IFD1 links to itself":     {u32(70, 56)},
		"IFD1 links back to IFD0":  {u32(70, 8)},
		"IFD1 link out of range":   {u32(70, 0xFFFFFFF0)},
		"IFD0 overlaps the header": {u32(4, 2)},
		"two GPS pointers":         {u16(34, 0x8825), u16(36, 4), u32(38, 1), u32(42, 74)},
	} {
		tiff := buildTIFF(binary.LittleEndian)
		for _, edit := range edits {
			edit(tiff)
		}
		refused(t, name, jpegWith(t, tiff))
	}
	refused(t, "9 linked IFDs", jpegWith(t, chain(9)))
	if changed, _, err := strip(t, jpegWith(t, chain(8))); changed || err != nil {
		t.Fatalf("8 linked IFDs: %v %v", changed, err)
	}
}

// Two GPS values may share exactly the same bytes.
func TestStripSharedValue(t *testing.T) {
	tiff := buildTIFF(binary.LittleEndian)
	binary.LittleEndian.PutUint32(tiff[132:], 140) // longitude points at the latitude
	changed, got, err := strip(t, jpegWith(t, tiff))
	if !changed || err != nil || bytes.Contains(got, latitude(binary.LittleEndian)) {
		t.Fatalf("Strip: %v %v", changed, err)
	}
}

func TestStripRefusesBadJPEG(t *testing.T) {
	plain := readFixture(t, "plain.jpg")
	sos := bytes.Index(plain, []byte{0xFF, 0xDA})
	sosEnd := sos + 2 + int(binary.BigEndian.Uint16(plain[sos+2:]))
	refused(t, "no SOS", plain[:sos])
	refused(t, "nothing after the SOS header", plain[:sosEnd])
	refused(t, "EOI before SOS", []byte{0xFF, 0xD8, 0xFF, 0xD9})
	for name, length := range map[string]uint16{"segment length 1": 1, "segment past the end": 0xFFFF} {
		b := jpegWith(t, buildTIFF(binary.LittleEndian))
		binary.BigEndian.PutUint16(b[4:], length)
		refused(t, name, b)
	}
}

func TestStripRefusesBadPNG(t *testing.T) {
	orig := readFixture(t, "gps.png")
	exif := bytes.Index(orig, []byte("eXIf"))
	idat := bytes.Index(orig, []byte("IDAT"))
	for name, at := range map[string]int{
		"bad eXIf CRC": exif + 4 + tiffLen,
		"bad IDAT CRC": idat + 4 + int(binary.BigEndian.Uint32(orig[idat-4:])),
	} {
		b := bytes.Clone(orig)
		b[at] ^= 0xFF
		refused(t, name, b)
	}
	refused(t, "no IEND", orig[:len(orig)-12])
}

func TestStripRefusesBadWebP(t *testing.T) {
	orig := readFixture(t, "gps.webp")
	riff := func(extra []byte, delta int) []byte {
		b := append(bytes.Clone(orig), extra...)
		binary.LittleEndian.PutUint32(b[4:], uint32(len(orig)-8+delta))
		return b
	}
	refused(t, "RIFF size too small", riff(nil, -2))
	refused(t, "RIFF size too large", riff(nil, 2))
	refused(t, "partial chunk header", riff([]byte("ABCD"), 4))
	refused(t, "missing pad byte", riff([]byte("XXXX\x01\x00\x00\x00Z"), 9))
}

func TestStripLimitsMetadata(t *testing.T) {
	tiffs := make([][]byte, 17)
	for i := range tiffs {
		tiffs[i] = chain(1)
	}
	refused(t, "17 EXIF blocks", jpegWith(t, tiffs...))
	if changed, _, err := strip(t, jpegWith(t, tiffs[:16]...)); changed || err != nil {
		t.Fatalf("16 EXIF blocks: %v %v", changed, err)
	}
	// A valid GPS block padded past 1 MiB, with a correct CRC.
	orig := readFixture(t, "gps.png")
	tiff := append(buildTIFF(binary.BigEndian), make([]byte, 1<<20)...)
	chunk := append(binary.BigEndian.AppendUint32(nil, uint32(len(tiff))), "eXIf"...)
	chunk = append(chunk, tiff...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	exif := bytes.Index(orig, []byte("eXIf")) - 4
	big := append(append(bytes.Clone(orig[:exif]), chunk...), orig[exif+12+tiffLen:]...)
	refused(t, "over 1 MiB of EXIF", big)
}

// pngWith is gps.png with its eXIf chunk replaced by one holding tiff.
func pngWith(t *testing.T, tiff []byte) []byte {
	t.Helper()
	orig := readFixture(t, "gps.png")
	chunk := append(binary.BigEndian.AppendUint32(nil, uint32(len(tiff))), "eXIf"...)
	chunk = append(chunk, tiff...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	exif := bytes.Index(orig, []byte("eXIf")) - 4
	return append(append(bytes.Clone(orig[:exif]), chunk...), orig[exif+12+tiffLen:]...)
}

// A GPS IFD with 50,000 entries (each with its own value) fits in 1 MiB; it is refused at once
// instead of costing a quadratic overlap check.
func TestStripManyEntries(t *testing.T) {
	const n = 50000
	le := binary.LittleEndian
	gpsAt := 26
	values := gpsAt + 2 + 12*n + 4
	tiff := make([]byte, values+5*n)
	copy(tiff, "II*\x00")
	le.PutUint32(tiff[4:], 8)
	le.PutUint16(tiff[8:], 1)
	le.PutUint16(tiff[10:], 0x8825)
	le.PutUint16(tiff[12:], 4)
	le.PutUint32(tiff[14:], 1)
	le.PutUint32(tiff[18:], uint32(gpsAt))
	le.PutUint16(tiff[gpsAt:], n)
	for i := range n {
		e := gpsAt + 2 + 12*i
		le.PutUint16(tiff[e:], uint16(i))
		le.PutUint16(tiff[e+2:], 2) // ASCII, 5 bytes: out of line
		le.PutUint32(tiff[e+4:], 5)
		le.PutUint32(tiff[e+8:], uint32(values+5*i))
	}
	start := time.Now()
	refused(t, "50000 GPS entries", pngWith(t, tiff))
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %v", d)
	}
}

// richTIFF has every structure Strip must not clear (little-endian):
//
//	IFD0 8..62: Make → 200, SubIFDs → 120, Exif IFD → 70, GPS IFD → 150
//	Exif IFD 70..100: UserComment → 208, Interop → 100
//	Interop 100..118: InteroperabilityIndex "R98" inline
//	SubIFD 120..138: ImageDescription → 216
//	GPS IFD 150..168: GPSLatitude → 224..248
func richTIFF() []byte {
	le := binary.LittleEndian
	t := make([]byte, 248)
	copy(t, "II*\x00")
	le.PutUint32(t[4:], 8)
	entry := func(at int, tag, typ uint16, count, val uint32) {
		le.PutUint16(t[at:], tag)
		le.PutUint16(t[at+2:], typ)
		le.PutUint32(t[at+4:], count)
		le.PutUint32(t[at+8:], val)
	}
	le.PutUint16(t[8:], 4)
	entry(10, 0x010F, 2, 6, 200)
	entry(22, 0x014A, 4, 1, 120)
	entry(34, 0x8769, 4, 1, 70)
	entry(46, 0x8825, 4, 1, 150)
	le.PutUint16(t[70:], 2)
	entry(72, 0x9286, 7, 8, 208)
	entry(84, 0xA005, 4, 1, 100)
	le.PutUint16(t[100:], 1)
	entry(102, 0x0001, 2, 4, 0)
	copy(t[110:], "R98\x00")
	le.PutUint16(t[120:], 1)
	entry(122, 0x010E, 2, 8, 216)
	le.PutUint16(t[150:], 1)
	entry(152, 0x0002, 5, 3, 224)
	copy(t[200:], "Vectr\x00")
	copy(t[208:], "comment!")
	copy(t[216:], "picture\x00")
	copy(t[224:], latitude(binary.LittleEndian))
	return t
}

func TestStripRich(t *testing.T) {
	changed, got, err := strip(t, jpegWith(t, richTIFF()))
	if !changed || err != nil || bytes.Contains(got, latitude(binary.LittleEndian)) {
		t.Fatalf("Strip: %v %v", changed, err)
	}
	for _, kept := range []string{"Vectr\x00", "comment!", "picture\x00", "R98\x00"} {
		if !bytes.Contains(got, []byte(kept)) {
			t.Fatalf("%q was cleared", kept)
		}
	}
}

// GPS ranges may not overlap any walked structure or value, and nothing may overlap the IFD0
// bytes that removing the GPS pointer rewrites.
func TestStripRefusesOverlaps(t *testing.T) {
	le := binary.LittleEndian
	u16 := func(at int, v uint16) func([]byte) { return func(b []byte) { le.PutUint16(b[at:], v) } }
	u32 := func(at int, v uint32) func([]byte) { return func(b []byte) { le.PutUint32(b[at:], v) } }
	lat := func(count, at uint32) []func([]byte) { return []func([]byte){u32(156, count), u32(160, at)} }
	for name, edits := range map[string][]func([]byte){
		"GPS value in the Exif IFD":     lat(3, 76),
		"GPS value in the Interop IFD":  lat(3, 104),
		"GPS value in the SubIFD":       lat(3, 124),
		"GPS value on Make":             lat(1, 198),
		"GPS value on UserComment":      lat(1, 210),
		"GPS value on ImageDescription": lat(1, 218),
		"GPS IFD on UserComment":        {u32(54, 204)},
		"Make value inside IFD0":        {u32(18, 40)},
		"UserComment inside IFD0":       {u32(80, 30)},
		"Exif IFD aliases IFD0":         {u32(42, 8)},
		"Interop aliases the SubIFD":    {u32(92, 120)},
		"SubIFDs count 0":               {u32(26, 0)},
		"SubIFDs count 9":               {u32(26, 9), u32(30, 200)},
		"SubIFDs type SHORT":            {u16(24, 3)},
		"Interop type SHORT":            {u16(86, 3)},
		"Interop count 2":               {u32(88, 2)},
		"SubIFD entry of unknown type":  {u16(124, 99)},
		"SubIFD value past the end":     {u32(130, 245)},
	} {
		tiff := richTIFF()
		for _, edit := range edits {
			edit(tiff)
		}
		refused(t, name, jpegWith(t, tiff))
	}
}

// linkedTIFF is richTIFF with the SubIFD's next link (at 134) pointing to an IFD at 170 holding
// one ImageDescription whose 8-byte value is at desc.
func linkedTIFF(desc uint32) []byte {
	le := binary.LittleEndian
	t := richTIFF()
	le.PutUint32(t[134:], 170)
	le.PutUint16(t[170:], 1)
	le.PutUint16(t[172:], 0x010E)
	le.PutUint16(t[174:], 2)
	le.PutUint32(t[176:], 8)
	le.PutUint32(t[180:], desc)
	return t
}

// IFDs linked from an Exif, Interop or SubIFD are walked and protected like the rest.
func TestStripLinkedSubIFD(t *testing.T) {
	tiff := linkedTIFF(188)
	copy(tiff[188:], "linked!\x00")
	changed, got, err := strip(t, jpegWith(t, tiff))
	if !changed || err != nil || !bytes.Contains(got, []byte("linked!\x00")) {
		t.Fatalf("Strip: %v %v", changed, err)
	}
	refused(t, "linked IFD value on the GPS value", jpegWith(t, linkedTIFF(224)))
	for name, link := range map[string]uint32{
		"SubIFD links to itself":      120,
		"SubIFD links to IFD0":        8,
		"SubIFD links to the GPS IFD": 150,
		"SubIFD link out of range":    0xFFFFFFF0,
	} {
		tiff := richTIFF()
		binary.LittleEndian.PutUint32(tiff[134:], link)
		refused(t, name, jpegWith(t, tiff))
	}
	cyclic := linkedTIFF(188)
	binary.LittleEndian.PutUint32(cyclic[170+2+12:], 120) // the linked IFD links back
	refused(t, "linked IFD links back to the SubIFD", jpegWith(t, cyclic))
}

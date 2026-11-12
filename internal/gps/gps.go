// Package gps removes location data from the EXIF block of JPEG, PNG and WebP files. Only the
// EXIF block changes, in place: the GPS IFD's entries and values are zeroed and IFD0's pointer to
// it is removed, so every other offset stays valid and the image is never re-encoded.
//
// When in doubt Strip refuses: any structure it cannot fully account for is an error and the
// file is left byte-identical.
package gps

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
)

var (
	// ErrMalformed is returned for a file whose structure or EXIF block cannot be read safely.
	ErrMalformed = errors.New("gps: malformed file")
	// ErrTooMuchExif is returned when a file holds more EXIF data than Strip examines.
	ErrTooMuchExif = errors.New("gps: too much EXIF data")
)

const (
	maxBlocks    = 16      // EXIF blocks per file
	maxExifBytes = 1 << 20 // EXIF bytes per file, all blocks together
	maxIFDs      = 8       // IFDs in the chain from IFD0
)

// block is a TIFF structure (an EXIF payload) found in a file.
type block struct {
	off     int64 // where tiff starts in the file
	tiff    []byte
	png     bool // an eXIf chunk: its CRC follows tiff
	changed bool
}

// budget bounds the EXIF data read from one file; take is called before allocating.
type budget struct{ blocks, bytes int64 }

func (b *budget) take(n int64) error {
	b.blocks++
	b.bytes += n
	if b.blocks > maxBlocks || b.bytes > maxExifBytes {
		return ErrTooMuchExif
	}
	return nil
}

// Strip removes the GPS data from path's EXIF block, writing the result to a temp file that
// replaces path. A file with no EXIF or no GPS data gives false, nil and is left alone; a
// malformed one gives an error and is left alone.
func Strip(path string) (changed bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false, err
	}
	blocks, err := exifBlocks(f, fi.Size())
	if err != nil {
		return false, err
	}
	for i := range blocks {
		if blocks[i].changed, err = stripTIFF(blocks[i].tiff); err != nil {
			return false, err
		}
		changed = changed || blocks[i].changed
	}
	if !changed {
		return false, nil
	}
	return true, rewrite(f, path, fi.Mode().Perm(), blocks)
}

// rewrite copies f to a temp file next to path, writes the changed blocks over it and renames
// it onto path. On error the temp file is removed and path is untouched.
func rewrite(f *os.File, path string, perm os.FileMode, blocks []block) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gps-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err = io.Copy(tmp, f); err != nil {
		return err
	}
	for _, b := range blocks {
		if !b.changed {
			continue
		}
		if _, err = tmp.WriteAt(b.tiff, b.off); err != nil {
			return err
		}
		if b.png {
			crc := crc32.Update(crc32.ChecksumIEEE([]byte("eXIf")), crc32.IEEETable, b.tiff)
			if _, err = tmp.WriteAt(binary.BigEndian.AppendUint32(nil, crc), b.off+int64(len(b.tiff))); err != nil {
				return err
			}
		}
	}
	if err = tmp.Chmod(perm); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	f.Close() // Windows cannot rename over an open file
	return os.Rename(tmp.Name(), path)
}

// inFile reports whether n bytes at off lie within the file's size.
func inFile(off, n, size int64) bool { return off >= 0 && n >= 0 && n <= size && off <= size-n }

// readAt reads n bytes at off, which must lie within the file's size.
func readAt(f *os.File, off, n, size int64) ([]byte, error) {
	if !inFile(off, n, size) {
		return nil, ErrMalformed
	}
	b := make([]byte, n)
	if _, err := f.ReadAt(b, off); err != nil {
		return nil, err
	}
	return b, nil
}

// exifBlocks finds the EXIF payloads of a JPEG, PNG or WebP file; other files have none.
func exifBlocks(f *os.File, size int64) ([]block, error) {
	head := make([]byte, 12)
	n, err := f.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return nil, err
	}
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8}):
		return jpegBlocks(f, size)
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return pngBlocks(f, size)
	case len(head) == 12 && string(head[:4]) == "RIFF" && string(head[8:]) == "WEBP":
		return webpBlocks(f, size, head)
	}
	return nil, nil
}

var exifHeader = []byte("Exif\x00\x00")

// jpegBlocks walks the segments up to the start of scan for APP1 Exif segments. The file must
// reach a complete SOS header with image data after it.
func jpegBlocks(f *os.File, size int64) ([]block, error) {
	var out []block
	var bud budget
	for pos := int64(2); ; {
		h, err := readAt(f, pos, 2, size)
		if err != nil {
			return nil, err
		}
		m := h[1]
		switch {
		case h[0] != 0xFF, m == 0xD9: // not a marker; end of image before any scan
			return nil, ErrMalformed
		case m == 0xFF: // fill byte
			pos++
			continue
		case m == 0x01 || m >= 0xD0 && m <= 0xD7: // no length
			pos += 2
			continue
		}
		l, err := readAt(f, pos+2, 2, size)
		if err != nil {
			return nil, err
		}
		n := int64(binary.BigEndian.Uint16(l))
		if n < 2 || !inFile(pos+2, n, size) {
			return nil, ErrMalformed
		}
		if m == 0xDA { // start of scan: image data must follow its header
			if pos+2+n >= size {
				return nil, ErrMalformed
			}
			return out, nil
		}
		if m == 0xE1 && n >= 2+6 {
			hdr, err := readAt(f, pos+4, 6, size)
			if err != nil {
				return nil, err
			}
			if bytes.Equal(hdr, exifHeader) {
				if err := bud.take(n - 8); err != nil {
					return nil, err
				}
				tiff, err := readAt(f, pos+10, n-8, size)
				if err != nil {
					return nil, err
				}
				out = append(out, block{off: pos + 10, tiff: tiff})
			}
		}
		pos += 2 + n
	}
}

// pngBlocks walks the chunks up to IEND for eXIf, checking every chunk's CRC (streamed, so
// image data is never held in memory).
func pngBlocks(f *os.File, size int64) ([]block, error) {
	var out []block
	var bud budget
	for pos := int64(8); ; {
		h, err := readAt(f, pos, 8, size)
		if err != nil {
			return nil, err
		}
		n := int64(binary.BigEndian.Uint32(h))
		if n > 1<<31-1 || !inFile(pos, 12+n, size) {
			return nil, ErrMalformed
		}
		crc := crc32.NewIEEE()
		crc.Write(h[4:])
		var data []byte
		if string(h[4:]) == "eXIf" {
			if err := bud.take(n); err != nil {
				return nil, err
			}
			if data, err = readAt(f, pos+8, n, size); err != nil {
				return nil, err
			}
			crc.Write(data)
		} else if _, err := io.Copy(crc, io.NewSectionReader(f, pos+8, n)); err != nil {
			return nil, err
		}
		sum, err := readAt(f, pos+8+n, 4, size)
		if err != nil {
			return nil, err
		}
		if binary.BigEndian.Uint32(sum) != crc.Sum32() {
			return nil, ErrMalformed
		}
		switch string(h[4:]) {
		case "eXIf":
			out = append(out, block{off: pos + 8, tiff: data, png: true})
		case "IEND":
			return out, nil
		}
		pos += 12 + n
	}
}

// webpBlocks walks the RIFF chunks for EXIF (its payload sometimes starts with "Exif\0\0").
// The RIFF size must match the file and every chunk, with its pad byte, must fit.
func webpBlocks(f *os.File, size int64, head []byte) ([]block, error) {
	end := 8 + int64(binary.LittleEndian.Uint32(head[4:]))
	if end != size {
		return nil, ErrMalformed
	}
	var out []block
	var bud budget
	for pos := int64(12); pos < end; {
		h, err := readAt(f, pos, 8, size)
		if err != nil {
			return nil, err
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		if !inFile(pos+8, n+n&1, size) {
			return nil, ErrMalformed
		}
		if string(h[:4]) == "EXIF" {
			if err := bud.take(n); err != nil {
				return nil, err
			}
			data, err := readAt(f, pos+8, n, size)
			if err != nil {
				return nil, err
			}
			off := pos + 8
			if bytes.HasPrefix(data, exifHeader) {
				off, data = off+6, data[6:]
			}
			out = append(out, block{off: off, tiff: data})
		}
		pos += 8 + n + n&1
	}
	return out, nil
}

// typeSize is the size in bytes of one value of each standard TIFF field type (1–12).
var typeSize = [...]uint64{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 6: 1, 7: 1, 8: 2, 9: 4, 10: 8, 11: 4, 12: 8}

// span is the byte range [start, end) of a TIFF block.
type span struct{ start, end uint64 }

func (a span) overlaps(b span) bool { return a.start < b.end && b.start < a.end }

// ifd is the span of the IFD at off (count, entries and next-IFD link), checked to fit in t
// and to start after the 8-byte header; n is its entry count.
func ifd(t []byte, bo binary.ByteOrder, off uint64) (s span, n uint64, err error) {
	if off < 8 || off+2 > uint64(len(t)) {
		return s, 0, ErrMalformed
	}
	n = uint64(bo.Uint16(t[off:]))
	s = span{off, off + 2 + 12*n + 4}
	if s.end > uint64(len(t)) {
		return s, 0, ErrMalformed
	}
	return s, n, nil
}

// pointer is the IFD offset held by the entry at e, which must be one LONG or IFD value.
func pointer(t []byte, bo binary.ByteOrder, e uint64) (uint64, error) {
	if typ := bo.Uint16(t[e+2:]); (typ != 4 && typ != 13) || bo.Uint32(t[e+4:]) != 1 {
		return 0, ErrMalformed
	}
	return uint64(bo.Uint32(t[e+8:])), nil
}

// stripTIFF zeroes the GPS IFD of t and its values, and removes IFD0's pointer to it (later
// entries and the next-IFD link move up). False when there is no pointer. Everything to be
// cleared is checked first: an error leaves t unchanged.
func stripTIFF(t []byte) (bool, error) {
	if len(t) < 8 {
		return false, ErrMalformed
	}
	var bo binary.ByteOrder
	switch string(t[:4]) {
	case "II*\x00":
		bo = binary.LittleEndian
	case "MM\x00*":
		bo = binary.BigEndian
	default:
		return false, ErrMalformed
	}
	// Walk the IFD chain, keeping the header and every IFD's structure safe from clearing.
	ifd0 := uint64(bo.Uint32(t[4:]))
	keep := []span{{0, 8}}
	var gpsEntry, n0 uint64
	seen := map[uint64]bool{}
	for off := ifd0; off != 0; {
		if seen[off] || len(seen) == maxIFDs {
			return false, ErrMalformed
		}
		seen[off] = true
		s, n, err := ifd(t, bo, off)
		if err != nil {
			return false, err
		}
		keep = append(keep, s)
		for i := range n {
			e := off + 2 + 12*i
			switch tag := bo.Uint16(t[e:]); {
			case tag == 0x8825 && off == ifd0:
				if gpsEntry != 0 { // a second GPS pointer
					return false, ErrMalformed
				}
				gpsEntry, n0 = e, n
			case tag == 0x8769: // the Exif IFD
				sub, err := pointer(t, bo, e)
				if err != nil {
					return false, err
				}
				subSpan, _, err := ifd(t, bo, sub)
				if err != nil {
					return false, err
				}
				keep = append(keep, subSpan)
			}
		}
		off = uint64(bo.Uint32(t[s.end-4:]))
	}
	if gpsEntry == 0 {
		return false, nil
	}
	gpsOff, err := pointer(t, bo, gpsEntry)
	if err != nil {
		return false, err
	}
	gpsSpan, gn, err := ifd(t, bo, gpsOff)
	if err != nil {
		return false, err
	}
	clearing := []span{gpsSpan}
	values := map[span]bool{}
	for i := range gn {
		e := gpsOff + 2 + 12*i
		typ := bo.Uint16(t[e+2:])
		if typ == 0 || int(typ) >= len(typeSize) {
			return false, ErrMalformed
		}
		size := typeSize[typ] * uint64(bo.Uint32(t[e+4:]))
		if size <= 4 { // stored in the entry itself
			continue
		}
		v := uint64(bo.Uint32(t[e+8:]))
		s := span{v, v + size}
		if s.end > uint64(len(t)) {
			return false, ErrMalformed
		}
		if !values[s] { // an exact duplicate of another value is allowed
			values[s] = true
			clearing = append(clearing, s)
		}
	}
	for i, c := range clearing {
		for _, k := range keep {
			if c.overlaps(k) {
				return false, ErrMalformed
			}
		}
		for _, o := range clearing[i+1:] {
			if c.overlaps(o) {
				return false, ErrMalformed
			}
		}
	}
	for _, c := range clearing {
		clear(t[c.start:c.end])
	}
	end := ifd0 + 2 + 12*n0 + 4
	copy(t[gpsEntry:end], t[gpsEntry+12:end])
	clear(t[end-12 : end])
	bo.PutUint16(t[ifd0:], uint16(n0-1))
	return true, nil
}

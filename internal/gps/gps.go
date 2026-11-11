// Package gps removes location data from the EXIF block of JPEG, PNG and WebP files. Only the
// EXIF block changes, in place: the GPS IFD's entries and values are zeroed and IFD0's pointer to
// it is removed, so every other offset stays valid and the image is never re-encoded.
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

// ErrMalformed is returned for a file whose structure or EXIF block cannot be read.
var ErrMalformed = errors.New("gps: malformed file")

const maxExif = 4 << 20 // an EXIF block above this is refused rather than read into memory

// block is a TIFF structure (an EXIF payload) found in a file.
type block struct {
	off     int64 // where tiff starts in the file
	tiff    []byte
	png     bool // an eXIf chunk: its CRC follows tiff
	changed bool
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
			crc := crc32.ChecksumIEEE(append([]byte("eXIf"), b.tiff...))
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

// readAt reads n bytes at off, which must lie within the file's size.
func readAt(f *os.File, off, n, size int64) ([]byte, error) {
	if off < 0 || n < 0 || n > size || off > size-n {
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

// jpegBlocks walks the segments before the image data for APP1 Exif segments.
func jpegBlocks(f *os.File, size int64) ([]block, error) {
	var out []block
	for pos := int64(2); ; {
		h, err := readAt(f, pos, 2, size)
		if err != nil {
			return nil, err
		}
		m := h[1]
		switch {
		case h[0] != 0xFF:
			return nil, ErrMalformed
		case m == 0xFF: // fill byte
			pos++
			continue
		case m == 0xDA || m == 0xD9: // start of scan, end of image
			return out, nil
		case m == 0x01 || m >= 0xD0 && m <= 0xD7: // no length
			pos += 2
			continue
		}
		l, err := readAt(f, pos+2, 2, size)
		if err != nil {
			return nil, err
		}
		n := int64(binary.BigEndian.Uint16(l))
		if n < 2 {
			return nil, ErrMalformed
		}
		seg, err := readAt(f, pos+4, n-2, size)
		if err != nil {
			return nil, err
		}
		if m == 0xE1 && bytes.HasPrefix(seg, exifHeader) {
			out = append(out, block{off: pos + 4 + 6, tiff: seg[6:]})
		}
		pos += 2 + n
	}
}

// pngBlocks walks the chunks up to IEND for eXIf.
func pngBlocks(f *os.File, size int64) ([]block, error) {
	var out []block
	for pos := int64(8); ; {
		h, err := readAt(f, pos, 8, size)
		if err != nil {
			return nil, err
		}
		n := int64(binary.BigEndian.Uint32(h))
		if pos+12+n > size {
			return nil, ErrMalformed
		}
		switch string(h[4:]) {
		case "eXIf":
			if n > maxExif {
				return nil, ErrMalformed
			}
			tiff, err := readAt(f, pos+8, n, size)
			if err != nil {
				return nil, err
			}
			out = append(out, block{off: pos + 8, tiff: tiff, png: true})
		case "IEND":
			return out, nil
		}
		pos += 12 + n
	}
}

// webpBlocks walks the RIFF chunks for EXIF (its payload sometimes starts with "Exif\0\0").
func webpBlocks(f *os.File, size int64, head []byte) ([]block, error) {
	end := 8 + int64(binary.LittleEndian.Uint32(head[4:]))
	if end > size {
		return nil, ErrMalformed
	}
	var out []block
	for pos := int64(12); pos+8 <= end; {
		h, err := readAt(f, pos, 8, size)
		if err != nil {
			return nil, err
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		if pos+8+n > end {
			return nil, ErrMalformed
		}
		if string(h[:4]) == "EXIF" {
			if n > maxExif {
				return nil, ErrMalformed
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

// typeSize is the size in bytes of one value of each TIFF field type (0: unknown).
var typeSize = [...]uint64{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 6: 1, 7: 1, 8: 2, 9: 4, 10: 8, 11: 4, 12: 8}

// stripTIFF zeroes the GPS IFD of t and its values, and removes IFD0's pointer to it (later
// entries and the next-IFD link move up). False when there is no pointer. On error t may be
// half changed; the caller then writes nothing.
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
	ifd0 := uint64(bo.Uint32(t[4:]))
	n, err := entries(t, bo, ifd0, true)
	if err != nil {
		return false, err
	}
	for i := range n {
		e := ifd0 + 2 + 12*i
		if bo.Uint16(t[e:]) != 0x8825 {
			continue
		}
		if err := zeroIFD(t, bo, uint64(bo.Uint32(t[e+8:]))); err != nil {
			return false, err
		}
		end := ifd0 + 2 + 12*n + 4
		copy(t[e:end], t[e+12:end])
		clear(t[end-12 : end])
		bo.PutUint16(t[ifd0:], uint16(n-1))
		return true, nil
	}
	return false, nil
}

// entries is the entry count of the IFD at off, checked to fit in t with (when next) its
// next-IFD link.
func entries(t []byte, bo binary.ByteOrder, off uint64, next bool) (uint64, error) {
	if off+2 > uint64(len(t)) {
		return 0, ErrMalformed
	}
	n := uint64(bo.Uint16(t[off:]))
	end := off + 2 + 12*n
	if next {
		end += 4
	}
	if end > uint64(len(t)) {
		return 0, ErrMalformed
	}
	return n, nil
}

// zeroIFD zeroes the IFD at off, its next-IFD link when present, and its out-of-line values.
func zeroIFD(t []byte, bo binary.ByteOrder, off uint64) error {
	n, err := entries(t, bo, off, false)
	if err != nil {
		return err
	}
	for i := range n {
		e := off + 2 + 12*i
		var size uint64
		if typ := bo.Uint16(t[e+2:]); int(typ) < len(typeSize) {
			size = typeSize[typ] * uint64(bo.Uint32(t[e+4:]))
		}
		if size > 4 {
			v := uint64(bo.Uint32(t[e+8:]))
			if v+size > uint64(len(t)) {
				return ErrMalformed
			}
			clear(t[v : v+size])
		}
	}
	clear(t[off:min(off+2+12*n+4, uint64(len(t)))])
	return nil
}

package gps

import (
	"encoding/binary"
	"slices"
)

const (
	maxChain   = 8    // IFDs in the chain from IFD0
	maxIFDs    = 32   // IFDs walked in all: the chain, Exif, Interop, SubIFDs and GPS
	maxSubIFDs = 8    // offsets in one SubIFDs entry
	maxEntries = 4096 // entries in all walked IFDs; real EXIF has a few hundred at most
)

// typeSize is the size in bytes of one value of each TIFF field type: 1–12 are the standard
// types, 13 is IFD (an offset, as LONG).
var typeSize = [...]uint64{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 6: 1, 7: 1, 8: 2, 9: 4, 10: 8, 11: 4, 12: 8, 13: 4}

// span is the byte range [start, end) of a TIFF block. write: Strip changes these bytes.
type span struct {
	start, end uint64
	write      bool
}

// tiff walks one TIFF block, recording every structure and value it finds as a span.
type tiff struct {
	t       []byte
	bo      binary.ByteOrder
	spans   []span
	seen    map[uint64]bool // IFD offsets walked
	entries int
}

// ifd records the IFD at off (count, entries and next-IFD link) and returns its entry count.
// Each IFD is walked once, after the 8-byte header, inside t.
func (w *tiff) ifd(off uint64, write bool) (uint64, error) {
	if off < 8 || off+2 > uint64(len(w.t)) || w.seen[off] || len(w.seen) == maxIFDs {
		return 0, ErrMalformed
	}
	w.seen[off] = true
	n := uint64(w.bo.Uint16(w.t[off:]))
	if w.entries += int(n); w.entries > maxEntries {
		return 0, ErrTooMuchExif
	}
	s := span{off, off + 2 + 12*n + 4, write}
	if s.end > uint64(len(w.t)) {
		return 0, ErrMalformed
	}
	w.spans = append(w.spans, s)
	return n, nil
}

// values records the out-of-line value of each of the n entries of the IFD at off. GPS values
// (write) must have a standard type, and one shared exactly by two entries is recorded once.
func (w *tiff) values(off, n uint64, write bool) error {
	var shared map[span]bool
	if write {
		shared = map[span]bool{}
	}
	for i := range n {
		e := off + 2 + 12*i
		typ := w.bo.Uint16(w.t[e+2:])
		if typ == 0 || int(typ) >= len(typeSize) || write && typ > 12 {
			return ErrMalformed
		}
		size := typeSize[typ] * uint64(w.bo.Uint32(w.t[e+4:]))
		if size <= 4 { // stored in the entry itself
			continue
		}
		v := uint64(w.bo.Uint32(w.t[e+8:]))
		s := span{v, v + size, write}
		if s.end > uint64(len(w.t)) {
			return ErrMalformed
		}
		if shared[s] {
			continue
		}
		if write {
			shared[s] = true
		}
		w.spans = append(w.spans, s)
	}
	return nil
}

// pointers are the IFD offsets held by the entry at e: type LONG or IFD, count 1, or for
// SubIFDs 1 to maxSubIFDs (stored out of line beyond one).
func (w *tiff) pointers(e uint64, many bool) ([]uint64, error) {
	typ, count := w.bo.Uint16(w.t[e+2:]), uint64(w.bo.Uint32(w.t[e+4:]))
	if (typ != 4 && typ != 13) || count < 1 || count > 1 && !many || count > maxSubIFDs {
		return nil, ErrMalformed
	}
	at := e + 8
	if count > 1 {
		at = uint64(w.bo.Uint32(w.t[e+8:]))
		if at+4*count > uint64(len(w.t)) {
			return nil, ErrMalformed
		}
	}
	offs := make([]uint64, count)
	for i := range offs {
		offs[i] = uint64(w.bo.Uint32(w.t[at+4*uint64(i):]))
	}
	return offs, nil
}

// subIFDs are the Exif (0x8769), Interop (0xA005) and SubIFDs (0x014A) IFDs the n entries of
// the IFD at off point to.
func (w *tiff) subIFDs(off, n uint64) ([]uint64, error) {
	var out []uint64
	for i := range n {
		e := off + 2 + 12*i
		switch w.bo.Uint16(w.t[e:]) {
		case 0x8769, 0xA005, 0x014A:
			offs, err := w.pointers(e, w.bo.Uint16(w.t[e:]) == 0x014A)
			if err != nil {
				return nil, err
			}
			out = append(out, offs...)
		}
	}
	return out, nil
}

// stripTIFF zeroes the GPS IFD of t and its values, and removes IFD0's pointer to it (later
// entries and the next-IFD link move up). False when there is no pointer.
//
// Every IFD reachable from IFD0 (its chain, Exif, Interop, SubIFDs) and every value they point
// to is recorded; IFD0 (rewritten), the GPS IFD and the GPS values are the bytes Strip changes.
// Any overlap between a changed range and anything else is refused, except two GPS entries
// sharing exactly the same value. Everything is checked first: an error leaves t unchanged.
func stripTIFF(t []byte) (bool, error) {
	if len(t) < 8 {
		return false, ErrMalformed
	}
	w := &tiff{t: t, seen: map[uint64]bool{}, spans: []span{{0, 8, false}}}
	switch string(t[:4]) {
	case "II*\x00":
		w.bo = binary.LittleEndian
	case "MM\x00*":
		w.bo = binary.BigEndian
	default:
		return false, ErrMalformed
	}
	ifd0 := uint64(w.bo.Uint32(t[4:]))
	var n0, gpsEntry uint64
	var subs []uint64
	for off, hops := ifd0, 0; off != 0; hops++ {
		if hops == maxChain {
			return false, ErrMalformed
		}
		n, err := w.ifd(off, off == ifd0)
		if err != nil {
			return false, err
		}
		if off == ifd0 {
			n0 = n
			for i := range n {
				if e := off + 2 + 12*i; w.bo.Uint16(t[e:]) == 0x8825 {
					if gpsEntry != 0 { // a second GPS pointer
						return false, ErrMalformed
					}
					gpsEntry = e
				}
			}
		}
		if err := w.values(off, n, false); err != nil {
			return false, err
		}
		more, err := w.subIFDs(off, n)
		if err != nil {
			return false, err
		}
		subs = append(subs, more...)
		off = uint64(w.bo.Uint32(t[off+2+12*n:]))
	}
	// Exif, Interop and SubIFDs, and the IFDs linked from them; bounded by maxIFDs, and an IFD
	// reached twice (a cycle or aliasing) is an error.
	for len(subs) > 0 {
		off := subs[0]
		subs = subs[1:]
		n, err := w.ifd(off, false)
		if err != nil {
			return false, err
		}
		if err := w.values(off, n, false); err != nil {
			return false, err
		}
		more, err := w.subIFDs(off, n)
		if err != nil {
			return false, err
		}
		subs = append(subs, more...)
		if next := uint64(w.bo.Uint32(t[off+2+12*n:])); next != 0 { // its own chain
			subs = append(subs, next)
		}
	}
	if gpsEntry == 0 {
		return false, nil
	}
	gps, err := w.pointers(gpsEntry, false)
	if err != nil {
		return false, err
	}
	gn, err := w.ifd(gps[0], true)
	if err != nil {
		return false, err
	}
	if err := w.values(gps[0], gn, true); err != nil {
		return false, err
	}
	if overlapping(w.spans) {
		return false, ErrMalformed
	}
	for _, s := range w.spans {
		if s.write && s.start != ifd0 {
			clear(t[s.start:s.end])
		}
	}
	end := ifd0 + 2 + 12*n0 + 4
	copy(t[gpsEntry:end], t[gpsEntry+12:end])
	clear(t[end-12 : end])
	w.bo.PutUint16(t[ifd0:], uint16(n0-1))
	return true, nil
}

// overlapping reports whether a write span overlaps any other span (sorted, O(n log n)).
func overlapping(spans []span) bool {
	slices.SortFunc(spans, func(a, b span) int {
		switch {
		case a.start < b.start:
			return -1
		case a.start > b.start:
			return 1
		}
		return 0
	})
	var maxEnd, maxWriteEnd uint64 // over the spans before the current one
	for _, s := range spans {
		if s.start < maxWriteEnd || s.write && s.start < maxEnd {
			return true
		}
		maxEnd = max(maxEnd, s.end)
		if s.write {
			maxWriteEnd = max(maxWriteEnd, s.end)
		}
	}
	return false
}

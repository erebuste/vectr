// Package vectrimport restores a Vectr export zip (files.json of httpapi.ExportFile entries, the
// bytes under files/<name>) into one user's account, with the same names, dates and protections.
// Zip entry names are never used as paths: each files.json name is checked, then looked up.
package vectrimport

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/httpapi"
	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/zipline"
)

type Skip struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type Report struct {
	Found    int    `json:"found"`
	Imported int    `json:"imported"`
	Skipped  []Skip `json:"skipped"`
	Unlisted int    `json:"unlisted,omitempty"`
	Note     string `json:"note,omitempty"`
}

const (
	// files.json is read entry by entry, but the decoder buffers one value (or a run of whitespace)
	// whole: this caps it. A real export takes a few hundred bytes per file.
	metaLimit  = 64 << 20
	maxEntries = 100_000 // zip entries besides files.json, and files.json records
	maxListed  = 1000    // skipped files listed in the report
	// The zip's central directory: about 50 bytes plus the name per entry, so maxEntries fit easily.
	maxDirectory = 64 << 20
)

var (
	errNotExport     = jobs.SafeError("This is not a Vectr export zip.")
	errBadMeta       = jobs.SafeError("files.json in the zip is not valid.")
	errMetaDamaged   = jobs.SafeError("files.json in the zip is damaged.")
	errMetaTooBig    = jobs.SafeError("files.json is larger than the limit of 64 MiB.")
	errTooManyFiles  = jobs.SafeError(fmt.Sprintf("The zip holds too many files (the limit is %d).", maxEntries))
	errTooManyListed = jobs.SafeError(fmt.Sprintf("files.json lists too many files (the limit is %d).", maxEntries))
	errNoSpace       = jobs.SafeError("There isn't enough free disk space to finish this import.")
)

var newZipReader = zip.NewReader // tests check it is not reached

// checkDirectory reads the zip's end records (finding them as archive/zip does: the last end
// signature whose comment fits) and refuses a directory of more than maxEntries+1 entries or
// maxDirectory bytes. Anything it cannot read is left for zip.NewReader to refuse.
func checkDirectory(r io.ReaderAt, size int64) error {
	const endLen, loc64Len, end64Len = 22, 20, 56
	tail := make([]byte, min(size, 65535+endLen))
	if _, err := r.ReadAt(tail, size-int64(len(tail))); err != nil {
		return errNotExport
	}
	le := binary.LittleEndian
	at := -1
	for i := len(tail) - endLen; i >= 0; i-- {
		if string(tail[i:i+4]) == "PK\x05\x06" && i+endLen+int(le.Uint16(tail[i+20:])) <= len(tail) {
			at = i
			break
		}
	}
	if at < 0 {
		return errNotExport
	}
	end := tail[at:]
	entries, dirSize, dirOffset := uint64(le.Uint16(end[10:])), uint64(le.Uint32(end[12:])), uint64(le.Uint32(end[16:]))
	// ZIP64, as archive/zip reads it: the locator just before the end record points at the
	// ZIP64 end record, which holds the real count, size and offset.
	endOffset := size - int64(len(tail)) + int64(at)
	if (entries == 0xffff || dirSize == 0xffff || dirOffset == 0xffffffff) && endOffset >= loc64Len {
		loc := make([]byte, loc64Len)
		if _, err := r.ReadAt(loc, endOffset-loc64Len); err == nil && string(loc[:4]) == "PK\x06\x07" &&
			le.Uint32(loc[4:]) == 0 && le.Uint32(loc[16:]) == 1 {
			rec := make([]byte, end64Len)
			off := le.Uint64(loc[8:])
			if off > uint64(size) {
				return errNotExport
			}
			if _, err := r.ReadAt(rec, int64(off)); err != nil || string(rec[:4]) != "PK\x06\x06" {
				return errNotExport
			}
			entries, dirSize, dirOffset = le.Uint64(rec[32:]), le.Uint64(rec[40:]), le.Uint64(rec[48:])
			endOffset = int64(off)
		}
	}
	if entries > maxEntries+1 || dirSize > maxDirectory {
		return errTooManyFiles
	}
	// The declared values are not what archive/zip trusts: it reads headers from the directory
	// start until one does not parse. That start is the declared offset, or the offset shifted by
	// the bytes before the zip (archive/zip picks by rules this check does not copy), so count the
	// real headers from both; either over the limit is refused.
	if dirSize > math.MaxInt64 || dirOffset > math.MaxInt64 {
		return errNotExport
	}
	base := endOffset - int64(dirSize) - int64(dirOffset)
	for _, start := range []int64{int64(dirOffset), base + int64(dirOffset)} {
		if start < 0 || start >= size {
			continue // archive/zip cannot start there either
		}
		if !fewHeaders(r, start, size) {
			return errTooManyFiles
		}
		if base == 0 {
			break // one start
		}
	}
	return nil
}

// fewHeaders walks the directory headers from start in constant memory and reports whether
// they stay within maxEntries+1 headers and maxDirectory bytes.
func fewHeaders(r io.ReaderAt, start, size int64) bool {
	br := bufio.NewReader(io.NewSectionReader(r, start, size-start))
	var count, read int64
	for {
		n, ok := dirHeader(br)
		if !ok {
			return true
		}
		if count, read = count+1, read+n; count > maxEntries+1 || read > maxDirectory {
			return false
		}
	}
}

// dirHeader reads one directory header's framing (the fixed 46 bytes, then the name, extra field
// and comment) and returns its length; false at anything else. It accepts more than archive/zip
// does, so it counts at least the headers archive/zip would read.
func dirHeader(r *bufio.Reader) (int64, bool) {
	var h [46]byte
	if _, err := io.ReadFull(r, h[:]); err != nil || binary.LittleEndian.Uint32(h[:]) != 0x02014b50 {
		return 0, false
	}
	le := binary.LittleEndian
	rest := int(le.Uint16(h[28:])) + int(le.Uint16(h[30:])) + int(le.Uint16(h[32:]))
	if n, _ := r.Discard(rest); n != rest {
		return 0, false
	}
	return int64(46 + rest), true
}

// metaReader reads files.json, telling a read past metaLimit and a damaged zip entry apart from EOF.
type metaReader struct {
	r io.Reader
	n int64
}

func (m *metaReader) Read(b []byte) (int, error) {
	n, err := m.r.Read(b)
	if m.n += int64(n); m.n > metaLimit {
		return n, errMetaTooBig
	}
	if err != nil && err != io.EOF {
		err = damaged{err}
	}
	return n, err
}

// metaError is the user-facing error for a failed files.json read or decode.
func metaError(err error) error {
	var d damaged
	switch {
	case errors.Is(err, errMetaTooBig):
		return errMetaTooBig
	case errors.As(err, &d):
		return errMetaDamaged
	}
	return errBadMeta
}

// Import copies every listed file not skipped into userID's account under the server settings.
// Skips are listed in the report; an error stops the run, and the report then covers the files
// handled so far. It takes the Zipline import's lock: one import at a time. room is how many
// bytes the unpacked files may take in all; the run stops with errNoSpace before going past it,
// since a small zip can unpack to far more than its own size.
func Import(ctx context.Context, zipPath string, userID int64, st *store.Store, sg *storage.Storage,
	settings store.ServerSettings, room int64) (rep Report, err error) {
	rep.Skipped = []Skip{}
	zf, err := os.Open(zipPath)
	if err != nil {
		return rep, err
	}
	defer zf.Close()
	info, err := zf.Stat()
	if err != nil {
		return rep, err
	}
	// zip.NewReader allocates every directory entry it is told of: check the count first.
	if err := checkDirectory(zf, info.Size()); err != nil {
		return rep, err
	}
	zr, err := newZipReader(zf, info.Size())
	if errors.Is(err, zip.ErrInsecurePath) { // the reader is still valid, and entry names are never paths
		err = nil
	}
	if err != nil {
		return rep, errNotExport
	}
	if len(zr.File) > maxEntries+1 {
		return rep, errTooManyFiles
	}
	var meta *zip.File
	entries := map[string][]*zip.File{}
	for _, f := range zr.File {
		if f.Name == "files.json" {
			if meta != nil {
				return rep, errNotExport
			}
			meta = f
		} else if name, ok := strings.CutPrefix(f.Name, "files/"); ok {
			entries[name] = append(entries[name], f)
		}
	}
	if meta == nil {
		return rep, errNotExport
	}
	unlock, err := zipline.LockImports(ctx, st)
	if err != nil {
		return rep, err
	}
	defer unlock()
	mr, err := meta.Open()
	if err != nil {
		return rep, errMetaDamaged
	}
	defer mr.Close()
	dec := json.NewDecoder(&metaReader{r: mr})
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return rep, metaError(err)
	}
	for dec.More() {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		if rep.Found == maxEntries {
			return rep, errTooManyListed
		}
		var e httpapi.ExportFile
		if err := dec.Decode(&e); err != nil {
			return rep, metaError(err)
		}
		rep.Found++
		skip, err := importOne(ctx, e, entries[e.Name], userID, st, sg, settings, &room)
		if err != nil {
			return rep, fmt.Errorf("import %q: %w", e.Name, err)
		}
		switch {
		case skip == "":
			rep.Imported++
		case len(rep.Skipped) < maxListed:
			rep.Skipped = append(rep.Skipped, Skip{Name: e.Name, Reason: skip})
		default:
			rep.Unlisted++
			rep.Note = fmt.Sprintf("Only the first %d skipped files are listed.", maxListed)
		}
	}
	// More stops at the closing bracket, at a syntax error and at a read error alike: only a
	// closing bracket followed by the end of the file (which also checks the zip's checksum) is a
	// complete files.json.
	if t, err := dec.Token(); err != nil || t != json.Delim(']') {
		return rep, metaError(err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return rep, metaError(err)
	}
	return rep, nil
}

// damaged marks a failure reading the zip, as opposed to writing the copy.
type damaged struct{ error }

type zipReader struct{ io.Reader }

func (r zipReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if err != nil && err != io.EOF {
		err = damaged{err}
	}
	return n, err
}

// importOne copies one file (temp, then row, then rename, as uploads do) or returns why it is skipped.
func importOne(ctx context.Context, e httpapi.ExportFile, zfs []*zip.File, userID int64, st *store.Store,
	sg *storage.Storage, settings store.ServerSettings, room *int64) (skip string, err error) {
	now := time.Now()
	switch {
	case !httpapi.SafeFileName(e.Name) || len(e.Name) > 255:
		return "name is not safe as a file name", nil
	case e.Missing || len(zfs) == 0:
		return "missing from the export", nil
	case len(zfs) > 1:
		return "the zip holds this name more than once", nil
	case !zfs[0].Mode().IsRegular():
		return "not a regular file", nil
	case e.PasswordHash != nil && !httpapi.ValidPasswordHash(*e.PasswordHash):
		// Never imported unprotected, and never with a hash that costs more than Vectr's own.
		return "password in a form Vectr cannot check", nil
	}
	for _, name := range []string{e.Name, e.OriginalName} {
		if msg := httpapi.DisabledExt(name, settings.DisabledExt); msg != "" {
			return msg, nil
		}
	}
	switch {
	case e.ExpiresAt != nil && !e.ExpiresAt.After(now):
		return "already expired", nil
	case e.MaxViews != nil && e.Views >= *e.MaxViews:
		return "view limit already reached", nil
	case zfs[0].UncompressedSize64 > uint64(settings.MaxUploadBytes):
		return "larger than the upload limit", nil
	}
	created, err := time.Parse(time.RFC3339, e.CreatedAt)
	if err != nil {
		return "creation date is not valid", nil
	}
	if _, err := st.FileByName(ctx, e.Name); err == nil {
		return "name is already taken", nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if zfs[0].UncompressedSize64 > uint64(max(*room, 0)) {
		return "", errNoSpace
	}
	rc, err := zfs[0].Open()
	if err != nil {
		return "damaged in the zip", nil
	}
	// The declared size can lie: the copy stops at the limit, and archive/zip refuses bytes past it.
	limit := min(settings.MaxUploadBytes, *room)
	tmp, size, err := sg.SaveTemp(zipReader{rc}, limit)
	rc.Close()
	var bad damaged
	switch {
	case errors.Is(err, storage.ErrTooBig) && limit < settings.MaxUploadBytes:
		return "", errNoSpace
	case errors.Is(err, storage.ErrTooBig):
		return "larger than the upload limit", nil
	case errors.As(err, &bad):
		return "damaged in the zip", nil
	case err != nil:
		return "", err
	}
	defer os.Remove(tmp) // a no-op once renamed
	*room -= size        // counted even if skipped below: the temp copy held the space meanwhile
	// Detected, not taken from files.json: the zip is untrusted.
	mt, err := httpapi.DetectMime(tmp, e.Name, settings.AssumeMime)
	if err != nil {
		return "", err
	}
	nf := store.NewFile{UserID: userID, Name: e.Name, OriginalName: e.OriginalName, Mime: mt,
		Kind: httpapi.KindOf(mt, e.Name), Size: size, Application: e.Application, PasswordHash: e.PasswordHash,
		MaxViews: e.MaxViews, ExpiresAt: e.ExpiresAt, CreatedAt: &created, Views: e.Views, KeepName: e.KeepName}
	sg.LockFiles()
	defer sg.UnlockFiles()
	f, err := st.InsertFile(ctx, nf)
	if errors.Is(err, store.ErrTaken) { // taken since the check; never overwrite
		return "name is already taken", nil
	}
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmp, sg.FilePath(e.Name)); err != nil {
		if derr := st.DeleteFile(context.WithoutCancel(ctx), f.ID); derr != nil {
			err = errors.Join(err, derr)
		}
		return "", err
	}
	return "", nil
}

// Package vectrimport restores a Vectr export zip (files.json of httpapi.ExportFile entries, the
// bytes under files/<name>) into one user's account, with the same names, dates and protections.
// Zip entry names are never used as paths: each files.json name is checked, then looked up.
package vectrimport

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
}

// ponytail: files.json is streamed entry by entry but one entry is decoded whole; this cap bounds a
// hostile one. Real exports stay far below it (about 300 bytes per file).
const metaLimit = 256 << 20

var (
	errNotExport = jobs.SafeError("This is not a Vectr export zip.")
	errBadMeta   = jobs.SafeError("files.json in the zip is not valid.")
)

// Import copies every listed file not skipped into userID's account under the server settings.
// Skips are listed in the report; an error stops the run, and the report then covers the files
// handled so far. It takes the Zipline import's lock: one import at a time.
func Import(ctx context.Context, zipPath string, userID int64, st *store.Store, sg *storage.Storage,
	settings store.ServerSettings) (rep Report, err error) {
	rep.Skipped = []Skip{}
	zr, err := zip.OpenReader(zipPath)
	if errors.Is(err, zip.ErrInsecurePath) { // the reader is still valid, and entry names are never paths
		err = nil
	}
	if err != nil {
		return rep, errNotExport
	}
	defer zr.Close()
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
		return rep, errBadMeta
	}
	defer mr.Close()
	dec := json.NewDecoder(io.LimitReader(mr, metaLimit))
	if t, err := dec.Token(); err != nil || t != json.Delim('[') {
		return rep, errBadMeta
	}
	for dec.More() {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		var e httpapi.ExportFile
		if err := dec.Decode(&e); err != nil {
			return rep, errBadMeta
		}
		rep.Found++
		skip, err := importOne(ctx, e, entries[e.Name], userID, st, sg, settings)
		if err != nil {
			return rep, fmt.Errorf("import %q: %w", e.Name, err)
		}
		if skip != "" {
			rep.Skipped = append(rep.Skipped, Skip{Name: e.Name, Reason: skip})
		} else {
			rep.Imported++
		}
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
	sg *storage.Storage, settings store.ServerSettings) (skip string, err error) {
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
	rc, err := zfs[0].Open()
	if err != nil {
		return "damaged in the zip", nil
	}
	// The declared size can lie: the copy stops at the limit, and archive/zip refuses bytes past it.
	tmp, size, err := sg.SaveTemp(zipReader{rc}, settings.MaxUploadBytes)
	rc.Close()
	var bad damaged
	switch {
	case errors.Is(err, storage.ErrTooBig):
		return "larger than the upload limit", nil
	case errors.As(err, &bad):
		return "damaged in the zip", nil
	case err != nil:
		return "", err
	}
	defer os.Remove(tmp) // a no-op once renamed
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

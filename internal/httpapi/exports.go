package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"syscall"

	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/store"
)

func (s *server) buildExport(ctx context.Context, j store.Job) (result any, err error) {
	if j.UserID == nil {
		return nil, jobs.SafeError("An export needs a user.")
	}
	if err := os.MkdirAll(s.Storage.ExportDir(), 0700); err != nil {
		return nil, s.exportFailure(j.ID, err)
	}
	partial, final := s.Storage.ExportPartialPath(j.ID), s.Storage.ExportPath(j.ID)
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, s.exportFailure(j.ID, err)
	}
	complete := false
	defer func() {
		f.Close()
		if !complete {
			for _, path := range []string{partial, final} {
				if e := os.Remove(path); e != nil && !errors.Is(e, os.ErrNotExist) {
					s.Logger.Printf("remove failed export %d: %v", j.ID, e)
				}
			}
		}
		if err != nil {
			err = s.exportFailure(j.ID, err)
		}
	}()
	var w io.Writer = f
	if s.ExportWriter != nil {
		w = s.ExportWriter(w)
	}
	if err = s.writeExport(ctx, w, *j.UserID); err != nil {
		return nil, err
	}
	if err = f.Sync(); err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = s.Rename(partial, final); err != nil {
		return nil, err
	}
	complete = true
	return jobs.Artifact{File: fmt.Sprintf("%d.zip", j.ID), Size: info.Size()}, nil
}

func (s *server) exportFailure(id int64, err error) error {
	s.Logger.Printf("build export %d: %v", id, err)
	if errors.Is(err, syscall.ENOSPC) {
		return syscall.ENOSPC
	}
	return jobs.SafeError("Could not write the export.")
}

func (s *server) createExport(w http.ResponseWriter, r *http.Request) {
	if s.Jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "Background jobs are unavailable.")
		return
	}
	u := userFrom(r)
	j, err := s.Jobs.Start(r.Context(), "export", &u.ID, nil)
	if errors.Is(err, jobs.ErrBusy) {
		writeError(w, http.StatusConflict, "An export is already running.")
		return
	}
	if err != nil {
		s.Logger.Printf("start export: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not start the export.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, j)
}

func (s *server) listExports(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.UserJobs(r.Context(), userFrom(r).ID, "export")
	if err != nil {
		s.Logger.Printf("list exports: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not list exports.")
		return
	}
	if list == nil {
		list = []store.Job{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, list)
}

func (s *server) ownedExport(w http.ResponseWriter, r *http.Request) (store.Job, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		notFound(w)
		return store.Job{}, false
	}
	j, err := s.Store.JobByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		notFound(w)
		return store.Job{}, false
	}
	if err != nil {
		s.Logger.Printf("lookup export: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not read the export.")
		return store.Job{}, false
	}
	if j.Kind != "export" || j.UserID == nil || *j.UserID != userFrom(r).ID {
		notFound(w)
		return store.Job{}, false
	}
	return j, true
}

func (s *server) downloadExport(w http.ResponseWriter, r *http.Request) {
	j, ok := s.ownedExport(w, r)
	if !ok {
		return
	}
	if j.State != "done" {
		notFound(w)
		return
	}
	// Derive the path from the numeric primary key, never from persisted job.file.
	f, err := os.Open(s.Storage.ExportPath(j.ID))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.Logger.Printf("open export %d: %v", j.ID, err)
		}
		notFound(w)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		plain(w, http.StatusInternalServerError, "Could not read the export.")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", contentDisposition("attachment", exportName(userFrom(r).Username, j.CreatedAt)))
	http.ServeContent(w, r, "", info.ModTime(), f)
}

func (s *server) deleteExport(w http.ResponseWriter, r *http.Request) {
	j, ok := s.ownedExport(w, r)
	if !ok {
		return
	}
	if j.State == "queued" || j.State == "running" {
		writeError(w, http.StatusConflict, "An export is still running.")
		return
	}
	for _, path := range []string{s.Storage.ExportPath(j.ID), s.Storage.ExportPartialPath(j.ID)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.Logger.Printf("delete export %d: %v", j.ID, err)
			writeError(w, http.StatusInternalServerError, "Could not delete the export.")
			return
		}
	}
	if err := s.Store.DeleteFinishedJob(r.Context(), j.ID); err != nil {
		s.Logger.Printf("delete export %d: %v", j.ID, err)
		writeError(w, http.StatusInternalServerError, "Could not delete the export.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

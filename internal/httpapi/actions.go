package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/store"
)

func (s *server) zeroFiles(w http.ResponseWriter, r *http.Request) {
	count, err := s.Store.ZeroFileCount(r.Context())
	if err != nil {
		s.Logger.Printf("count zero-byte files: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not count zero-byte files.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]int{"count": count})
}

func (s *server) startAction(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	allowed := ""
	switch kind {
	case "clear-zero", "clear-temp":
	case "requery-size":
		allowed = "deleteMissing"
	case "thumbnails":
		allowed = "all"
	default:
		writeError(w, http.StatusNotFound, "Unknown server action.")
		return
	}
	params := map[string]json.RawMessage{}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	err := d.Decode(&params)
	// An empty body requests the default behavior, like an empty object.
	if (err != nil && !errors.Is(err, io.EOF)) || params == nil || d.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "The action parameters are not valid.")
		return
	}
	for key, value := range params {
		value = bytes.TrimSpace(value)
		if allowed == "" || key != allowed || (!bytes.Equal(value, []byte("true")) && !bytes.Equal(value, []byte("false"))) {
			writeError(w, http.StatusBadRequest, "The action parameters are not valid.")
			return
		}
	}
	if s.Jobs == nil {
		writeError(w, http.StatusServiceUnavailable, "Background jobs are unavailable.")
		return
	}
	j, err := s.Jobs.Start(r.Context(), kind, nil, params)
	if errors.Is(err, jobs.ErrBusy) {
		writeError(w, http.StatusConflict, "This action is already running.")
		return
	}
	if err != nil {
		s.Logger.Printf("start action %s: %v", kind, err)
		writeError(w, http.StatusInternalServerError, "Could not start the action.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, j)
}

func (s *server) listActions(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.AdminJobs(r.Context())
	if err != nil {
		s.Logger.Printf("list actions: %v", err)
		writeError(w, http.StatusInternalServerError, "Could not list server actions.")
		return
	}
	if list == nil {
		list = []store.Job{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, list)
}

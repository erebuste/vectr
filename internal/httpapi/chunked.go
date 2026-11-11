package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/tagged/vectr/internal/store"
)

// Split uploads (spec §6 "Large files"): the client starts an upload, PUTs its pieces in any
// order (a piece sent again replaces the old one), asks which pieces arrived to resume, and
// completes it. Pieces live in Storage.UploadDir(id)/<index> until then.

func (s *server) startUpload(w http.ResponseWriter, r *http.Request) {
	opts, msg := parseOptions(r.Header)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	var in struct {
		Filename string
		Size     int64
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) != nil {
		writeError(w, http.StatusBadRequest, "Bad request.")
		return
	}
	if in.Size < 1 {
		writeError(w, http.StatusBadRequest, "Size must be at least 1 byte.")
		return
	}
	ctx := r.Context()
	limit, err := s.maxUploadBytes(ctx)
	if err != nil {
		s.saveFailed(w, "read max_upload_bytes", err)
		return
	}
	if in.Size > limit {
		tooBig(w, limit)
		return
	}
	if opts.Password != "" { // hash now: the plain password never reaches the database
		if opts.PasswordHash, err = HashPassword(opts.Password); err != nil {
			s.saveFailed(w, "hash password", err)
			return
		}
	}
	options, err := json.Marshal(opts)
	if err != nil {
		s.saveFailed(w, "encode options", err)
		return
	}
	u, err := s.Store.CreateUpload(ctx, userFrom(r).ID, in.Filename, in.Size, s.Config.ChunkBytes, options)
	if err != nil {
		s.saveFailed(w, "create upload", err)
		return
	}
	if err := os.Mkdir(s.Storage.UploadDir(u.ID), 0o755); err != nil {
		if derr := s.Store.DeleteUpload(context.WithoutCancel(ctx), u.ID); derr != nil {
			s.Logger.Printf("upload: delete upload %s after failed mkdir: %v", u.ID, derr)
		}
		s.saveFailed(w, "create upload folder", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": u.ID, "chunkBytes": u.ChunkBytes})
}

// ownUpload is the caller's upload id; an unknown id, a non-UUID or someone else's is 404.
func (s *server) ownUpload(w http.ResponseWriter, r *http.Request, id string) (store.Upload, bool) {
	u, err := s.Store.UploadByID(r.Context(), id)
	if err == nil && u.UserID != userFrom(r).ID {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "Upload not found.")
		return u, false
	}
	if err != nil {
		s.Logger.Printf("upload lookup: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return u, false
	}
	return u, true
}

func pieceCount(u store.Upload) int64 { return (u.Size + u.ChunkBytes - 1) / u.ChunkBytes }

func (s *server) piecePath(u store.Upload, i int64) string {
	return filepath.Join(s.Storage.UploadDir(u.ID), strconv.FormatInt(i, 10))
}

func (s *server) putPiece(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ownUpload(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	i, err := strconv.ParseInt(r.PathValue("index"), 10, 64)
	if err != nil || i < 0 || i >= pieceCount(u) {
		writeError(w, http.StatusBadRequest, "Piece index is out of range.")
		return
	}
	want := min(u.ChunkBytes, u.Size-i*u.ChunkBytes)
	f, err := os.CreateTemp(s.Storage.UploadDir(u.ID), ".part-*")
	if errors.Is(err, os.ErrNotExist) { // completed or cleaned up since the lookup
		writeError(w, http.StatusNotFound, "Upload not found.")
		return
	}
	if err != nil {
		s.saveFailed(w, "save piece", err)
		return
	}
	defer func() { f.Close(); os.Remove(f.Name()) }() // after the rename both are harmless no-ops
	// Read at most one byte more than expected: a too-long piece is refused, not stored whole.
	n, err := io.Copy(f, io.LimitReader(r.Body, want+1))
	if err != nil {
		s.saveFailed(w, "save piece", err)
		return
	}
	if n != want {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("Piece %d has the wrong size.", i))
		return
	}
	if err = f.Sync(); err == nil {
		if err = f.Close(); err == nil {
			err = os.Rename(f.Name(), s.piecePath(u, i))
		}
	}
	if err != nil {
		s.saveFailed(w, "save piece", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// received lists the pieces on disk, sorted.
func (s *server) received(u store.Upload) ([]int64, error) {
	entries, err := os.ReadDir(s.Storage.UploadDir(u.ID))
	if err != nil {
		return nil, err
	}
	got := []int64{}
	for _, e := range entries {
		if i, err := strconv.ParseInt(e.Name(), 10, 64); err == nil && i >= 0 && i < pieceCount(u) {
			got = append(got, i)
		}
	}
	slices.Sort(got)
	return got, nil
}

func (s *server) uploadStatus(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ownUpload(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	got, err := s.received(u)
	if err != nil {
		s.Logger.Printf("upload status: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chunkBytes": u.ChunkBytes, "received": got})
}

// completeUpload joins the pieces and finalizes the file. Any failure leaves the upload and its
// pieces as they were, so the client can retry.
func (s *server) completeUpload(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ownUpload(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	// ponytail: in-process lock, fine while compose runs one vectr; a DB claim column if it ever scales out.
	// A transaction lock would pin a pool connection for the whole join of a multi-GB file.
	if _, busy := s.completing.LoadOrStore(u.ID, struct{}{}); busy {
		writeError(w, http.StatusNotFound, "Upload not found.")
		return
	}
	defer s.completing.Delete(u.ID)
	if u, ok = s.ownUpload(w, r, u.ID); !ok { // completed by another request before the lock
		return
	}
	ctx := context.WithoutCancel(r.Context()) // a hang-up mid-join must not leave half a completion
	base, err := s.Store.Setting(ctx, "link_base_url")
	if err != nil {
		s.saveFailed(w, "read link_base_url", err)
		return
	}
	var opts UploadOptions
	if err := json.Unmarshal(u.Options, &opts); err != nil {
		s.saveFailed(w, "read upload options", err)
		return
	}
	got, err := s.received(u)
	if err != nil {
		s.saveFailed(w, "list pieces", err)
		return
	}
	if missing := missingPieces(got, pieceCount(u)); len(missing) > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Pieces are missing.", "missing": missing})
		return
	}
	tmp, err := s.joinPieces(u)
	if err != nil {
		s.saveFailed(w, "join pieces", err)
		return
	}
	f, err := s.finalize(ctx, userFrom(r), tmp, u.Filename, u.Size, opts)
	if err != nil {
		s.saveFailed(w, "finalize", err)
		return
	}
	// The file exists now, so the reply is a success even if the cleanup below fails.
	if err := s.Store.DeleteUpload(ctx, u.ID); err != nil {
		s.Logger.Printf("upload: delete upload %s: %v", u.ID, err) // the janitor retries row and folder
	} else if err := os.RemoveAll(s.Storage.UploadDir(u.ID)); err != nil {
		s.Logger.Printf("upload: remove pieces of %s: %v", u.ID, err)
	}
	uploaded(w, base, f)
}

// missingPieces are the indexes below n that are not in got (sorted).
func missingPieces(got []int64, n int64) []int64 {
	var missing []int64
	for i := int64(0); i < n; i++ {
		if len(got) > 0 && got[0] == i {
			got = got[1:]
		} else {
			missing = append(missing, i)
		}
	}
	return missing
}

// joinPieces streams the pieces in order into a new file in TmpDir. On error nothing is left.
func (s *server) joinPieces(u store.Upload) (path string, err error) {
	out, err := os.CreateTemp(s.Storage.TmpDir(), "upload-*")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			out.Close()
			os.Remove(out.Name())
		}
	}()
	var total int64
	for i := int64(0); i < pieceCount(u); i++ {
		n, err := appendFile(out, s.piecePath(u, i))
		if err != nil {
			return "", err
		}
		total += n
	}
	if total != u.Size {
		return "", fmt.Errorf("joined %d bytes, want %d", total, u.Size)
	}
	if err = out.Sync(); err != nil {
		return "", err
	}
	if err = out.Close(); err != nil {
		return "", err
	}
	return out.Name(), nil
}

func appendFile(w io.Writer, path string) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return io.Copy(w, f)
}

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
	"sync"

	"github.com/tagged/vectr/internal/store"
)

// Split uploads (spec §6 "Large files"): the client starts an upload, PUTs its pieces in any
// order (a piece sent again replaces the old one), asks which pieces arrived to resume, and
// completes it. Pieces live in Storage.UploadDir(id)/<index> until then.

// startUpload resolves and stores the upload's options now: later changes to the uploader or
// defaults do not affect it.
func (s *server) startUpload(w http.ResponseWriter, r *http.Request) {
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
	settings := s.settings(ctx)
	limit := settings.MaxUploadBytes
	if limit < 1 {
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	if !s.allowUpload(w, r, settings.RateLimit) {
		return
	}
	opts, ok := s.uploadOptions(w, r, settings)
	if !ok {
		return
	}
	if msg := disabledExt(in.Filename, settings.DisabledExt); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if in.Size > limit {
		tooBig(w, limit)
		return
	}
	if pieces(in.Size, s.Config.ChunkBytes) > maxPieces { // bounds the received/missing lists
		writeError(w, http.StatusBadRequest, "This file needs too many pieces. Ask the admin to raise VECTR_CHUNK_BYTES.")
		return
	}
	var err error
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

const maxPieces = 100000

// pieces is ceil(size/chunkBytes) for positive operands, without overflow.
func pieces(size, chunkBytes int64) int64 { return 1 + (size-1)/chunkBytes }

func pieceCount(u store.Upload) int64 { return pieces(u.Size, u.ChunkBytes) }

func (s *server) piecePath(u store.Upload, i int64) string {
	return filepath.Join(s.Storage.UploadDir(u.ID), strconv.FormatInt(i, 10))
}

func (s *server) putPiece(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ownUpload(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	if u.FileName != nil {
		writeError(w, http.StatusConflict, "This upload is already finished.")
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
	if u.FileName != nil {
		var opts UploadOptions
		if err := json.Unmarshal(u.Options, &opts); err != nil {
			s.saveFailed(w, "read upload options", err)
			return
		}
		base, err := s.savedLinkBase(r.Context(), userFrom(r), opts.Domain)
		if err != nil {
			s.Logger.Printf("upload status: %v", err)
			writeError(w, http.StatusInternalServerError, "Something went wrong.")
			return
		}
		settings := s.settings(r.Context())
		if settings.MaxUploadBytes < 1 {
			writeError(w, http.StatusInternalServerError, "Something went wrong.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"chunkBytes": u.ChunkBytes, "received": []int64{},
			"done": linkReply(base, settings.Route, *u.FileName)})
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
// pieces as they were, so the client can retry. It is idempotent: the row is kept with the new
// file's name (the janitor removes it after 24 h), so a retry after a proxy timeout, or a
// concurrent complete that waited for the lock, gets the same reply.
func (s *server) completeUpload(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ownUpload(w, r, r.PathValue("id"))
	if !ok {
		return
	}
	// ponytail: in-process lock, fine while compose runs one vectr; a DB claim column if it ever scales out.
	// A transaction lock would pin a pool connection for the whole join of a multi-GB file.
	defer s.completing.Lock(u.ID)()
	if u, ok = s.ownUpload(w, r, u.ID); !ok { // re-read: another complete may have finished it
		return
	}
	ctx := context.WithoutCancel(r.Context()) // a hang-up mid-join must not leave half a completion
	var opts UploadOptions
	if err := json.Unmarshal(u.Options, &opts); err != nil {
		s.saveFailed(w, "read upload options", err)
		return
	}
	base, err := s.savedLinkBase(ctx, userFrom(r), opts.Domain)
	if err != nil {
		s.saveFailed(w, "read upload domain", err)
		return
	}
	settings := s.settings(ctx)
	if settings.MaxUploadBytes < 1 {
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	if u.FileName != nil {
		f, err := s.Store.FileByName(ctx, *u.FileName)
		if errors.Is(err, store.ErrNotFound) { // finished, then the file was deleted
			writeError(w, http.StatusNotFound, "Upload not found.")
			return
		}
		if err != nil {
			s.saveFailed(w, "read finished file", err)
			return
		}
		uploaded(w, base, settings.Route, f)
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
	f, err := s.finalize(ctx, userFrom(r), tmp, u.Filename, u.Size, opts, settings)
	if err != nil {
		s.saveFailed(w, "finalize", err)
		return
	}
	// No success and no removing pieces until file_name is saved: otherwise a retry could not
	// learn the link. A retry after this failure makes a second copy; a duplicate beats a lost link.
	if err := s.Store.FinishUpload(ctx, u.ID, f.Name); err != nil {
		s.saveFailed(w, "record finished upload "+u.ID+" (file "+f.Name+" kept)", err)
		return
	}
	if err := s.RemoveAll(s.Storage.UploadDir(u.ID)); err != nil {
		s.Logger.Printf("upload: remove pieces of %s: %v", u.ID, err) // the janitor's sweep retries
	}
	uploaded(w, base, settings.Route, f)
}

// keyedMutex is a mutex per key; an entry lives only while someone holds or waits for it.
type keyedMutex struct {
	mu sync.Mutex
	m  map[string]*keyedEntry
}

type keyedEntry struct {
	sync.Mutex
	refs int // holders and waiters
}

// Lock locks key and returns its unlock.
func (k *keyedMutex) Lock(key string) (unlock func()) {
	k.mu.Lock()
	if k.m == nil {
		k.m = map[string]*keyedEntry{}
	}
	e := k.m[key]
	if e == nil {
		e = &keyedEntry{}
		k.m[key] = e
	}
	e.refs++
	k.mu.Unlock()
	e.Lock()
	return func() {
		e.Unlock()
		k.mu.Lock()
		if e.refs--; e.refs == 0 {
			delete(k.m, key)
		}
		k.mu.Unlock()
	}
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

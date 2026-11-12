// Package thumb generates thumbnails and silent video previews after uploads are stored.
package thumb

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tagged/vectr/internal/procutil"
	"github.com/tagged/vectr/internal/storage"
	"github.com/tagged/vectr/internal/store"
)

// Generate publishes complete outputs by rename. GIFs use their first frame; only videos
// have an MP4 preview and duration. Each external command has its own 60-second deadline.
func Generate(ctx context.Context, kind, src, thumbDst, previewDst string) (*int, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if kind != "image" && kind != "gif" && kind != "video" {
		return nil, fmt.Errorf("unsupported thumbnail kind %q", kind)
	}
	// Absolute paths prevent names from being interpreted as options or URL protocols.
	src, err := filepath.Abs(src)
	if err != nil {
		return nil, err
	}
	var duration *int
	seek := "0"
	if kind == "video" {
		out, err := command(ctx, "ffprobe", "-hide_banner", "-loglevel", "error",
			"-protocol_whitelist", "file", "-show_entries", "format=duration",
			"-of", "default=noprint_wrappers=1:nokey=1", "-i", src)
		if err != nil {
			return nil, err
		}
		seconds, err := strconv.ParseFloat(strings.TrimSpace(out), 64)
		if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 || seconds*1000 > math.MaxInt32 {
			return nil, fmt.Errorf("ffprobe returned invalid duration %q", strings.TrimSpace(out))
		}
		ms := int(math.Round(seconds * 1000))
		duration = &ms
		if seconds >= 1 {
			seek = "1"
		}
	}
	thumbTmp, err := tempOutput(thumbDst)
	if err != nil {
		return nil, err
	}
	defer os.Remove(thumbTmp)
	_, err = command(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
		"-protocol_whitelist", "file", "-threads", "1", "-i", src, "-ss", seek,
		"-map", "0:v:0", "-frames:v", "1", "-vf", "scale=320:-1", "-filter_threads", "1",
		"-threads", "1", "-c:v", "mjpeg", "-f", "image2", thumbTmp)
	if err != nil {
		return nil, err
	}
	if err := nonempty(thumbTmp); err != nil {
		return nil, err
	}
	if kind == "video" {
		previewTmp, err := tempOutput(previewDst)
		if err != nil {
			return nil, err
		}
		defer os.Remove(previewTmp)
		_, err = command(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
			"-protocol_whitelist", "file", "-threads", "1", "-i", src, "-t", "4", "-map", "0:v:0",
			"-vf", "scale=320:-2", "-filter_threads", "1", "-threads", "1", "-c:v", "libx264",
			"-pix_fmt", "yuv420p", "-an", "-movflags", "+faststart", "-f", "mp4", previewTmp)
		if err != nil {
			return nil, err
		}
		if err := nonempty(previewTmp); err != nil {
			return nil, err
		}
		if err := os.Rename(previewTmp, previewDst); err != nil {
			return nil, err
		}
	}
	if err := os.Rename(thumbTmp, thumbDst); err != nil {
		if kind == "video" {
			os.Remove(previewDst)
		}
		return nil, err
	}
	return duration, nil
}

func tempOutput(dst string) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(dst), ".thumb-*")
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func nonempty(path string) error {
	info, err := os.Stat(path)
	if err == nil && info.Size() == 0 {
		err = errors.New("ffmpeg produced an empty output")
	}
	return err
}

func command(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	var out, stderr procutil.BoundedOutput
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(stderr.Data)))
	}
	return string(out.Data), nil
}

// Queue is an in-process pool. Run once in a goroutine, and cancel its context to stop
// and join workers. Jobs not started at shutdown remain pending in the database for the
// next startup. Uploads use Enqueue; bulk work (startup, server actions, imports) uses
// Backfill, a pass that feeds pending rows from the database only to a worker with no
// upload waiting.
type Queue struct {
	store   *store.Store
	storage *storage.Storage
	workers int
	jobs    chan int64    // uploads; 1024 slots that bulk work never uses
	bulk    chan int64    // unbuffered: the backlog feeder hands one row to an idle worker
	wake    chan struct{} // one requested backlog pass: the coalesced "pending rows wait" flag
	mu      sync.Mutex
	idle    *sync.Cond
	pending int
	stopped bool
	batch   int // pending rows read per backlog query
}

func NewQueue(st *store.Store, sg *storage.Storage, workers int) *Queue {
	q := &Queue{store: st, storage: sg, workers: max(1, workers), jobs: make(chan int64, 1024), bulk: make(chan int64), wake: make(chan struct{}, 1), batch: 500}
	q.idle = sync.NewCond(&q.mu)
	return q
}

// Enqueue never waits for a worker or queue capacity. It also accepts jobs before Run.
func (q *Queue) Enqueue(fileID int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopped {
		return
	}
	select {
	case q.jobs <- fileID:
		q.pending++
	default:
		// Every slot is taken. The row stays pending, so a backlog pass picks it up once
		// workers have room; the upload never waits and its thumbnail is not lost.
		q.requestPass()
	}
}

// Backfill asks for one background pass over every pending thumbnail in the database. It
// never waits, and requests made while a pass is already queued share that pass. It also
// accepts requests before Run.
func (q *Queue) Backfill() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.stopped {
		q.requestPass()
	}
}

// requestPass queues one backlog pass unless one is already queued. Call with q.mu held.
func (q *Queue) requestPass() {
	select {
	case q.wake <- struct{}{}:
		q.pending++ // the pass itself; released when it has handed out every row
	default:
	}
}

// Wait is for tests: call after submitting work, with no concurrent producers.
func (q *Queue) Wait() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.pending != 0 {
		q.idle.Wait()
	}
}

func (q *Queue) add() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending++
}

func (q *Queue) finished() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending--
	if q.pending == 0 {
		q.idle.Broadcast()
	}
}

// feed runs the requested backlog passes. Rows queued twice are harmless: job skips any
// row that is no longer pending.
func (q *Queue) feed(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		}
		if err := q.pass(ctx); err != nil && ctx.Err() == nil {
			log.Printf("thumbnail backlog: %v", err)
		}
		q.finished() // the pass
		if ctx.Err() != nil {
			return
		}
	}
}

// pass hands every row pending at its start to idle workers. It reads q.batch ids at a time
// above a cursor and up to the highest id at its start, so memory stays constant whatever the
// backlog; rows added later are left to the next pass.
func (q *Queue) pass(ctx context.Context) error {
	upper, err := q.store.ActionFileUpperBound(ctx)
	if err != nil {
		return err
	}
	for after := int64(0); ; {
		ids, err := q.store.PendingThumbsPage(ctx, after, upper, q.batch)
		if err != nil {
			return err
		}
		for _, id := range ids {
			q.add()
			select {
			case q.bulk <- id:
			case <-ctx.Done():
				q.finished() // this row
				return ctx.Err()
			}
		}
		if len(ids) < q.batch {
			return nil
		}
		after = ids[len(ids)-1]
	}
}

func (q *Queue) Run(ctx context.Context) {
	var workers sync.WaitGroup
	workers.Go(func() { q.feed(ctx) })
	for range q.workers {
		workers.Go(func() {
			for ctx.Err() == nil {
				var id int64
				select {
				case id = <-q.jobs: // uploads go first
				default:
					select {
					case <-ctx.Done():
						return
					case id = <-q.jobs:
					case id = <-q.bulk:
					}
				}
				q.job(ctx, id)
			}
		})
	}
	workers.Wait()
	q.mu.Lock()
	defer q.mu.Unlock()
	q.stopped = true
	// These jobs never started; keep their rows pending so startup can recover them.
	for len(q.jobs) > 0 {
		<-q.jobs
		q.pending--
	}
	if len(q.wake) > 0 {
		<-q.wake
		q.pending--
	}
	q.idle.Broadcast()
}

func (q *Queue) job(ctx context.Context, id int64) {
	defer q.finished()
	var err error
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
		if err != nil {
			log.Printf("thumbnail %d: %v", id, err)
			// Shutdown must still record a failed job, with a bounded database operation.
			failedCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if e := q.store.SetThumb(failedCtx, id, "failed", nil); e != nil {
				log.Printf("thumbnail %d: record failure: %v", id, e)
			}
		}
	}()
	var f store.File
	f, err = q.store.FileByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		err = nil // deleted while queued
		return
	}
	if err != nil || f.ThumbState != "pending" {
		return
	}
	var duration *int
	duration, err = Generate(ctx, f.Kind, q.storage.FilePath(f.Name), q.storage.ThumbPath(f.Name), q.storage.PreviewPath(f.Name))
	if err == nil {
		// Cleanup removes the original first. If it disappeared during encoding, remove
		// outputs we may have published after that cleanup passed their paths.
		if _, err = os.Stat(q.storage.FilePath(f.Name)); err != nil {
			for _, path := range []string{q.storage.ThumbPath(f.Name), q.storage.PreviewPath(f.Name)} {
				if e := os.Remove(path); e != nil && !errors.Is(e, os.ErrNotExist) {
					err = errors.Join(err, e)
				}
			}
		}
	}
	if err == nil {
		err = q.store.SetThumb(ctx, id, "done", duration)
	}
}

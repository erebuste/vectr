// Package jobs runs durable, registered jobs in one Vectr process.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/tagged/vectr/internal/store"
)

var ErrBusy = errors.New("a job of this kind is already active")

// SafeError is an explicitly user-facing failure. Never construct it from external
// errors: those can contain database queries, credentials or filesystem paths.
type SafeError string

func (e SafeError) Error() string { return string(e) }

// Artifact is an optional handler result for jobs that produce a downloadable file.
// File is a name relative to that kind's storage directory, never a user supplied path.
type Artifact struct {
	File string `json:"file"`
	Size int64  `json:"size"`
}

type handler func(context.Context, store.Job) (any, error)

type Runner struct {
	store    *store.Store
	now      func() time.Time
	Logger   *log.Logger
	mu       sync.Mutex
	handlers map[string]handler
	queue    []store.Job
	wake     chan struct{}
	stopped  bool
	wg       sync.WaitGroup
}

// New recovers interrupted jobs synchronously. Create one runner per process,
// before calling Start or serving requests; Run owns its background context.
func New(ctx context.Context, st *store.Store, now func() time.Time) (*Runner, error) {
	if now == nil {
		now = time.Now
	}
	if err := st.FailStaleJobs(ctx, now()); err != nil {
		return nil, fmt.Errorf("recover jobs: %w", err)
	}
	return &Runner{store: st, now: now, Logger: log.Default(), handlers: make(map[string]handler), wake: make(chan struct{}, 1)}, nil
}

func (r *Runner) Register(kind string, fn func(context.Context, store.Job) (any, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if kind == "" || fn == nil {
		panic("jobs: kind and handler are required")
	}
	if _, exists := r.handlers[kind]; exists {
		panic("jobs: kind already registered")
	}
	r.handlers[kind] = fn
}

func (r *Runner) Start(ctx context.Context, kind string, userID *int64, params any) (store.Job, error) {
	return r.StartWith(ctx, kind, params, func(b json.RawMessage, now time.Time) (store.Job, bool, error) {
		j, err := r.store.CreateJob(ctx, kind, userID, b, now)
		return j, true, err
	})
}

// StartWith is Start with the row made by create, which may record it elsewhere in the same
// transaction. The job is queued only after create returns, and only when it reports a new job
// (fresh); an existing one is returned as is.
func (r *Runner) StartWith(ctx context.Context, kind string, params any,
	create func(params json.RawMessage, now time.Time) (j store.Job, fresh bool, err error)) (store.Job, error) {
	if params == nil {
		params = struct{}{}
	}
	b, err := json.Marshal(params)
	if err != nil {
		return store.Job{}, fmt.Errorf("job params: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return store.Job{}, errors.New("the job runner has stopped")
	}
	if r.handlers[kind] == nil {
		return store.Job{}, errors.New("unknown job kind")
	}
	j, fresh, err := create(b, r.now())
	if errors.Is(err, store.ErrTaken) {
		return store.Job{}, ErrBusy
	}
	if err != nil || !fresh {
		return j, err
	}
	r.wg.Add(1)
	r.queue = append(r.queue, j)
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return j, nil
}

// Run executes queued jobs serially, keeping disk and CPU use bounded. On shutdown
// it fails pending jobs and lets the active handler observe cancellation.
func (r *Runner) Run(ctx context.Context) {
	for {
		r.mu.Lock()
		if ctx.Err() != nil {
			r.stopped = true
		}
		if len(r.queue) == 0 {
			stop := r.stopped
			r.mu.Unlock()
			if stop {
				return
			}
			select {
			case <-ctx.Done():
			case <-r.wake:
			}
			continue
		}
		j := r.queue[0]
		r.queue[0] = store.Job{}
		r.queue = r.queue[1:]
		fn := r.handlers[j.Kind]
		r.mu.Unlock()
		r.runOne(ctx, j, fn)
	}
}

func (r *Runner) runOne(ctx context.Context, j store.Job, fn handler) {
	defer r.wg.Done()
	var result any
	err := ctx.Err()
	if err == nil {
		err = r.store.RunJob(ctx, j.ID)
	}
	if err == nil {
		j.State = "running"
		result, err = r.invoke(ctx, j, fn)
	}
	b := json.RawMessage(`{}`)
	var file *string
	var size *int64
	_, artifact := result.(Artifact)
	// Maintenance handlers may return useful progress with a failure. Failed
	// artifacts retain the existing empty result and cannot expose a download.
	if err == nil || result != nil && !artifact {
		var marshalErr error
		b, marshalErr = json.Marshal(result)
		if marshalErr != nil {
			b = json.RawMessage(`{}`)
			err = errors.Join(err, marshalErr)
		}
	}
	if err == nil {
		if a, ok := result.(Artifact); ok {
			file, size = &a.File, &a.Size
		}
	}
	var reason *string
	if err != nil {
		r.Logger.Printf("job %d (%s): %v", j.ID, j.Kind, err)
		message := "The job failed unexpectedly."
		var safe SafeError
		if errors.Is(err, syscall.ENOSPC) {
			message = "The server is out of disk space."
		} else if errors.As(err, &safe) {
			message = safe.Error()
		}
		reason = &message
		file, size = nil, nil
	}
	// The request or process context may already be canceled; persist the outcome
	// with a bounded independent context before Wait reports completion.
	finishCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.store.FinishJob(finishCtx, j.ID, b, file, size, reason, r.now()); err != nil {
		r.Logger.Printf("finish job %d: %v", j.ID, err)
	}
}

func (r *Runner) invoke(ctx context.Context, j store.Job, fn handler) (result any, err error) {
	defer func() {
		if p := recover(); p != nil {
			r.Logger.Printf("job %d (%s) panic: %v\n%s", j.ID, j.Kind, p, debug.Stack())
			result, err = nil, errors.New("The job failed unexpectedly.")
		}
	}()
	return fn(ctx, j)
}

// Wait waits for all accepted jobs. Call after Start, before allowing new starts
// when using it as a completion barrier (as in tests and orderly shutdown).
func (r *Runner) Wait() { r.wg.Wait() }

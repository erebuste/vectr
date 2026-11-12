package jobs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/jobs"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
)

func TestRunnerOneAtATimePerUser(t *testing.T) {
	e := testutil.New(t)
	u, err := e.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var first sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	e.Jobs.Register("blocked", func(ctx context.Context, j store.Job) (any, error) {
		first.Do(func() { close(entered) })
		select {
		case <-release:
			return map[string]bool{"ok": true}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	ctx := context.Background()
	j, err := e.Jobs.Start(ctx, "blocked", &u.ID, map[string]string{"input": "value"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("job never started")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.Jobs.Start(ctx, "blocked", &u.ID, nil); !errors.Is(err, jobs.ErrBusy) {
				t.Errorf("same user: %v", err)
			}
		}()
	}
	wg.Wait()
	e.NewUser(t, "alice")
	alice, err := e.Store.UserByName(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Jobs.Start(ctx, "blocked", &alice.ID, nil); err != nil {
		t.Fatalf("other user: %v", err)
	}
	if _, err := e.Jobs.Start(ctx, "blocked", nil, nil); err != nil {
		t.Fatalf("nil user: %v", err)
	}
	if _, err := e.Jobs.Start(ctx, "blocked", nil, nil); !errors.Is(err, jobs.ErrBusy) {
		t.Fatalf("nil user busy: %v", err)
	}
	e.Jobs.Register("other", func(context.Context, store.Job) (any, error) { return nil, nil })
	if _, err := e.Jobs.Start(ctx, "other", &u.ID, nil); err != nil {
		t.Fatalf("other kind: %v", err)
	}
	once.Do(func() { close(release) })
	e.Jobs.Wait()
	j, err = e.Store.JobByID(ctx, j.ID)
	var result map[string]bool
	if err != nil || j.State != "done" || json.Unmarshal(j.Result, &result) != nil || !result["ok"] || j.FinishedAt == nil {
		t.Fatalf("finished: %+v %v", j, err)
	}
	var params map[string]string
	if json.Unmarshal(j.Params, &params) != nil || params["input"] != "value" {
		t.Fatalf("params: %s", j.Params)
	}
	if _, err := e.Jobs.Start(ctx, "blocked", &u.ID, nil); err != nil {
		t.Fatalf("start after completion: %v", err)
	}
	e.Jobs.Wait()
}

func TestRunnerStaleJobsMarkedFailed(t *testing.T) {
	e := testutil.New(t)
	ctx := context.Background()
	for _, state := range []string{"queued", "running", "done", "failed"} {
		if _, err := e.Store.Pool.Exec(ctx, `INSERT INTO jobs(kind,state) VALUES($1,$2)`, state, state); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := jobs.New(ctx, e.Store, e.Clock.Now); err != nil {
		t.Fatal(err)
	}
	rows, err := e.Store.Pool.Query(ctx, `SELECT kind,state,error,finished_at FROM jobs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind, state string
		var reason *string
		var at *time.Time
		if err := rows.Scan(&kind, &state, &reason, &at); err != nil {
			t.Fatal(err)
		}
		if kind == "queued" || kind == "running" {
			if state != "failed" || reason == nil || *reason == "" || at == nil || !at.Equal(e.Clock.Now()) {
				t.Fatalf("stale: %s %s %v %v", kind, state, reason, at)
			}
		} else if kind != state {
			t.Fatalf("finished job changed: %s %s", kind, state)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerFailureAndUnknownKind(t *testing.T) {
	e := testutil.New(t)
	var logs bytes.Buffer
	e.Jobs.Logger = log.New(&logs, "", 0)
	ctx := context.Background()
	if _, err := e.Jobs.Start(ctx, "unknown", nil, nil); err == nil {
		t.Fatal("unregistered job accepted")
	}
	e.Jobs.Register("fail", func(context.Context, store.Job) (any, error) { return nil, errors.New("A plain failure.") })
	j, err := e.Jobs.Start(ctx, "fail", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	if !strings.Contains(logs.String(), "A plain failure.") {
		t.Fatalf("real failure not logged: %s", logs.String())
	}
	j, err = e.Store.JobByID(ctx, j.ID)
	if err != nil || j.State != "failed" || j.Error == nil || *j.Error != "The job failed unexpectedly." {
		t.Fatalf("failed: %+v %v", j, err)
	}
}

func TestRunnerUserSafeError(t *testing.T) {
	e := testutil.New(t)
	e.Jobs.Register("safe", func(context.Context, store.Job) (any, error) {
		return nil, fmt.Errorf("handler: %w", jobs.SafeError("The source file is unavailable."))
	})
	j, err := e.Jobs.Start(context.Background(), "safe", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	j, err = e.Store.JobByID(context.Background(), j.ID)
	if err != nil || j.Error == nil || *j.Error != "The source file is unavailable." {
		t.Fatalf("safe error: %+v %v", j, err)
	}
}

func TestRunnerShutdownFailsActiveAndQueued(t *testing.T) {
	e := testutil.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := jobs.New(ctx, e.Store, e.Clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	r.Register("active", func(ctx context.Context, _ store.Job) (any, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	r.Register("pending", func(context.Context, store.Job) (any, error) {
		t.Error("queued job ran after shutdown")
		return nil, nil
	})
	first, err := r.Start(ctx, "active", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.Start(ctx, "pending", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not stop")
	}
	r.Wait()
	for _, id := range []int64{first.ID, second.ID} {
		j, err := e.Store.JobByID(context.Background(), id)
		if err != nil || j.State != "failed" || j.FinishedAt == nil || j.Error == nil {
			t.Fatalf("shutdown outcome: %+v %v", j, err)
		}
	}
	if _, err := r.Start(context.Background(), "pending", nil, nil); err == nil {
		t.Fatal("stopped runner accepted a job")
	}
}

func TestRunnerHandlerPanicDoesNotStopQueue(t *testing.T) {
	e := testutil.New(t)
	var logs bytes.Buffer
	e.Jobs.Logger = log.New(&logs, "", 0)
	e.Jobs.Register("panic", func(context.Context, store.Job) (any, error) { panic("injected failure") })
	e.Jobs.Register("next", func(context.Context, store.Job) (any, error) { return map[string]bool{"continued": true}, nil })
	ctx := context.Background()
	first, err := e.Jobs.Start(ctx, "panic", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.Jobs.Start(ctx, "next", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	if !strings.Contains(logs.String(), "injected failure") || !strings.Contains(logs.String(), "runtime/debug.Stack") {
		t.Fatalf("panic value and stack not logged: %s", logs.String())
	}
	j, err := e.Store.JobByID(ctx, first.ID)
	if err != nil || j.State != "failed" || j.Error == nil || *j.Error != "The job failed unexpectedly." {
		t.Fatalf("panic outcome: %+v %v", j, err)
	}
	j, err = e.Store.JobByID(ctx, second.ID)
	if err != nil || j.State != "done" {
		t.Fatalf("queue did not continue: %+v %v", j, err)
	}
}

func TestRunnerFailedArtifactKeepsExportBehaviour(t *testing.T) {
	e := testutil.New(t)
	e.Jobs.Register("failed-artifact", func(context.Context, store.Job) (any, error) {
		return jobs.Artifact{File: "partial.zip", Size: 123}, jobs.SafeError("The export could not be completed.")
	})
	j, err := e.Jobs.Start(context.Background(), "failed-artifact", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.Jobs.Wait()
	j, err = e.Store.JobByID(context.Background(), j.ID)
	if err != nil || j.State != "failed" || j.File != nil || j.Size != nil || string(j.Result) != "{}" || j.Error == nil || *j.Error != "The export could not be completed." {
		t.Fatalf("failed artifact became available or its text changed: %+v %v", j, err)
	}
}

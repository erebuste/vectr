package thumb_test

import (
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tagged/vectr/internal/procutil"
	"github.com/tagged/vectr/internal/store"
	"github.com/tagged/vectr/internal/testutil"
	"github.com/tagged/vectr/internal/thumb"
)

func outputs(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	return filepath.Join(dir, "thumb.jpg"), filepath.Join(dir, "preview.mp4")
}

func checkJPEG(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	im, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if im.Bounds().Dx() != 320 || im.Bounds().Dy() != 180 {
		t.Fatalf("JPEG bounds %v, want 320x180", im.Bounds())
	}
}

func TestGeneratePNG(t *testing.T) {
	dst, preview := outputs(t)
	duration, err := thumb.Generate(context.Background(), "image", "testdata/sample.png", dst, preview)
	if err != nil {
		t.Fatal(err)
	}
	if duration != nil {
		t.Fatalf("duration = %v", *duration)
	}
	checkJPEG(t, dst)
	if _, err := os.Stat(preview); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview: %v", err)
	}
}

func TestGenerateGIF(t *testing.T) {
	dst, preview := outputs(t)
	duration, err := thumb.Generate(context.Background(), "gif", "testdata/sample.gif", dst, preview)
	if err != nil {
		t.Fatal(err)
	}
	if duration != nil {
		t.Fatal("GIF has duration")
	}
	checkJPEG(t, dst)
	if _, err := os.Stat(preview); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview: %v", err)
	}
}

type mediaStream struct {
	CodecType string `json:"codec_type"`
	CodecName string `json:"codec_name"`
	Width     int    `json:"width"`
}

func probe(t *testing.T, path string) (float64, []mediaStream) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "stream=codec_type,codec_name,width:format=duration", "-of", "json", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Streams []mediaStream `json:"streams"`
		Format  struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	duration, err := strconv.ParseFloat(p.Format.Duration, 64)
	if err != nil {
		t.Fatal(err)
	}
	return duration, p.Streams
}

func TestGenerateVideo(t *testing.T) {
	fixtureDuration, sourceStreams := probe(t, "testdata/sample.mp4")
	audio := false
	for _, s := range sourceStreams {
		audio = audio || s.CodecType == "audio"
	}
	if !audio {
		t.Fatal("fixture must contain audio")
	}
	dst, preview := outputs(t)
	duration, err := thumb.Generate(context.Background(), "video", "testdata/sample.mp4", dst, preview)
	if err != nil {
		t.Fatal(err)
	}
	if duration == nil || abs(*duration-int(fixtureDuration*1000)) > 200 {
		t.Fatalf("duration = %v, fixture %f", duration, fixtureDuration)
	}
	checkJPEG(t, dst)
	seconds, streams := probe(t, preview)
	if seconds > 4.1 || seconds < 1.8 {
		t.Fatalf("preview duration %f", seconds)
	}
	if len(streams) != 1 || streams[0].CodecType != "video" || streams[0].CodecName != "h264" || streams[0].Width != 320 {
		t.Fatalf("preview streams %+v", streams)
	}
	b, err := os.ReadFile(preview)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Index(string(b), "moov") < 0 || strings.Index(string(b), "moov") > strings.Index(string(b), "mdat") {
		t.Fatal("preview is not faststart")
	}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func checkEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("leftover outputs/temp files: %v", entries)
	}
}

func TestGenerateCorruptImage(t *testing.T) {
	dst, preview := outputs(t)
	_, err := thumb.Generate(context.Background(), "image", "testdata/broken.png", dst, preview)
	if err == nil { // refused by the size probe (no readable size) before ffmpeg runs

		t.Fatalf("error = %v", err)
	}
	checkEmpty(t, filepath.Dir(dst))
}

func TestGenerateTruncatedVideo(t *testing.T) {
	dst, preview := outputs(t)
	start := time.Now()
	_, err := thumb.Generate(context.Background(), "video", "testdata/broken.mp4", dst, preview)
	if err == nil || time.Since(start) > 60*time.Second {
		t.Fatalf("error = %v, elapsed %v", err, time.Since(start))
	}
	checkEmpty(t, filepath.Dir(dst))
}

func TestGenerateHonoursTimeout(t *testing.T) {
	dst, preview := outputs(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	start := time.Now()
	_, err := thumb.Generate(ctx, "image", "testdata/sample.png", dst, preview)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("error = %v, elapsed %v", err, time.Since(start))
	}
	checkEmpty(t, filepath.Dir(dst))
}

func TestGenerateKillsRunningProcess(t *testing.T) {
	bin := t.TempDir()
	pidFile := filepath.Join(bin, "pid")
	// exec replaces the shell: the PID is the process CommandContext must reap.
	script := "#!/bin/sh\necho $$ > '" + pidFile + "'\nexec /bin/sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dst, preview := outputs(t)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, err := thumb.Generate(ctx, "image", "testdata/sample.png", dst, preview)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v", err)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Signal(syscall.Signal(0)); err == nil {
		t.Fatal("child process still alive")
	}
	checkEmpty(t, filepath.Dir(dst))
}

func TestGenerateShortAndLongVideo(t *testing.T) {
	for _, tc := range []struct {
		name, length      string
		wantMS, previewMS int
	}{
		{"short", "0.4", 400, 400}, {"long", "6", 6000, 4000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "source.mp4")
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-stream_loop", "-1", "-i", "testdata/sample.mp4", "-t", tc.length, "-an", "-c:v", "libx264", src)
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v: %s", err, b)
			}
			dst, preview := outputs(t)
			duration, err := thumb.Generate(ctx, "video", src, dst, preview)
			if err != nil {
				t.Fatal(err)
			}
			if duration == nil || abs(*duration-tc.wantMS) > 100 {
				t.Fatalf("duration %v, want %d ms", duration, tc.wantMS)
			}
			checkJPEG(t, dst) // seeking to 1 s would leave no frame in the short fixture
			seconds, _ := probe(t, preview)
			if abs(int(seconds*1000)-tc.previewMS) > 100 {
				t.Fatalf("preview %f s", seconds)
			}
		})
	}
}

func TestGenerateCleansUpOnPublishFailure(t *testing.T) {
	dst, preview := outputs(t)
	if err := os.Mkdir(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := thumb.Generate(context.Background(), "video", "testdata/sample.mp4", dst, preview)
	if err == nil {
		t.Fatal("expected rename onto directory to fail")
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	checkEmpty(t, filepath.Dir(dst))
}

// pendingRows inserts n pending image rows with no original (each job fails quickly).
func pendingRows(t *testing.T, env *testutil.Env, prefix string, n int) []int64 {
	t.Helper()
	ctx := context.Background()
	admin, err := env.Store.UserByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := range n {
		f, err := env.Store.InsertFile(ctx, store.NewFile{UserID: admin.ID, Name: prefix + strconv.Itoa(i) + ".png", OriginalName: "x.png", Mime: "image/png", Kind: "image", Size: 1})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, f.ID)
	}
	return ids
}

func runQueue(t *testing.T, q *thumb.Queue) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); q.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

func wantProcessed(t *testing.T, env *testutil.Env, ids []int64) {
	t.Helper()
	for _, id := range ids {
		f, err := env.Store.FileByID(context.Background(), id)
		if err != nil || f.ThumbState == "pending" {
			t.Fatalf("row %d never processed: %+v %v", id, f, err)
		}
	}
}

// A backlog page holds at most limit rows, in id order, after the cursor and up to the bound.
func TestPendingThumbsPage(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	ids := pendingRows(t, env, "page", 3)
	upper := ids[2]
	pendingRows(t, env, "later", 1) // above the bound
	page, err := env.Store.PendingThumbsPage(ctx, 0, upper, 2)
	if err != nil || len(page) != 2 || page[0] != ids[0] || page[1] != ids[1] {
		t.Fatalf("first page %v %v", page, err)
	}
	page, err = env.Store.PendingThumbsPage(ctx, ids[1], upper, 2)
	if err != nil || len(page) != 1 || page[0] != ids[2] {
		t.Fatalf("second page %v %v", page, err)
	}
}

// A backlog pass reads the pending rows page by page and reaches all of them.
func TestQueueBackfillPages(t *testing.T) {
	env := testutil.New(t)
	ids := pendingRows(t, env, "paged", 5)
	q := thumb.NewQueue(env.Store, env.Storage, 1)
	thumb.SetBatch(q, 2)
	q.Backfill()
	runQueue(t, q)
	q.Wait()
	wantProcessed(t, env, ids)
}

// Enqueue never waits; a fresh upload that finds every slot full is still processed later,
// by a backlog pass, because its row stays pending.
func TestQueueOverflowStillProcessed(t *testing.T) {
	env := testutil.New(t)
	fresh := pendingRows(t, env, "overflow", 1)
	q := thumb.NewQueue(env.Store, env.Storage, 1)
	enqueued := make(chan struct{})
	go func() {
		for i := range 1024 {
			q.Enqueue(-int64(i + 1))
		} // missing rows are harmless jobs
		q.Enqueue(fresh[0])
		close(enqueued)
	}()
	select {
	case <-enqueued:
	case <-time.After(time.Second):
		t.Fatal("Enqueue blocked on a full queue")
	}
	runQueue(t, q)
	q.Wait()
	wantProcessed(t, env, fresh)
}

// Backfill never waits, even with every upload slot taken, and its pass still reaches the row.
func TestQueueBackfillDoesNotDrop(t *testing.T) {
	env := testutil.New(t)
	q := thumb.NewQueue(env.Store, env.Storage, 1)
	for range 1024 {
		q.Enqueue(-1)
	}
	// A missing original becomes failed only if the queue actually processes this row.
	u, err := env.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	f, err := env.Store.InsertFile(context.Background(), store.NewFile{UserID: u.ID, Name: "missing.png", OriginalName: "missing.png", Kind: "image", Mime: "image/png", Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	q.Backfill()
	q.Backfill() // shares the queued pass
	workerCtx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); q.Run(workerCtx) }()
	t.Cleanup(func() { stop(); <-done })
	q.Wait()
	f, err = env.Store.FileByID(context.Background(), f.ID)
	if err != nil || f.ThumbState != "failed" {
		t.Fatalf("backlog work dropped: %+v %v", f, err)
	}
}

func TestQueueRecoversPerJob(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	admin, err := env.Store.UserByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, name := range []string{"panic1.png", "panic2.png"} {
		f, err := env.Store.InsertFile(ctx, store.NewFile{UserID: admin.ID, Name: name, OriginalName: name, Mime: "image/png", Kind: "image", Size: 1})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, f.ID)
	}
	// A missing storage dependency deliberately panics inside each job. The worker must
	// record failure and remain available for the next job without crashing the process.
	q := thumb.NewQueue(env.Store, nil, 1)
	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); q.Run(workerCtx) }()
	t.Cleanup(func() { cancel(); <-done })
	for _, id := range ids {
		q.Enqueue(id)
	}
	q.Wait()
	for _, id := range ids {
		f, err := env.Store.FileByID(ctx, id)
		if err != nil || f.ThumbState != "failed" {
			t.Fatalf("row %+v %v", f, err)
		}
	}
}

func TestQueueDoesNotPublishAfterOriginalRemoved(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	marker := filepath.Join(bin, "encoded")
	// Hold the command open after it has encoded the thumbnail, allowing removal of the
	// original before Generate renames its temporary output into place.
	script := "#!/bin/sh\n'" + ffmpeg + "' \"$@\" || exit $?\ntouch '" + marker + "'\nexec /bin/sleep 1\n"
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	env := testutil.New(t)
	b, err := os.ReadFile("testdata/sample.png")
	if err != nil {
		t.Fatal(err)
	}
	status, reply := env.Upload(t, env.AdminToken, "sample.png", b, nil)
	if status != 200 {
		t.Fatalf("upload %d %v", status, reply)
	}
	name := reply["name"].(string)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("encoder did not reach publication barrier")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := env.Storage.Remove(name); err != nil {
		t.Fatal(err)
	}
	env.Thumbs.Wait()
	if _, err := os.Stat(env.Storage.ThumbPath(name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphaned thumbnail: %v", err)
	}
	if _, err := os.Stat(env.Storage.PreviewPath(name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphaned preview: %v", err)
	}
}

// testdata/huge.png is a 20000×10000 RGBA16 header with one row of data (a 1.6 GB frame): the
// size check refuses it before any decoder allocates the frame, so there is no thumbnail.
func TestGenerateRefusesHugeImage(t *testing.T) {
	dst, preview := outputs(t)
	_, err := thumb.Generate(context.Background(), "image", "testdata/huge.png", dst, preview)
	if err == nil || !strings.Contains(err.Error(), "size could not be read") {
		t.Fatalf("error = %v, want the size check to refuse it", err)
	}
	checkEmpty(t, filepath.Dir(dst))
}

// Every thumbnail and preview command runs under procutil.MemLimit: with a limit too small
// for ffmpeg/ffprobe to start, nothing is generated.
func TestGenerateRunsUnderMemoryLimit(t *testing.T) {
	old := procutil.MemLimit
	procutil.MemLimit = 32 << 20
	defer func() { procutil.MemLimit = old }()
	for kind, src := range map[string]string{"image": "testdata/sample.png", "video": "testdata/sample.mp4"} {
		dst, preview := outputs(t)
		if _, err := thumb.Generate(context.Background(), kind, src, dst, preview); err == nil {
			t.Fatalf("%s: generated under a 32 MiB limit", kind)
		}
		checkEmpty(t, filepath.Dir(dst))
	}
}

// ffmpeg's CLI reads a grid of grids (113 megapixels) as one small tile, so its thumbnail stays
// well inside a 512 MiB limit, where heif-dec could not decode the whole image.
func TestGenerateNestedGridStaysSmall(t *testing.T) {
	old := procutil.MemLimit
	procutil.MemLimit = 512 << 20
	defer func() { procutil.MemLimit = old }()
	dst, preview := outputs(t)
	if _, err := thumb.Generate(context.Background(), "image", "../convert/testdata/nested-grid.avif", dst, preview); err != nil {
		t.Fatalf("nested grid under 512 MiB: %v", err)
	}
}

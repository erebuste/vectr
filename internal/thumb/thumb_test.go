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
	if err == nil || !strings.Contains(err.Error(), "ffmpeg") {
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

func TestQueueDropsWhenFull(t *testing.T) {
	env := testutil.New(t)
	ctx := context.Background()
	admin, err := env.Store.UserByName(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	f, err := env.Store.InsertFile(ctx, store.NewFile{UserID: admin.ID, Name: "dropped.png", OriginalName: "sample.png", Mime: "image/png", Kind: "image", Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	q := thumb.NewQueue(env.Store, env.Storage, 1)
	enqueued := make(chan struct{})
	go func() {
		for i := range 1024 {
			q.Enqueue(-int64(i + 1))
		} // missing rows are harmless jobs
		q.Enqueue(f.ID)
		close(enqueued)
	}()
	select {
	case <-enqueued:
	case <-time.After(time.Second):
		t.Fatal("Enqueue blocked on a full queue")
	}
	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); q.Run(workerCtx) }()
	t.Cleanup(func() { cancel(); <-done })
	q.Wait()
	got, err := env.Store.FileByID(ctx, f.ID)
	if err != nil || got.ThumbState != "pending" {
		t.Fatalf("dropped row %+v %v", got, err)
	}
}

func TestQueueEnqueueContextDoesNotDrop(t *testing.T) {
	env := testutil.New(t)
	q := thumb.NewQueue(env.Store, env.Storage, 1)
	for range 1024 {
		q.Enqueue(-1)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := q.EnqueueContext(ctx, -1); !errors.Is(err, context.Canceled) {
		t.Fatalf("full queue ignored cancellation: %v", err)
	}
	workerCtx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); q.Run(workerCtx) }()
	t.Cleanup(func() { stop(); <-done })
	// A missing original becomes failed only if the queue actually processes this row.
	u, err := env.Store.UserByName(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	f, err := env.Store.InsertFile(context.Background(), store.NewFile{UserID: u.ID, Name: "missing.png", OriginalName: "missing.png", Kind: "image", Mime: "image/png", Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	submitCtx, timeout := context.WithTimeout(context.Background(), 5*time.Second)
	defer timeout()
	if err := q.EnqueueContext(submitCtx, f.ID); err != nil {
		t.Fatal(err)
	}
	q.Wait()
	f, err = env.Store.FileByID(context.Background(), f.ID)
	if err != nil || f.ThumbState != "failed" {
		t.Fatalf("queued work dropped: %+v %v", f, err)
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

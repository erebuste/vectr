// Package procutil holds helpers for running external media tools.
package procutil

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// BoundedOutput keeps at most the first Max bytes (4096 when Max is 0) written to it, limiting
// memory used by output from untrusted media. Writes never fail; Cut reports dropped bytes.
type BoundedOutput struct {
	Data []byte
	Max  int
	Cut  bool
}

func (b *BoundedOutput) Write(p []byte) (int, error) {
	limit := b.Max
	if limit == 0 {
		limit = 4096
	}
	keep := min(len(p), limit-len(b.Data))
	b.Cut = b.Cut || keep < len(p)
	b.Data = append(b.Data, p[:keep]...)
	return len(p), nil
}

// StdoutLimit bounds the stdout Run returns (ffprobe JSON for a tiled image passes 4 KiB).
var StdoutLimit = 1 << 20

// MemLimit is the address-space limit Run gives each process (a var for tests).
// ponytail: one fixed 2 GiB cap per process; make it configurable if a host needs another.
var MemLimit int64 = 2 << 30

// Run runs name under an address-space limit of MemLimit and returns its stdout (bounded).
// Probing and decoding untrusted media can allocate before any size check sees it; past the
// limit the tool fails instead. sh's ulimit -v then exec keeps the limited process the one
// CommandContext kills; name is resolved here, so a missing tool is exec.ErrNotFound.
// The limit counts reserved address space, so on glibc hosts (the test image) a fixed 8 MiB
// thread stack and at most two malloc arenas keep it about memory, not the host's CPU count or
// stack setting. The production image is musl, where neither applies.
func Run(ctx context.Context, name string, args ...string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", append([]string{"-c",
		`ulimit -s 8192 2>/dev/null; ulimit -v "$0" && exec "$@"`,
		strconv.FormatInt(MemLimit/1024, 10), path}, args...)...)
	cmd.Env = append(os.Environ(), "MALLOC_ARENA_MAX=2")
	cmd.WaitDelay = time.Second
	stdout, stderr := BoundedOutput{Max: StdoutLimit}, BoundedOutput{}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(stderr.Data)))
	}
	if stdout.Cut {
		return "", fmt.Errorf("%s: output passed %d bytes", name, StdoutLimit)
	}
	return string(stdout.Data), nil
}

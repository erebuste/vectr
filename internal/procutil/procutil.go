// Package procutil holds helpers for running external media tools.
package procutil

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// BoundedOutput keeps at most the first 4096 bytes written to it, limiting memory used by
// diagnostics from untrusted media. Writes never fail.
type BoundedOutput struct{ Data []byte }

func (b *BoundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	b.Data = append(b.Data, p[:min(n, 4096-len(b.Data))]...)
	return n, nil
}

// MemLimit is the address-space limit Run gives each process (a var for tests).
// ponytail: one fixed 2 GiB cap per process; make it configurable if a host needs another.
var MemLimit int64 = 2 << 30

// Run runs name under an address-space limit of MemLimit and returns its stdout (bounded).
// Probing and decoding untrusted media can allocate before any size check sees it; past the
// limit the tool fails instead. sh's ulimit -v then exec keeps the limited process the one
// CommandContext kills; name is resolved here, so a missing tool is exec.ErrNotFound.
func Run(ctx context.Context, name string, args ...string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", `ulimit -v "$0" && exec "$@"`,
		strconv.FormatInt(MemLimit/1024, 10), path}, args...)...)
	cmd.WaitDelay = time.Second
	var stdout, stderr BoundedOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(stderr.Data)))
	}
	return string(stdout.Data), nil
}

// Package convert turns a stored still image into PNG, JPG or WebP with ffmpeg.
package convert

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Image writes src's first frame as target ("png", "jpg" or "webp") to a new temp file in dstDir
// and returns its path. ffprobe and ffmpeg share 60 seconds; on any error nothing is left in dstDir.
func Image(ctx context.Context, src, dstDir, target string) (string, error) {
	var quality []string
	switch target {
	case "png":
	case "jpg":
		quality = []string{"-q:v", "2"}
	case "webp":
		quality = []string{"-quality", "90"}
	default:
		return "", fmt.Errorf("unsupported conversion target %q", target)
	}
	// Absolute paths prevent names from being interpreted as options or URL protocols.
	src, err := filepath.Abs(src)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	// ponytail: ffmpeg's CLI decodes a tiled HEIF/AVIF (how phones store photos) as its first tile
	// only, so those are refused rather than cropped; assemble the tiles (xstack) to support them.
	groups, err := run(ctx, "ffprobe", "-hide_banner", "-loglevel", "error", "-protocol_whitelist", "file",
		"-show_entries", "stream_group=type", "-of", "csv=p=0", "-i", src)
	if err != nil {
		return "", err
	}
	if strings.Contains(groups, "Tile Grid") {
		return "", errors.New("tiled images are not supported")
	}
	f, err := os.CreateTemp(dstDir, ".convert-*."+target) // the extension picks ffmpeg's encoder
	if err != nil {
		return "", err
	}
	out := f.Name()
	if err := f.Close(); err != nil {
		os.Remove(out)
		return "", err
	}
	args := append([]string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-protocol_whitelist", "file",
		"-i", src, "-frames:v", "1", "-update", "1"}, quality...)
	_, err = run(ctx, "ffmpeg", append(args, out)...)
	if err == nil {
		if info, serr := os.Stat(out); serr != nil || info.Size() == 0 {
			err = errors.Join(errors.New("ffmpeg produced an empty output"), serr)
		}
	}
	if err != nil {
		os.Remove(out)
		return "", err
	}
	return out, nil
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	var stdout, stderr boundedOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(stderr.data)))
	}
	return string(stdout.data), nil
}

// boundedOutput limits memory used by diagnostics from untrusted media.
type boundedOutput struct{ data []byte }

func (b *boundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	b.data = append(b.data, p[:min(n, 4096-len(b.data))]...)
	return n, nil
}

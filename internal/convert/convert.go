// Package convert turns a stored still image into PNG, JPG or WebP with ffmpeg (and libheif
// for tiled HEIF/AVIF).
package convert

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/procutil"
)

const maxPixels = 100_000_000 // larger images are stored unconverted

var (
	slots  = make(chan struct{}, 2) // conversions running at once
	sizeRe = regexp.MustCompile(`width=(\d{1,9})\|(?:coded_)?height=(\d{1,9})`)
)

// Image writes src's first frame as target ("png", "jpg" or "webp") to a new temp file in dstDir
// and returns its path. Every command shares 60 seconds; on any error nothing is left in dstDir.
// ffmpeg's CLI decodes a tiled HEIF/AVIF (how phones store photos) as its first tile only, so
// those are decoded whole by libheif's heif-dec first; without heif-dec they are refused.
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
	select { // decoders take a lot of memory and CPU: only a few conversions at a time
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return "", fmt.Errorf("waiting for a conversion slot: %w", ctx.Err())
	}
	groups, err := run(ctx, "ffprobe", "-hide_banner", "-loglevel", "error", "-protocol_whitelist", "file",
		"-show_entries", "stream=width,height:stream_group=type:stream_group_components", "-of", "compact", "-i", src)
	if err != nil {
		return "", err
	}
	// Every size the probe reports, a tile grid's whole size included, is read from headers only.
	for _, m := range sizeRe.FindAllStringSubmatch(groups, -1) {
		w, _ := strconv.ParseInt(m[1], 10, 64)
		h, _ := strconv.ParseInt(m[2], 10, 64)
		if w*h > maxPixels {
			return "", fmt.Errorf("image is %d×%d, over the %d megapixels conversion limit", w, h, maxPixels/1_000_000)
		}
	}
	out, err := tempFile(dstDir, target) // the extension picks ffmpeg's encoder
	if err != nil {
		return "", err
	}
	if strings.Contains(groups, "Tile Grid") {
		// heif-dec gets a private folder: with several top-level images it writes numbered files
		// (<name>-1.png, <name>-2.png) instead of <name>, and those must not escape cleanup.
		// heif-dec 1.23 can't be told to decode only the primary image, so such files are refused.
		dir, derr := os.MkdirTemp(dstDir, ".convert-heif-*")
		if derr != nil {
			os.Remove(out)
			return "", derr
		}
		defer os.RemoveAll(dir)
		decoded := filepath.Join(dir, "decoded.png")
		if _, err = run(ctx, "heif-dec", src, decoded); err == nil {
			if info, serr := os.Lstat(decoded); serr != nil || !info.Mode().IsRegular() {
				err = errors.New("heif-dec wrote no single image: files with several images are not supported")
			}
		}
		src = decoded
		if err == nil && target == "png" {
			err = os.Rename(decoded, out)
			src = out
		}
	}
	if err == nil && src != out {
		args := append([]string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-protocol_whitelist", "file",
			"-threads", "1", "-i", src, "-frames:v", "1", "-update", "1", "-threads", "1"}, quality...)
		_, err = run(ctx, "ffmpeg", append(args, out)...)
	}
	if err == nil {
		if info, serr := os.Stat(out); serr != nil || info.Size() == 0 {
			err = errors.Join(errors.New("conversion produced an empty output"), serr)
		}
	}
	if err != nil {
		os.Remove(out)
		return "", err
	}
	return out, nil
}

// tempFile is a new empty file in dir named .convert-*.<ext>.
func tempFile(dir, ext string) (string, error) {
	f, err := os.CreateTemp(dir, ".convert-*."+ext)
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	var stdout, stderr procutil.BoundedOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(stderr.Data)))
	}
	return string(stdout.Data), nil
}

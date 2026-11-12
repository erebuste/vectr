// Package convert turns a stored still image into PNG, JPG or WebP with ffmpeg (and libheif
// for tiled HEIF/AVIF).
package convert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tagged/vectr/internal/procutil"
)

const maxPixels = 100_000_000 // larger images are stored unconverted

var (
	slots      = make(chan struct{}, 2) // conversions running at once
	pixelLimit = strconv.Itoa(maxPixels)
)

type dims struct {
	Width       int64 `json:"width"`
	Height      int64 `json:"height"`
	CodedWidth  int64 `json:"coded_width"`
	CodedHeight int64 `json:"coded_height"`
}

// checkProbe reads ffprobe's JSON and refuses an image over maxPixels, counting a tile grid's
// whole size (its stream group component), not just its tiles. It fails closed: every stream
// must report a size, and ffprobe reports 0×0 when -max_pixels stopped its decoder.
// grid reports a tiled HEIF/AVIF.
func checkProbe(out []byte) (grid bool, err error) {
	var p struct {
		Streams      []dims `json:"streams"`
		StreamGroups []struct {
			Type       string `json:"type"`
			Components []dims `json:"components"`
		} `json:"stream_groups"`
	}
	if err := json.Unmarshal(out, &p); err != nil {
		return false, fmt.Errorf("ffprobe output: %w", err)
	}
	unread := fmt.Errorf("image size could not be read (over the %d megapixels conversion limit, or damaged)", maxPixels/1_000_000)
	if len(p.Streams) == 0 {
		return false, unread
	}
	all := p.Streams
	for _, s := range p.Streams {
		if s.Width <= 0 || s.Height <= 0 {
			return false, unread
		}
	}
	for _, g := range p.StreamGroups {
		grid = grid || g.Type == "Tile Grid"
		all = append(all, g.Components...)
	}
	for _, d := range all {
		for _, wh := range [][2]int64{{d.Width, d.Height}, {d.CodedWidth, d.CodedHeight}} {
			if wh[0] > maxPixels || wh[1] > maxPixels || wh[0]*wh[1] > maxPixels {
				return grid, fmt.Errorf("image is %d×%d, over the %d megapixels conversion limit", wh[0], wh[1], maxPixels/1_000_000)
			}
		}
	}
	return grid, nil
}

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
	// ffprobe decodes a frame for some formats (PNG among them) to learn the size: -max_pixels
	// makes its decoder refuse anything over the limit before allocating the frame.
	probed, err := run(ctx, "ffprobe", "-hide_banner", "-loglevel", "error", "-protocol_whitelist", "file",
		"-threads", "1", "-max_pixels", pixelLimit, "-show_entries",
		"stream=width,height:stream_group=type:stream_group_components", "-of", "json", "-i", src)
	if err != nil {
		return "", err
	}
	grid, err := checkProbe([]byte(probed))
	if err != nil {
		return "", err
	}
	out, err := tempFile(dstDir, target) // the extension picks ffmpeg's encoder
	if err != nil {
		return "", err
	}
	if grid {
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
			"-threads", "1", "-max_pixels", pixelLimit, "-i", src, "-frames:v", "1", "-update", "1", "-threads", "1"}, quality...)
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

// Package transcode wraps ffprobe/ffmpeg (argument slices only, never a shell), defines the
// encoding ladder and implements the transcoding, purge and maintenance jobs.
package transcode

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Tools runs ffprobe and ffmpeg.
type Tools struct {
	FFprobe string
	FFmpeg  string
	Threads int    // 0 = ffmpeg default
	Preset  string // libx264 preset
	Encoder string // "libx264" (production) or "libopenh264" (fallback)
}

// NewTools locates the binaries and picks the H.264 encoder.
func NewTools(ctx context.Context, threads int, preset string) (*Tools, error) {
	t := &Tools{Threads: threads, Preset: preset}
	var err error
	if t.FFprobe, err = exec.LookPath("ffprobe"); err != nil {
		return nil, fmt.Errorf("ffprobe not found: %w", err)
	}
	if t.FFmpeg, err = exec.LookPath("ffmpeg"); err != nil {
		return nil, fmt.Errorf("ffmpeg not found: %w", err)
	}
	out, err := t.run(ctx, t.FFmpeg, []string{"-hide_banner", "-encoders"}, 1<<20)
	if err != nil {
		return nil, fmt.Errorf("list encoders: %w", err)
	}
	switch {
	case strings.Contains(string(out), " libx264 "):
		t.Encoder = "libx264"
	case strings.Contains(string(out), " libopenh264 "):
		t.Encoder = "libopenh264"
	default:
		return nil, errors.New("ffmpeg has no usable H.264 encoder (need libx264 or libopenh264)")
	}
	return t, nil
}

// ExecError carries the tail of a failed command's stderr.
type ExecError struct {
	Cmd    string
	Err    error
	Stderr string
}

func (e *ExecError) Error() string {
	return fmt.Sprintf("%s: %v: %s", e.Cmd, e.Err, e.Stderr)
}

func (e *ExecError) Unwrap() error { return e.Err }

// run executes bin with args (no shell, minimal environment) and returns stdout, capped at
// maxOut bytes. The process is killed when ctx is done.
func (t *Tools) run(ctx context.Context, bin string, args []string, maxOut int) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...) // #nosec G204 -- fixed binary, argument slice, no shell
	cmd.Env = []string{"LC_ALL=C"}
	cmd.WaitDelay = 5 * time.Second
	stdout := &capped{max: maxOut}
	stderr := &tail{max: 4096}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			// context.Cause carries e.g. "transcode exceeded its 25m0s deadline".
			return nil, fmt.Errorf("%s: %w (%w)", bin, ctx.Err(), context.Cause(ctx))
		}
		return nil, &ExecError{Cmd: bin, Err: err, Stderr: strings.TrimSpace(stderr.String())}
	}
	if stdout.overflow {
		return nil, fmt.Errorf("%s: output larger than %d bytes", bin, maxOut)
	}
	return stdout.Bytes(), nil
}

type capped struct {
	bytes.Buffer
	max      int
	overflow bool
}

func (c *capped) Write(p []byte) (int, error) {
	if c.Len()+len(p) > c.max {
		c.overflow = true
		return len(p), nil
	}
	return c.Buffer.Write(p)
}

// tail keeps the last max bytes written (ffmpeg puts the useful error at the end).
type tail struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// demuxers accepted for uploads. Playlist/concat/image2/etc. demuxers are excluded so a
// crafted upload can't make ffmpeg open other files or URLs.
const formatWhitelist = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,mpegts,flv,mpeg,asf,ogg"

// inputArgs are prepended to every ffprobe/ffmpeg invocation reading an upload.
func inputArgs(path string) []string {
	return []string{"-protocol_whitelist", "file", "-format_whitelist", formatWhitelist, "-i", "file:" + path}
}

// audioInputArgs is inputArgs for uploaded extra audio files (audio containers allowed too).
func audioInputArgs(path string) []string {
	return []string{"-protocol_whitelist", "file", "-format_whitelist", audioFormatWhitelist, "-i", "file:" + path}
}

package transcode

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
)

// SegmentSeconds is the HLS segment duration.
const SegmentSeconds = 4

// Output file names inside a rendition directory.
const (
	MediaPlaylist = "index.m3u8"
	InitSegment   = "init.mp4"
	segmentFormat = "seg_%05d.m4s"
)

// TranscodeArgs builds the ffmpeg argument list for one HLS/fMP4 rendition.
func (t *Tools) TranscodeArgs(src string, p Plan, hasAudio bool, outDir string) []string {
	args := []string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error"}
	args = append(args, inputArgs(src)...)
	args = append(args, "-map", "0:v:0")
	if hasAudio {
		args = append(args, "-map", "0:a:0")
	}
	vb := p.VideoBitrate
	args = append(args,
		"-vf", fmt.Sprintf("scale=%d:%d:flags=bicubic,setsar=1", p.Width, p.Height),
		"-fpsmax", "60",
		"-pix_fmt", "yuv420p",
		"-c:v", t.Encoder,
		"-b:v", strconv.Itoa(vb),
		"-maxrate", strconv.Itoa(vb*107/100),
		"-bufsize", strconv.Itoa(vb*3/2),
		// Keyframe exactly every SegmentSeconds so every segment starts with an IDR frame.
		"-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", SegmentSeconds),
	)
	if t.Encoder == "libx264" {
		args = append(args, "-preset", t.Preset, "-profile:v", p.Profile, "-level:v", p.Level, "-sc_threshold", "0")
	}
	if t.Threads > 0 {
		args = append(args, "-threads", strconv.Itoa(t.Threads))
	}
	if hasAudio {
		args = append(args, "-c:a", "aac", "-b:a", strconv.Itoa(p.AudioBitrate), "-ac", "2", "-ar", "48000")
	}
	args = append(args,
		"-f", "hls",
		"-hls_time", strconv.Itoa(SegmentSeconds),
		"-hls_playlist_type", "vod",
		"-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", InitSegment,
		"-hls_segment_filename", filepath.Join(outDir, segmentFormat),
		"-hls_flags", "independent_segments",
		filepath.Join(outDir, MediaPlaylist),
	)
	return args
}

// Transcode produces one HLS rendition of src into outDir.
func (t *Tools) Transcode(ctx context.Context, src string, p Plan, hasAudio bool, outDir string) error {
	_, err := t.run(ctx, t.FFmpeg, t.TranscodeArgs(src, p, hasAudio, outDir), 1<<16)
	if err != nil {
		return fmt.Errorf("transcode %s: %w", p.Name, err)
	}
	return nil
}

// Poster writes a JPEG frame of src taken at second `at`, scaled to w×h, to out.
func (t *Tools) Poster(ctx context.Context, src string, at float64, w, h int, out string) error {
	args := []string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error",
		"-ss", strconv.FormatFloat(at, 'f', 3, 64)}
	args = append(args, inputArgs(src)...)
	args = append(args,
		"-map", "0:v:0", "-frames:v", "1",
		"-vf", fmt.Sprintf("scale=%d:%d:flags=bicubic,setsar=1", w, h),
		"-q:v", "3", "-f", "image2", "-c:v", "mjpeg", out)
	if _, err := t.run(ctx, t.FFmpeg, args, 1<<16); err != nil {
		return fmt.Errorf("poster: %w", err)
	}
	return nil
}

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

// Overlay is a tenant logo burned into every rendition.
type Overlay struct {
	Path     string  // local PNG produced by tenant.PrepareLogo
	Position string  // top-left | top-right | bottom-left | bottom-right
	Opacity  float64 // 0 < o <= 1
	Scale    float64 // logo width as a fraction of the video width
}

// overlayXY returns overlay filter coordinates for a margin m.
func overlayXY(pos string, m int) (string, string) {
	x, y := strconv.Itoa(m), strconv.Itoa(m)
	if pos == "top-right" || pos == "bottom-right" {
		x = fmt.Sprintf("main_w-overlay_w-%d", m)
	}
	if pos == "bottom-left" || pos == "bottom-right" {
		y = fmt.Sprintf("main_h-overlay_h-%d", m)
	}
	return x, y
}

// TranscodeArgs builds the ffmpeg argument list for one HLS/fMP4 rendition.
func (t *Tools) TranscodeArgs(src string, p Plan, hasAudio bool, outDir string, ov *Overlay) []string {
	args := []string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error"}
	args = append(args, inputArgs(src)...)
	scale := fmt.Sprintf("scale=%d:%d:flags=bicubic,setsar=1", p.Width, p.Height)
	if ov != nil {
		// The logo is read with the single-image PNG demuxer only.
		args = append(args, "-protocol_whitelist", "file", "-f", "png_pipe", "-i", "file:"+ov.Path)
		lw := even(float64(p.Width) * ov.Scale)
		x, y := overlayXY(ov.Position, even(float64(min(p.Width, p.Height))*0.04))
		args = append(args, "-filter_complex", fmt.Sprintf(
			"[0:v:0]%s[base];[1:v]scale=%d:-2,format=rgba,colorchannelmixer=aa=%.3f[logo];[base][logo]overlay=%s:%s:format=auto,format=yuv420p[v]",
			scale, lw, ov.Opacity, x, y), "-map", "[v]")
	} else {
		args = append(args, "-map", "0:v:0", "-vf", scale)
	}
	if hasAudio {
		args = append(args, "-map", "0:a:0")
	}
	vb := p.VideoBitrate
	args = append(args,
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
func (t *Tools) Transcode(ctx context.Context, src string, p Plan, hasAudio bool, outDir string, ov *Overlay) error {
	_, err := t.run(ctx, t.FFmpeg, t.TranscodeArgs(src, p, hasAudio, outDir, ov), 1<<16)
	if err != nil {
		return fmt.Errorf("transcode %s: %w", p.Name, err)
	}
	return nil
}

// AudioBitrate is the AAC bitrate of every alternate audio rendition (stereo, 48 kHz).
const AudioBitrate = 128_000

// AudioArgs builds the ffmpeg arguments that encode audio stream N of src once into an HLS
// fMP4 audio rendition (no video). upload selects the input whitelist for uploaded audio files.
func (t *Tools) AudioArgs(src string, stream int, outDir string, upload bool) []string {
	args := []string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error"}
	if upload {
		args = append(args, audioInputArgs(src)...)
	} else {
		args = append(args, inputArgs(src)...)
	}
	args = append(args, "-map", "0:a:"+strconv.Itoa(stream), "-vn", "-sn", "-dn",
		"-c:a", "aac", "-b:a", strconv.Itoa(AudioBitrate), "-ac", "2", "-ar", "48000")
	if t.Threads > 0 {
		args = append(args, "-threads", strconv.Itoa(t.Threads))
	}
	return append(args,
		"-f", "hls",
		"-hls_time", strconv.Itoa(SegmentSeconds),
		"-hls_playlist_type", "vod",
		"-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", InitSegment,
		"-hls_segment_filename", filepath.Join(outDir, segmentFormat),
		"-hls_flags", "independent_segments",
		filepath.Join(outDir, MediaPlaylist),
	)
}

// EncodeAudio runs AudioArgs.
func (t *Tools) EncodeAudio(ctx context.Context, src string, stream int, outDir string, upload bool) error {
	if _, err := t.run(ctx, t.FFmpeg, t.AudioArgs(src, stream, outDir, upload), 1<<16); err != nil {
		return fmt.Errorf("encode audio stream %d: %w", stream, err)
	}
	return nil
}

// ExtractSubtitle converts text subtitle stream N of src to a WebVTT file (sanitised by the
// caller before anything is published).
func (t *Tools) ExtractSubtitle(ctx context.Context, src string, stream int, out string) error {
	args := []string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error"}
	args = append(args, inputArgs(src)...)
	args = append(args, "-map", "0:s:"+strconv.Itoa(stream), "-c:s", "webvtt", "-f", "webvtt", out)
	if _, err := t.run(ctx, t.FFmpeg, args, 1<<16); err != nil {
		return fmt.Errorf("extract subtitle stream %d: %w", stream, err)
	}
	return nil
}

// Poster writes a JPEG frame of src taken at second `at`, scaled to w×h, to out.
// SpriteFrames writes up to n frames of src, one every interval seconds, as outDir/f001.jpg…,
// each SpriteW x SpriteH (letterboxed). Only key frames are decoded: fast, and close enough for
// a hover preview (renditions have a key frame every segment at least).
func (t *Tools) SpriteFrames(ctx context.Context, src string, interval float64, n int, outDir string) error {
	args := []string{"-hide_banner", "-nostdin", "-y", "-loglevel", "error", "-skip_frame", "nokey"}
	args = append(args, inputArgs(src)...)
	args = append(args,
		"-map", "0:v:0", "-an", "-sn", "-frames:v", strconv.Itoa(n),
		"-vf", fmt.Sprintf("fps=1/%s,scale=%d:%d:force_original_aspect_ratio=decrease:flags=bicubic,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=black,setsar=1",
			strconv.FormatFloat(interval, 'f', 3, 64), SpriteW, SpriteH, SpriteW, SpriteH),
		"-q:v", "4", "-f", "image2", "-c:v", "mjpeg", filepath.Join(outDir, "f%03d.jpg"))
	if _, err := t.run(ctx, t.FFmpeg, args, 1<<16); err != nil {
		return fmt.Errorf("sprite frames: %w", err)
	}
	return nil
}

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

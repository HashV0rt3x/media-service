package transcode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// InvalidInputError means the upload is not an acceptable video; retrying won't help.
type InvalidInputError struct{ Reason string }

func (e *InvalidInputError) Error() string { return "invalid input: " + e.Reason }

func invalid(format string, a ...any) error {
	return &InvalidInputError{Reason: fmt.Sprintf(format, a...)}
}

// IsInvalidInput reports whether err is an InvalidInputError.
func IsInvalidInput(err error) bool {
	var ie *InvalidInputError
	return errors.As(err, &ie)
}

// ProbeResult is the validated summary of a source file.
type ProbeResult struct {
	FormatName string  `json:"format"`
	Duration   float64 `json:"duration_seconds"`
	BitRate    int64   `json:"bit_rate,omitempty"`
	// Width/Height are display dimensions (rotation and sample aspect ratio applied).
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	CodedWidth  int     `json:"coded_width"`
	CodedHeight int     `json:"coded_height"`
	Rotation    int     `json:"rotation"`
	FrameRate   float64 `json:"frame_rate"`
	VideoCodec  string  `json:"video_codec"`
	PixFmt      string  `json:"pix_fmt,omitempty"`
	HasAudio    bool    `json:"has_audio"`
	AudioCodec  string  `json:"audio_codec,omitempty"`
	Channels    int     `json:"audio_channels,omitempty"`
	SampleRate  int     `json:"audio_sample_rate,omitempty"`
	// Every audio and subtitle stream, in file order (ffmpeg 0:a:N / 0:s:N).
	AudioStreams    []AudioStream    `json:"audio_streams,omitempty"`
	SubtitleStreams []SubtitleStream `json:"subtitle_streams,omitempty"`
}

// AudioStream is one audio stream of a source.
type AudioStream struct {
	Index      int     `json:"index"` // ordinal among audio streams
	Codec      string  `json:"codec"`
	Channels   int     `json:"channels"`
	SampleRate int     `json:"sample_rate"`
	Language   string  `json:"language,omitempty"` // raw tag ("uzb", "rus", "en")
	Title      string  `json:"title,omitempty"`
	Default    bool    `json:"default,omitempty"`
	Duration   float64 `json:"duration,omitempty"`
}

// SubtitleStream is one subtitle stream of a source.
type SubtitleStream struct {
	Index    int    `json:"index"` // ordinal among subtitle streams
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
	Title    string `json:"title,omitempty"`
	Forced   bool   `json:"forced,omitempty"`
}

// TextSubtitleCodecs are subtitle codecs that ffmpeg can convert to WebVTT.
var TextSubtitleCodecs = map[string]bool{"subrip": true, "srt": true, "mov_text": true, "webvtt": true, "text": true, "ass": true, "ssa": true}

// ImageSubtitleCodecs are bitmap subtitles (would need OCR): ignored with a note.
var ImageSubtitleCodecs = map[string]bool{"hdmv_pgs_subtitle": true, "dvd_subtitle": true, "dvb_subtitle": true, "xsub": true, "dvb_teletext": true}

type ffprobeOutput struct {
	Streams []struct {
		CodecType         string `json:"codec_type"`
		CodecName         string `json:"codec_name"`
		Width             int    `json:"width"`
		Height            int    `json:"height"`
		PixFmt            string `json:"pix_fmt"`
		SampleAspectRatio string `json:"sample_aspect_ratio"`
		AvgFrameRate      string `json:"avg_frame_rate"`
		RFrameRate        string `json:"r_frame_rate"`
		Channels          int    `json:"channels"`
		SampleRate        string `json:"sample_rate"`
		Duration          string `json:"duration"`
		Disposition       struct {
			AttachedPic int `json:"attached_pic"`
			Default     int `json:"default"`
			Forced      int `json:"forced"`
		} `json:"disposition"`
		Tags struct {
			Rotate   string `json:"rotate"`
			Language string `json:"language"`
			Title    string `json:"title"`
		} `json:"tags"`
		SideDataList []struct {
			Rotation *float64 `json:"rotation"`
		} `json:"side_data_list"`
	} `json:"streams"`
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
		BitRate    string `json:"bit_rate"`
	} `json:"format"`
}

// Probe runs ffprobe on path and returns its parsed (not yet policy-checked) result.
func (t *Tools) Probe(ctx context.Context, path string) (ProbeResult, error) {
	args := append([]string{"-v", "error", "-hide_banner", "-print_format", "json", "-show_format", "-show_streams"}, inputArgs(path)...)
	out, err := t.run(ctx, t.FFprobe, args, 4<<20)
	if err != nil {
		var ee *ExecError
		if errors.As(err, &ee) {
			return ProbeResult{}, invalid("not a readable media file (%s)", sanitizeStderr(ee.Stderr, path))
		}
		return ProbeResult{}, err
	}
	return parseProbe(out, true)
}

// audioFormatWhitelist adds audio-only containers for uploaded extra audio languages.
const audioFormatWhitelist = formatWhitelist + ",mp3,wav,flac,aac"

// ProbeAudio probes an uploaded audio file (or a video file whose audio is used).
func (t *Tools) ProbeAudio(ctx context.Context, path string) (ProbeResult, error) {
	args := append([]string{"-v", "error", "-hide_banner", "-print_format", "json", "-show_format", "-show_streams"}, audioInputArgs(path)...)
	out, err := t.run(ctx, t.FFprobe, args, 4<<20)
	if err != nil {
		var ee *ExecError
		if errors.As(err, &ee) {
			return ProbeResult{}, invalid("not a readable audio or video file (%s)", sanitizeStderr(ee.Stderr, path))
		}
		return ProbeResult{}, err
	}
	r, err := parseProbe(out, false)
	if err != nil {
		return r, err
	}
	if len(r.AudioStreams) == 0 {
		return r, invalid("the file has no audio stream")
	}
	ok := false
	for _, f := range strings.Split(r.FormatName, ",") {
		ok = ok || allowedAudioFormats[f]
	}
	if !ok {
		return r, invalid("container format %q is not allowed", r.FormatName)
	}
	if r.Duration <= 0 {
		r.Duration = r.AudioStreams[0].Duration
	}
	if r.Duration <= 0 || math.IsNaN(r.Duration) {
		return r, invalid("unknown or zero duration")
	}
	return r, nil
}

var ptrRe = regexp.MustCompile(` @ 0x[0-9a-f]+`)

// sanitizeStderr keeps the first line of tool output without internal paths or pointers,
// because the reason is shown to tenants.
func sanitizeStderr(s, path string) string {
	s = strings.ReplaceAll(s, "file:"+path, "input")
	s = strings.ReplaceAll(s, path, "input")
	s = ptrRe.ReplaceAllString(s, "")
	return firstLine(s)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func parseProbe(out []byte, requireVideo bool) (ProbeResult, error) {
	var fp ffprobeOutput
	if err := json.Unmarshal(out, &fp); err != nil {
		return ProbeResult{}, invalid("unparseable probe output")
	}
	r := ProbeResult{FormatName: fp.Format.FormatName}
	r.Duration, _ = strconv.ParseFloat(fp.Format.Duration, 64)
	r.BitRate, _ = strconv.ParseInt(fp.Format.BitRate, 10, 64)
	videoFound := false
	for _, s := range fp.Streams {
		switch s.CodecType {
		case "video":
			if videoFound || s.Disposition.AttachedPic == 1 {
				continue
			}
			videoFound = true
			r.VideoCodec, r.PixFmt = s.CodecName, s.PixFmt
			r.CodedWidth, r.CodedHeight = s.Width, s.Height
			r.FrameRate = parseRate(s.AvgFrameRate)
			if r.FrameRate == 0 {
				r.FrameRate = parseRate(s.RFrameRate)
			}
			for _, sd := range s.SideDataList {
				if sd.Rotation != nil {
					r.Rotation = int(math.Round(*sd.Rotation))
				}
			}
			if r.Rotation == 0 && s.Tags.Rotate != "" {
				r.Rotation, _ = strconv.Atoi(s.Tags.Rotate)
			}
			w := float64(s.Width) * parseSAR(s.SampleAspectRatio)
			h := float64(s.Height)
			if abs(r.Rotation)%180 == 90 {
				w, h = h, w
			}
			r.Width, r.Height = int(math.Round(w)), int(math.Round(h))
			if r.Duration == 0 {
				r.Duration, _ = strconv.ParseFloat(s.Duration, 64)
			}
		case "audio":
			sr, _ := strconv.Atoi(s.SampleRate)
			d, _ := strconv.ParseFloat(s.Duration, 64)
			r.AudioStreams = append(r.AudioStreams, AudioStream{Index: len(r.AudioStreams), Codec: s.CodecName, Channels: s.Channels,
				SampleRate: sr, Language: cleanTag(s.Tags.Language, 16), Title: cleanTag(s.Tags.Title, 64),
				Default: s.Disposition.Default == 1, Duration: d})
			if r.HasAudio {
				continue
			}
			r.HasAudio = true
			r.AudioCodec, r.Channels = s.CodecName, s.Channels
			r.SampleRate = sr
		case "subtitle":
			r.SubtitleStreams = append(r.SubtitleStreams, SubtitleStream{Index: len(r.SubtitleStreams), Codec: s.CodecName,
				Language: cleanTag(s.Tags.Language, 16), Title: cleanTag(s.Tags.Title, 64), Forced: s.Disposition.Forced == 1})
		}
	}
	if !videoFound && requireVideo {
		return r, invalid("no video stream")
	}
	return r, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func parseRate(s string) float64 {
	n, d, ok := strings.Cut(s, "/")
	if !ok {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	nf, _ := strconv.ParseFloat(n, 64)
	df, _ := strconv.ParseFloat(d, 64)
	if df == 0 {
		return 0
	}
	return nf / df
}

func parseSAR(s string) float64 {
	n, d, ok := strings.Cut(s, ":")
	if !ok {
		return 1
	}
	nf, _ := strconv.ParseFloat(n, 64)
	df, _ := strconv.ParseFloat(d, 64)
	if nf <= 0 || df <= 0 {
		return 1
	}
	return nf / df
}

// Limits for accepted sources.
const (
	MaxDimension = 7680 // 8K
	MinDimension = 16
)

var allowedFormats, allowedAudioFormats = map[string]bool{}, map[string]bool{}

func init() {
	for _, f := range strings.Split(formatWhitelist, ",") {
		allowedFormats[f] = true
	}
	for _, f := range strings.Split(audioFormatWhitelist, ",") {
		allowedAudioFormats[f] = true
	}
}

// cleanTag keeps printable characters of a metadata tag (shown to users), capped at n runes.
func cleanTag(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}
	return s
}

// Validate applies upload policy to a probe result.
func Validate(r ProbeResult, maxDuration time.Duration) error {
	ok := false
	for _, f := range strings.Split(r.FormatName, ",") {
		if allowedFormats[f] {
			ok = true
		}
	}
	if !ok {
		return invalid("container format %q is not allowed", r.FormatName)
	}
	if r.Width < MinDimension || r.Height < MinDimension || r.Width > MaxDimension || r.Height > MaxDimension {
		return invalid("unsupported dimensions %dx%d", r.Width, r.Height)
	}
	if r.Duration <= 0 || math.IsNaN(r.Duration) {
		return invalid("unknown or zero duration")
	}
	if r.Duration > maxDuration.Seconds() {
		return invalid("duration %.0fs exceeds the limit of %.0fs", r.Duration, maxDuration.Seconds())
	}
	if r.FrameRate > 240 {
		return invalid("frame rate %.1f too high", r.FrameRate)
	}
	return nil
}

func marshalProbe(r ProbeResult) (json.RawMessage, error) {
	return json.Marshal(r)
}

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
}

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
		} `json:"disposition"`
		Tags struct {
			Rotate string `json:"rotate"`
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
	return parseProbe(out)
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

func parseProbe(out []byte) (ProbeResult, error) {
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
			if r.HasAudio {
				continue
			}
			r.HasAudio = true
			r.AudioCodec, r.Channels = s.CodecName, s.Channels
			r.SampleRate, _ = strconv.Atoi(s.SampleRate)
		}
	}
	if !videoFound {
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

var allowedFormats = map[string]bool{}

func init() {
	for _, f := range strings.Split(formatWhitelist, ",") {
		allowedFormats[f] = true
	}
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

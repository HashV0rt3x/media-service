package transcode

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Segment is one media segment listed in a media playlist.
type Segment struct {
	URI      string
	Duration float64
}

var segmentURI = regexp.MustCompile(`^seg_[0-9]{5}\.m4s$`)

// ParseMediaPlaylist reads segments from an ffmpeg-written VOD media playlist and checks that
// it only references files we expect.
func ParseMediaPlaylist(b []byte) ([]Segment, error) {
	var segs []Segment
	var pending float64 = -1
	sc := bufio.NewScanner(bytes.NewReader(b))
	ended := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "#EXTINF:"):
			v, _, _ := strings.Cut(strings.TrimPrefix(line, "#EXTINF:"), ",")
			d, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return nil, fmt.Errorf("bad EXTINF %q", line)
			}
			pending = d
		case strings.HasPrefix(line, "#EXT-X-MAP:"):
			if line != `#EXT-X-MAP:URI="`+InitSegment+`"` {
				return nil, fmt.Errorf("unexpected map %q", line)
			}
		case line == "#EXT-X-ENDLIST":
			ended = true
		case line == "" || strings.HasPrefix(line, "#"):
		default:
			if pending < 0 || !segmentURI.MatchString(line) {
				return nil, fmt.Errorf("unexpected playlist entry %q", line)
			}
			segs = append(segs, Segment{URI: line, Duration: pending})
			pending = -1
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if !ended || len(segs) == 0 {
		return nil, errors.New("incomplete media playlist")
	}
	return segs, nil
}

// RenditionStats describes a finished rendition directory.
type RenditionStats struct {
	Files        []string // file names to publish, playlist last
	TotalBytes   int64
	PeakBitrate  int // bits/s, max over segments (for BANDWIDTH)
	AvgBitrate   int // bits/s
	Codecs       string
	SegmentCount int
	Duration     float64 // seconds, sum of the segment durations
}

// InspectRendition validates ffmpeg's output in dir and computes stats.
func InspectRendition(dir string, hasAudio bool) (RenditionStats, error) {
	return inspect(dir, func(init []byte) (string, error) {
		vc, err := AVCCodecString(init)
		if err != nil {
			return "", err
		}
		if hasAudio {
			vc += ",mp4a.40.2"
		}
		return vc, nil
	})
}

// InspectAudio validates an AAC audio rendition in dir.
func InspectAudio(dir string) (RenditionStats, error) {
	return inspect(dir, func(init []byte) (string, error) {
		if !bytes.Contains(init, []byte("mp4a")) {
			return "", errors.New("init segment has no AAC track")
		}
		return "mp4a.40.2", nil
	})
}

func inspect(dir string, codecs func(init []byte) (string, error)) (RenditionStats, error) {
	pl, err := os.ReadFile(filepath.Join(dir, MediaPlaylist)) // #nosec G304 -- our own work dir
	if err != nil {
		return RenditionStats{}, fmt.Errorf("read playlist: %w", err)
	}
	segs, err := ParseMediaPlaylist(pl)
	if err != nil {
		return RenditionStats{}, err
	}
	init, err := os.ReadFile(filepath.Join(dir, InitSegment)) // #nosec G304 -- our own work dir
	if err != nil {
		return RenditionStats{}, fmt.Errorf("read init segment: %w", err)
	}
	vc, err := codecs(init)
	if err != nil {
		return RenditionStats{}, err
	}
	st := RenditionStats{Codecs: vc, SegmentCount: len(segs), TotalBytes: int64(len(init))}
	st.Files = append(st.Files, InitSegment)
	var dur float64
	for _, s := range segs {
		fi, err := os.Stat(filepath.Join(dir, s.URI))
		if err != nil {
			return RenditionStats{}, fmt.Errorf("segment %s: %w", s.URI, err)
		}
		st.Files = append(st.Files, s.URI)
		st.TotalBytes += fi.Size()
		dur += s.Duration
		if s.Duration > 0.5 { // very short tail segments distort the peak
			if br := int(math.Ceil(float64(fi.Size()*8) / s.Duration)); br > st.PeakBitrate {
				st.PeakBitrate = br
			}
		}
	}
	st.Duration = dur
	if dur > 0 {
		st.AvgBitrate = int(float64(st.TotalBytes*8) / dur)
	}
	if st.PeakBitrate == 0 {
		st.PeakBitrate = st.AvgBitrate
	}
	st.Files = append(st.Files, MediaPlaylist)
	return st, nil
}

// AVCCodecString returns the RFC 6381 codec string ("avc1.PPCCLL") from the avcC box of an
// fMP4 init segment.
func AVCCodecString(init []byte) (string, error) {
	i := bytes.Index(init, []byte("avcC"))
	if i < 0 || len(init) < i+8 {
		return "", errors.New("init segment has no avcC box")
	}
	b := init[i+4 : i+8] // configurationVersion, profile, compatibility, level
	if b[0] != 1 {
		return "", errors.New("unexpected avcC version")
	}
	return fmt.Sprintf("avc1.%02x%02x%02x", b[1], b[2], b[3]), nil
}

// Variant is one entry of the master playlist.
type Variant struct {
	Name      string
	Width     int
	Height    int
	Bandwidth int
	Codecs    string
}

// MasterPlaylist renders an HLS master playlist with relative URIs ("<name>/index.m3u8"),
// so the signed path prefix of the request is inherited by every rendition and segment.
func MasterPlaylist(vs []Variant) []byte {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-INDEPENDENT-SEGMENTS\n")
	for _, v := range vs {
		fmt.Fprintf(&b, "#EXT-X-STREAM-INF:BANDWIDTH=%d,RESOLUTION=%dx%d,CODECS=\"%s\"\n%s/%s\n",
			v.Bandwidth, v.Width, v.Height, v.Codecs, v.Name, MediaPlaylist)
	}
	return []byte(b.String())
}

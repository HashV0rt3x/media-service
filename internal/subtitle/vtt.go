package subtitle

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// MaxOffset bounds the timing offset of a subtitle track.
const MaxOffset = 10 * time.Minute

// Shift moves every cue by offset. Cues that end at or before zero are dropped; a cue that
// starts before zero starts at zero.
func Shift(cues []Cue, offset time.Duration) []Cue {
	out := make([]Cue, 0, len(cues))
	for _, c := range cues {
		c.Start += offset
		c.End += offset
		if c.End <= 0 {
			continue
		}
		if c.Start < 0 {
			c.Start = 0
		}
		out = append(out, c)
	}
	return out
}

// Stamp formats d as a WebVTT timestamp (hh:mm:ss.mmm).
func Stamp(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func writeCues(b *strings.Builder, cues []Cue) {
	for _, c := range cues {
		b.WriteString(Stamp(c.Start))
		b.WriteString(" --> ")
		b.WriteString(Stamp(c.End))
		b.WriteByte('\n')
		b.WriteString(c.Text)
		b.WriteString("\n\n")
	}
}

// WebVTT renders cues as one WebVTT document (the stored, canonical form of a track).
func WebVTT(cues []Cue) string {
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	writeCues(&b, cues)
	return b.String()
}

// SegmentSeconds is the duration of one subtitle segment in HLS (subtitle playlists may use
// longer segments than the 4 s video ones; a cue that spans a boundary is repeated in both
// segments, which players de-duplicate).
const SegmentSeconds = 30

// SegmentFormat names subtitle segments inside a track directory.
const SegmentFormat = "seg_%05d.vtt"

// Playlist is the name of a subtitle track's media playlist.
const Playlist = "index.m3u8"

// Segment is one WebVTT file of a segmented track.
type Segment struct {
	Name string
	Body string
}

// Segments splits cues into SegmentSeconds-long WebVTT segments covering total (the video
// duration; if zero, up to the last cue) and returns them with the HLS media playlist.
// Segment times stay absolute (relative to the start of the video), which is how hls.js and
// Safari map WebVTT without X-TIMESTAMP-MAP onto an fMP4 timeline that starts at zero.
func Segments(cues []Cue, total time.Duration) ([]Segment, string) {
	if total <= 0 {
		for _, c := range cues {
			total = max(total, c.End)
		}
	}
	if total <= 0 {
		total = time.Second
	}
	seg := time.Duration(SegmentSeconds) * time.Second
	n := int(math.Ceil(float64(total) / float64(seg)))
	segs := make([]Segment, 0, n)
	var pl strings.Builder
	fmt.Fprintf(&pl, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n", SegmentSeconds)
	for i := 0; i < n; i++ {
		from, to := time.Duration(i)*seg, min(time.Duration(i+1)*seg, total)
		var b strings.Builder
		b.WriteString("WEBVTT\n\n")
		var in []Cue
		for _, c := range cues {
			if c.Start < to && c.End > from {
				in = append(in, c)
			}
		}
		writeCues(&b, in)
		name := fmt.Sprintf(SegmentFormat, i)
		segs = append(segs, Segment{Name: name, Body: b.String()})
		fmt.Fprintf(&pl, "#EXTINF:%.3f,\n%s\n", (to - from).Seconds(), name)
	}
	pl.WriteString("#EXT-X-ENDLIST\n")
	return segs, pl.String()
}

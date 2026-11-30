package transcode

import "math"

// Spec is one rung of the encoding ladder. Short is the target length of the shorter side,
// so vertical (phone) video gets the same treatment as landscape.
type Spec struct {
	Name         string
	Short        int
	VideoBitrate int // bits/s
	AudioBitrate int // bits/s
	Profile      string
	Level        string
}

// Ladder is ordered lowest first; the first rung is published first (fast publish).
// Levels allow up to 60 fps at each size.
var Ladder = []Spec{
	{Name: "360p", Short: 360, VideoBitrate: 800_000, AudioBitrate: 96_000, Profile: "main", Level: "3.1"},
	{Name: "720p", Short: 720, VideoBitrate: 2_800_000, AudioBitrate: 128_000, Profile: "high", Level: "4.0"},
	{Name: "1080p", Short: 1080, VideoBitrate: 5_000_000, AudioBitrate: 128_000, Profile: "high", Level: "4.2"},
}

// Plan is a ladder rung resolved for a specific source.
type Plan struct {
	Spec
	Width, Height int
}

// PlanLadder picks the renditions for a source of display size w×h. It never upscales:
// a rung is used only if the source's short side is at least the rung's; the lowest rung is
// always produced (at the source size if the source is smaller).
func PlanLadder(w, h int) []Plan {
	short := min(w, h)
	var out []Plan
	for i, s := range Ladder {
		if s.Short > short && i > 0 {
			break
		}
		target := min(s.Short, short)
		var pw, ph int
		if w >= h {
			ph = even(float64(target))
			pw = even(float64(w) * float64(target) / float64(h))
		} else {
			pw = even(float64(target))
			ph = even(float64(h) * float64(target) / float64(w))
		}
		out = append(out, Plan{Spec: s, Width: pw, Height: ph})
	}
	return out
}

// even rounds to the nearest even integer >= 2 (H.264 with yuv420p needs even sizes).
func even(f float64) int {
	n := int(math.Round(f/2)) * 2
	if n < 2 {
		n = 2
	}
	return n
}

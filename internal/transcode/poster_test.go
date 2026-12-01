package transcode

import (
	"strings"
	"testing"
)

func TestSegmentAt(t *testing.T) {
	pl := "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:4\n#EXT-X-MAP:URI=\"init.mp4\"\n" +
		"#EXTINF:4.000,\nseg_00000.m4s\n#EXTINF:4.000,\nseg_00001.m4s\n#EXTINF:2.5,\nseg_00002.m4s\n#EXT-X-ENDLIST\n"
	tests := []struct {
		t         float64
		seg       string
		start     float64
		wantError bool
	}{
		{0, "seg_00000.m4s", 0, false},
		{3.999, "seg_00000.m4s", 0, false},
		{4, "seg_00001.m4s", 4, false},
		{9.2, "seg_00002.m4s", 8, false},
		{10.5, "", 0, true},
		{99, "", 0, true},
	}
	for _, tt := range tests {
		seg, start, err := SegmentAt(strings.NewReader(pl), tt.t)
		if (err != nil) != tt.wantError || seg != tt.seg || start != tt.start {
			t.Errorf("SegmentAt(%v) = %q, %v, %v", tt.t, seg, start, err)
		}
	}
	for _, bad := range []string{"#EXTINF:4,\n../../etc/passwd\n", "#EXTINF:4,\nhttps://evil/seg.m4s\n", "#EXTINF:x,\nseg.m4s\n"} {
		if _, _, err := SegmentAt(strings.NewReader(bad), 1); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

package transcode

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpritePlan(t *testing.T) {
	tests := []struct {
		dur      float64
		n        int
		interval float64
	}{
		{0, 0, 0},
		{-3, 0, 0},
		{1, 1, 2},
		{6, 3, 2},
		{199, 100, 2},
		{200, 100, 2},
		{600, 100, 6},
		{7200, 100, 72},
	}
	for _, tt := range tests {
		n, iv := SpritePlan(tt.dur)
		if n != tt.n || iv != tt.interval {
			t.Errorf("SpritePlan(%v) = %d, %v; want %d, %v", tt.dur, n, iv, tt.n, tt.interval)
		}
	}
}

func TestSpriteVTT(t *testing.T) {
	got := string(SpriteVTT(12, 2, 23.5))
	if !strings.HasPrefix(got, "WEBVTT\n\n00:00:00.000 --> 00:00:02.000\nsprite.jpg#xywh=0,0,160,90\n") {
		t.Fatalf("start:\n%s", got)
	}
	// frame 11 (index 10) starts the second row; the last cue ends at the duration
	for _, want := range []string{
		"00:00:20.000 --> 00:00:22.000\nsprite.jpg#xywh=0,90,160,90\n",
		"00:00:22.000 --> 00:00:23.500\nsprite.jpg#xywh=160,90,160,90\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if n := strings.Count(got, "-->"); n != 12 {
		t.Errorf("%d cues", n)
	}
	// fewer than 10 frames: one row as wide as the frames
	if one := string(SpriteVTT(3, 2, 6)); !strings.Contains(one, "sprite.jpg#xywh=320,0,160,90") || strings.Contains(one, ",90,160,90") {
		t.Errorf("one row:\n%s", one)
	}
	if long := string(SpriteVTT(1, 72, 4000)); !strings.Contains(long, "00:00:00.000 --> 01:06:40.000") {
		t.Errorf("hours:\n%s", long)
	}
}

func TestSegments(t *testing.T) {
	pl := "#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:4.000,\nseg_000.m4s\n#EXTINF:2.5,\nseg_001.m4s\n#EXT-X-ENDLIST\n"
	names, total, err := Segments(strings.NewReader(pl))
	if err != nil || len(names) != 2 || names[1] != "seg_001.m4s" || total != 6.5 {
		t.Fatalf("got %v %v %v", names, total, err)
	}
	for _, bad := range []string{
		"#EXTINF:4,\n../x.m4s\n", "#EXTINF:4,\nhttp://x/a.m4s\n", "#EXTINF:4,\nsub/a.m4s\n", "#EXTINF:abc,\na.m4s\n", "#EXTINF:0,\na.m4s\n",
	} {
		if _, _, err := Segments(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestSpriteSheet(t *testing.T) {
	dir := t.TempDir()
	var frames []string
	for i := 0; i < 12; i++ {
		img := image.NewRGBA(image.Rect(0, 0, SpriteW, SpriteH))
		c := color.RGBA{R: uint8(i * 20), G: 200, B: 40, A: 255} // #nosec G115 -- small
		for y := 0; y < SpriteH; y++ {
			for x := 0; x < SpriteW; x++ {
				img.Set(x, y, c)
			}
		}
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "f"+string(rune('a'+i))+".jpg")
		if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		frames = append(frames, p)
	}
	sheet, err := SpriteSheet(frames)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(sheet))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 10*SpriteW || b.Dy() != 2*SpriteH {
		t.Fatalf("sheet %v", b)
	}
	// tile 12 (row 2, column 2) carries frame 12's colour
	r, g, _, _ := img.At(SpriteW+SpriteW/2, SpriteH+SpriteH/2).RGBA()
	if g>>8 < 180 || r>>8 < 200 {
		t.Errorf("tile 12 colour r=%d g=%d", r>>8, g>>8)
	}
	if _, err := SpriteSheet(nil); err == nil {
		t.Error("empty sheet accepted")
	}
}

package tenant

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func pngOf(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func TestPrepareLogo(t *testing.T) {
	good := pngOf(200, 100)
	// Valid PNG followed by trailing junk (e.g. a smuggled payload) is re-encoded away.
	withTrailer := append(append([]byte{}, good...), []byte("#EXTM3U junk")...)
	tests := []struct {
		name    string
		in      []byte
		wantErr string
	}{
		{"ok", good, ""},
		{"trailing data dropped", withTrailer, ""},
		{"not png", []byte("GIF89a...."), "must be a PNG"},
		{"too large dims", pngOf(3000, 10), "out of range"},
		{"too many bytes", bytes.Repeat([]byte{0}, MaxLogoBytes+10), "larger than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, hash, err := PrepareLogo(bytes.NewReader(tt.in))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || len(hash) != 12 || bytes.Contains(out, []byte("EXTM3U")) {
				t.Fatalf("out=%d hash=%q err=%v", len(out), hash, err)
			}
			if cfg, err := png.DecodeConfig(bytes.NewReader(out)); err != nil || cfg.Width != 200 {
				t.Fatalf("re-encoded: %+v %v", cfg, err)
			}
		})
	}
	a, h1, _ := PrepareLogo(bytes.NewReader(good))
	_, h2, _ := PrepareLogo(bytes.NewReader(a))
	if h1 != h2 {
		t.Fatal("hash not stable")
	}
}

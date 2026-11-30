package tenant

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
)

// Limits for burned-in watermark logos.
const (
	MaxLogoBytes     = 2 << 20
	MaxLogoDimension = 2048
)

// Burn-in positions.
var LogoPositions = []string{"top-left", "top-right", "bottom-left", "bottom-right"}

// PrepareLogo validates an uploaded PNG and re-encodes it, dropping any ancillary chunks,
// so ffmpeg only ever reads a PNG we produced ourselves. It returns the PNG bytes and a short
// content hash (used in the storage key so in-flight jobs keep their logo).
func PrepareLogo(r io.Reader) ([]byte, string, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxLogoBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("read logo: %w", err)
	}
	if len(raw) > MaxLogoBytes {
		return nil, "", errors.New("logo larger than 2 MiB")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", fmt.Errorf("logo must be a PNG: %w", err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxLogoDimension || cfg.Height > MaxLogoDimension {
		return nil, "", fmt.Errorf("logo dimensions %dx%d out of range (max %d)", cfg.Width, cfg.Height, MaxLogoDimension)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", fmt.Errorf("decode logo: %w", err)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, toNRGBA(img)); err != nil {
		return nil, "", fmt.Errorf("encode logo: %w", err)
	}
	sum := sha256.Sum256(out.Bytes())
	return out.Bytes(), hex.EncodeToString(sum[:6]), nil
}

func toNRGBA(img image.Image) *image.NRGBA {
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

// ValidPosition reports whether p is a supported burn-in position.
func ValidPosition(p string) bool {
	for _, v := range LogoPositions {
		if v == p {
			return true
		}
	}
	return false
}

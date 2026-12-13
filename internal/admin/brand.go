package admin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"time"

	adminassets "media-service/web/admin"
)

// Brand (Phase 19): the name, logo and icon the panel shows come from config (BRAND_NAME,
// BRAND_LOGO_FILE, BRAND_ICON_FILE), so a rename is one setting. The TOTP issuer
// (Config.Issuer) is deliberately separate.

const (
	defaultBrandName = "Oqim"
	maxBrandFile     = 256 << 10
	// brandCSP goes with every logo and icon response. An SVG opened directly is a document on the
	// admin origin, so it must not run script or load anything (sandbox, default-src 'none');
	// inline styles are how SVG files commonly style themselves.
	brandCSP = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
)

var errNotImage = errors.New("want an SVG, PNG or WebP image")

type brandAsset struct {
	body  []byte
	ctype string // image/svg+xml, image/png or image/webp
	ver   string // content hash, for ?v= and the ETag
}

type brand struct {
	name       string
	logo, icon brandAsset
}

// brandView is what the templates get.
type brandView struct {
	Name     string
	LogoURL  string
	IconURL  string
	IconType string
}

func (b *brand) view() brandView {
	return brandView{Name: b.name, LogoURL: "/admin/brand/logo?v=" + b.logo.ver,
		IconURL: "/admin/brand/icon?v=" + b.icon.ver, IconType: b.icon.ctype}
}

// loadBrand reads and checks the configured files, or the embedded defaults.
func loadBrand(name, logoFile, iconFile string) (*brand, error) {
	if name == "" {
		name = defaultBrandName
	}
	b := &brand{name: name}
	var err error
	if b.logo, err = loadBrandAsset(logoFile, "brand/logo.svg"); err != nil {
		return nil, fmt.Errorf("BRAND_LOGO_FILE %s: %w", logoFile, err)
	}
	if b.icon, err = loadBrandAsset(iconFile, "brand/icon.svg"); err != nil {
		return nil, fmt.Errorf("BRAND_ICON_FILE %s: %w", iconFile, err)
	}
	return b, nil
}

func loadBrandAsset(path, def string) (brandAsset, error) {
	var data []byte
	var err error
	if path == "" {
		data, err = fs.ReadFile(adminassets.Brand, def)
	} else {
		data, err = readBrandFile(path)
	}
	if err != nil {
		return brandAsset{}, err
	}
	ctype, err := imageType(data)
	if err != nil {
		return brandAsset{}, err
	}
	sum := sha256.Sum256(data)
	return brandAsset{body: data, ctype: ctype, ver: hex.EncodeToString(sum[:6])}, nil
}

func readBrandFile(path string) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- an operator-set path (BRAND_*_FILE)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxBrandFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBrandFile {
		return nil, fmt.Errorf("larger than %d KB", maxBrandFile>>10)
	}
	return data, nil
}

// imageType accepts PNG, WebP and SVG (XML whose root element is <svg> in the SVG namespace),
// judged by content, not by file name.
func imageType(data []byte) (string, error) {
	switch {
	case len(data) == 0:
		return "", errors.New("empty file")
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", nil
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", nil
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", errNotImage
		}
		if el, ok := tok.(xml.StartElement); ok {
			if el.Name.Local == "svg" && el.Name.Space == "http://www.w3.org/2000/svg" {
				return "image/svg+xml", nil
			}
			return "", errNotImage
		}
	}
}

// brandFile serves the logo or the icon (public: the sign-in pages show them).
func (s *Server) brandFile(pick func(*brand) brandAsset) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := pick(s.brand)
		h := w.Header()
		h.Set("Content-Type", a.ctype)
		h.Set("Content-Security-Policy", brandCSP) // replaces the panel's policy
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "public, max-age=3600")
		h.Set("ETag", `"`+a.ver+`"`)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.body))
	}
}

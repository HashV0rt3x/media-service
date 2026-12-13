package admin

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImageType(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	webp := []byte("RIFF\x24\x00\x00\x00WEBPVP8 ")
	for _, tc := range []struct {
		name string
		data []byte
		want string // "" = rejected
	}{
		{"png", png, "image/png"},
		{"webp", webp, "image/webp"},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>`), "image/svg+xml"},
		{"svg with prolog, doctype and comment", []byte(`<?xml version="1.0"?>` + "\n" +
			`<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">` +
			`<!-- logo --><svg xmlns="http://www.w3.org/2000/svg"></svg>`), "image/svg+xml"},
		{"svg without namespace", []byte(`<svg viewBox="0 0 1 1"></svg>`), ""},
		{"html", []byte(`<html><body><svg xmlns="http://www.w3.org/2000/svg"/></body></html>`), ""},
		{"xhtml root", []byte(`<html xmlns="http://www.w3.org/1999/xhtml"/>`), ""},
		{"text", []byte("hello"), ""},
		{"gif", []byte("GIF89a\x01\x00"), ""},
		{"empty", nil, ""},
	} {
		got, err := imageType(tc.data)
		if got != tc.want || (tc.want == "") != (err != nil) {
			t.Errorf("%s: got %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
}

func TestLoadBrand(t *testing.T) {
	b, err := loadBrand("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	v := b.view()
	if v.Name != "Oqim" || b.logo.ctype != "image/svg+xml" || v.IconType != "image/svg+xml" ||
		v.LogoURL != "/admin/brand/logo?v="+b.logo.ver || len(b.logo.ver) != 12 || b.logo.ver == b.icon.ver {
		t.Fatalf("defaults: %+v logo %s/%s icon %s", v, b.logo.ctype, b.logo.ver, b.icon.ver)
	}

	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	png := write("logo.png", append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 100)...))
	b, err = loadBrand("Sinov", png, "")
	if err != nil || b.name != "Sinov" || b.logo.ctype != "image/png" || b.icon.ctype != "image/svg+xml" {
		t.Fatalf("custom logo: %v %+v", err, b)
	}
	for _, tc := range []struct {
		name, logo, icon, want string
	}{
		{"too large", write("big.svg", append([]byte(`<svg xmlns="http://www.w3.org/2000/svg">`), bytes.Repeat([]byte(" "), maxBrandFile)...)), "",
			"BRAND_LOGO_FILE " + dir + "/big.svg: larger than 256 KB"},
		{"exactly 256 KB is fine", write("max.png", append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, maxBrandFile-8)...)), "", ""},
		{"not an image", "", write("page.html", []byte("<html><script>alert(1)</script></html>")),
			"BRAND_ICON_FILE " + dir + "/page.html: want an SVG, PNG or WebP image"},
		{"missing", filepath.Join(dir, "nope.svg"), "", "BRAND_LOGO_FILE " + dir + "/nope.svg: open"},
	} {
		_, err := loadBrand("", tc.logo, tc.icon)
		if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
}

// Logo responses carry their own strict policy: an SVG opened directly must not run script on
// the admin origin (sandbox) or load anything (default-src 'none').
func TestBrandFileHeaders(t *testing.T) {
	b, err := loadBrand("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{brand: b}
	for _, tc := range []struct {
		name string
		h    http.HandlerFunc
		a    brandAsset
	}{
		{"logo", s.brandFile(func(b *brand) brandAsset { return b.logo }), b.logo},
		{"icon", s.brandFile(func(b *brand) brandAsset { return b.icon }), b.icon},
	} {
		rec := httptest.NewRecorder()
		tc.h(rec, httptest.NewRequest(http.MethodGet, "/brand/"+tc.name, nil))
		h := rec.Header()
		if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), tc.a.body) || h.Get("Content-Type") != "image/svg+xml" ||
			h.Get("Content-Security-Policy") != "default-src 'none'; style-src 'unsafe-inline'; sandbox" ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Cache-Control") != "public, max-age=3600" ||
			h.Get("ETag") != `"`+tc.a.ver+`"` {
			t.Errorf("%s: %d %v", tc.name, rec.Code, h)
		}
		req := httptest.NewRequest(http.MethodGet, "/brand/"+tc.name, nil)
		req.Header.Set("If-None-Match", `"`+tc.a.ver+`"`)
		rec = httptest.NewRecorder()
		tc.h(rec, req)
		if rec.Code != http.StatusNotModified {
			t.Errorf("%s: If-None-Match gave %d", tc.name, rec.Code)
		}
	}
}

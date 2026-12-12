package admin

import (
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	adminassets "media-service/web/admin"
)

type fontFace struct {
	family, src, ranges string
}

func parseFontFaces(t *testing.T, css string) []fontFace {
	t.Helper()
	reFace := regexp.MustCompile(`(?s)@font-face \{(.*?)\}`)
	reFamily := regexp.MustCompile(`font-family: "([^"]+)"`)
	reSrc := regexp.MustCompile(`src: url\("([^"]+)"\)`)
	reRange := regexp.MustCompile(`unicode-range: ([^;]+);`)
	var out []fontFace
	for _, m := range reFace.FindAllStringSubmatch(css, -1) {
		f := fontFace{family: reFamily.FindStringSubmatch(m[1])[1]}
		if s := reSrc.FindStringSubmatch(m[1]); s != nil {
			f.src = s[1]
		}
		if r := reRange.FindStringSubmatch(m[1]); r != nil {
			f.ranges = r[1]
		}
		out = append(out, f)
	}
	return out
}

// coversRune reports whether a CSS unicode-range list (U+0000-00FF, U+0131, …) includes r.
func coversRune(t *testing.T, ranges string, r rune) bool {
	t.Helper()
	for _, part := range strings.Split(ranges, ",") {
		lo, hi, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(part), "U+"), "-")
		if hi == "" {
			hi = lo
		}
		a, err1 := strconv.ParseInt(lo, 16, 32)
		b, err2 := strconv.ParseInt(hi, 16, 32)
		if err1 != nil || err2 != nil {
			t.Fatalf("bad unicode-range part %q", part)
		}
		if int64(r) >= a && int64(r) <= b {
			return true
		}
	}
	return false
}

// The fonts are self-hosted (Phase 19): every face loads a vendored woff2, Uzbek Latin's ʻ (U+02BB)
// and ʼ (U+02BC) come from the preloaded latin files of both families, and the preloads are the
// files the faces load (otherwise the browser fetches them twice). vendor_fonts.py checks the
// glyphs themselves; e2e/oqim_e2e.py checks that the text is drawn without a fallback font.
func TestFontsVendored(t *testing.T) {
	css, err := fs.ReadFile(adminassets.Static, "static/fonts/fonts.css")
	if err != nil {
		t.Fatal(err)
	}
	faces := parseFontFaces(t, string(css))
	srcs := map[string]bool{}
	for _, f := range faces {
		if f.src == "" {
			continue // local() fallback faces
		}
		srcs[f.src] = true
		b, err := fs.ReadFile(adminassets.Static, "static/fonts/"+f.src)
		if err != nil || !bytes.HasPrefix(b, []byte("wOF2")) {
			t.Errorf("%s: %s is not a vendored woff2 (%v)", f.family, f.src, err)
		}
	}
	for _, fam := range []string{"Inter", "Space Grotesk"} {
		latin := strings.ToLower(strings.ReplaceAll(fam, " ", "-")) + "-latin.woff2"
		for _, r := range []rune{'ʻ', 'ʼ'} {
			var from []string
			for _, f := range faces {
				if f.family == fam && f.src != "" && coversRune(t, f.ranges, r) {
					from = append(from, f.src)
				}
			}
			if len(from) != 1 || from[0] != latin {
				t.Errorf("%s: U+%04X should come from %s alone, comes from %v", fam, r, latin, from)
			}
		}
	}
	layout, err := fs.ReadFile(adminassets.Templates, "templates/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	preloads := regexp.MustCompile(`<link rel="preload" href="/admin/static/fonts/([^"?]+)" as="font" type="font/woff2" crossorigin>`).
		FindAllSubmatch(layout, -1)
	if len(preloads) != 2 {
		t.Errorf("want 2 font preloads in layout.html, got %d", len(preloads))
	}
	for _, m := range preloads {
		if !srcs[string(m[1])] {
			t.Errorf("preload %s is not a file fonts.css loads", m[1])
		}
	}
	for _, f := range []string{"static/fonts/OFL-Inter.txt", "static/fonts/OFL-SpaceGrotesk.txt"} {
		if _, err := fs.Stat(adminassets.Static, f); err != nil {
			t.Errorf("licence file %s missing", f)
		}
	}
}

func TestStaticFontTypes(t *testing.T) {
	sub, err := fs.Sub(adminassets.Static, "static")
	if err != nil {
		t.Fatal(err)
	}
	h := staticHandler(sub)
	for _, tc := range []struct{ path, ctype string }{
		{"/fonts/inter-latin.woff2", "font/woff2"},
		{"/fonts/space-grotesk-latin.woff2", "font/woff2"},
		{"/fonts/fonts.css", "text/css; charset=utf-8"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != tc.ctype {
			t.Errorf("%s: %d %q, want 200 %q", tc.path, rec.Code, rec.Header().Get("Content-Type"), tc.ctype)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
			t.Errorf("%s: Cache-Control %q", tc.path, cc)
		}
	}
}

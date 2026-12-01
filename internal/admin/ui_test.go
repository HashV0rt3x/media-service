package admin

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	adminassets "media-service/web/admin"
)

func TestIconHelpers(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want []string // substrings; empty = must render nothing
	}{
		{"3d small uses 48 + 2x 96", string(icon3d("videos", 24, false)), []string{`videos-48.webp`, `videos-96.webp`, ` 2x"`, `width="24" height="24"`, `alt=""`}},
		{"3d large uses 96", string(icon3d("dropzone", 80, true)), []string{`dropzone-96.webp`, `width="80"`, `loading="lazy"`}},
		{"3d unknown slug", string(icon3d("../../etc/passwd", 24, false)), nil},
		{"3d bad size", string(icon3d("videos", 0, false)), nil},
		{"line icon", string(icon("upload")), []string{`<use href="#i-upload">`, `aria-hidden="true"`}},
		{"line icon unknown", string(icon(`x"><script>`)), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.want) == 0 {
				if tc.got != "" {
					t.Fatalf("want empty, got %q", tc.got)
				}
				return
			}
			for _, w := range tc.want {
				if !strings.Contains(tc.got, w) {
					t.Errorf("%q missing %q", tc.got, w)
				}
			}
		})
	}
}

// Every icon a template or the nav uses is vendored (a missing icon would silently render nothing).
func TestTemplateIconsVendored(t *testing.T) {
	re3d := regexp.MustCompile(`\{\{i3dl? "([a-z0-9-]+)"`)
	reLine := regexp.MustCompile(`\{\{icon "([a-z0-9-]+)"`)
	_ = fs.WalkDir(adminassets.Templates, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := fs.ReadFile(adminassets.Templates, p)
		for _, m := range re3d.FindAllSubmatch(b, -1) {
			if !icons3d[string(m[1])] {
				t.Errorf("%s: 3D icon %q is not vendored", p, m[1])
			}
		}
		for _, m := range reLine.FindAllSubmatch(b, -1) {
			if !lineIcons[string(m[1])] {
				t.Errorf("%s: line icon %q is not in the sprite", p, m[1])
			}
		}
		return nil
	})
	for _, n := range navItems {
		if !icons3d[n.Icon] {
			t.Errorf("nav %s: icon %q is not vendored", n.Key, n.Icon)
		}
		if _, ok := messages["uz"]["nav."+n.Key]; !ok {
			t.Errorf("nav %s has no label", n.Key)
		}
	}
	for _, f := range []string{"static/icons3d/LICENSE", "static/lucide.LICENSE.txt"} {
		if _, err := fs.Stat(adminassets.Static, f); err != nil {
			t.Errorf("licence file %s missing", f)
		}
	}
}

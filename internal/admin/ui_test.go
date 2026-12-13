package admin

import (
	"io/fs"
	"regexp"
	"strconv"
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
		{"3d 24px: width descriptors so 2x screens pick the 48 px file", string(icon3d("videos", 24, false)),
			[]string{`src="/admin/static/icons3d/videos-48.webp`, `-48.webp?v=` + adminassets.Version + ` 48w`, `-96.webp?v=` + adminassets.Version + ` 96w"`, `sizes="24px"`, `width="24" height="24"`, `alt=""`}},
		{"3d 48px lazy", string(icon3d("dropzone", 48, true)), []string{`sizes="48px"`, `width="48"`, `loading="lazy"`}},
		{"3d above 48px would upscale the 96 px source on 2x screens", string(icon3d("dropzone", 49, false)), nil},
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
	re3d := regexp.MustCompile(`\{\{i3dl? "([a-z0-9-]+)" ([0-9]+)\}\}`)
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
			if px, _ := strconv.Atoi(string(m[2])); px > maxIcon3D {
				t.Errorf("%s: 3D icon %q at %d px would be upscaled (max %d)", p, m[1], px, maxIcon3D)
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
		if !lineIcons[n.Icon] {
			t.Errorf("nav %s: icon %q is not in the sprite", n.Key, n.Icon)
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

func TestInitials(t *testing.T) {
	for _, tc := range []struct{ name, email, want string }{
		{"Jaloliddin Axmedov", "x@example.uz", "JA"},
		{"  admin   chrome  ", "", "AC"},
		{"Oybek", "", "O"},
		{"ali vali g'ani", "", "AV"},
		{"шахноза каримова", "", "ШК"},
		{"", "ops@example.uz", "O"},
		{"'Ali' (test)", "", "AT"},
		{"", "", ""},
	} {
		if got := initials(tc.name, tc.email); got != tc.want {
			t.Errorf("initials(%q, %q) = %q, want %q", tc.name, tc.email, got, tc.want)
		}
	}
}

func TestGroupNav(t *testing.T) {
	got := groupNav([]navItem{{Key: "a", Section: "s1"}, {Key: "b", Section: "s1"}, {Key: "c", Section: "s2"}})
	if len(got) != 2 || got[0].Section != "s1" || len(got[0].Items) != 2 || got[1].Section != "s2" || got[1].Items[0].Key != "c" {
		t.Fatalf("groups %+v", got)
	}
	if groupNav(nil) != nil {
		t.Fatal("no items, no groups")
	}
}

package admin

import (
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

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

func TestTimeLeft(t *testing.T) {
	for _, tc := range []struct {
		lang string
		d    time.Duration
		want string
	}{
		{"uz", 47*time.Hour + 59*time.Minute, "47 soat qoldi"},
		{"uz", time.Hour, "1 soat qoldi"},
		{"uz", 59*time.Minute + 30*time.Second, "59 daqiqa qoldi"},
		{"uz", 20 * time.Second, "1 daqiqa qoldi"},
		{"en", 3 * time.Hour, "3 h left"},
		{"en", 5 * time.Minute, "5 min left"},
		{"uz", 0, ""},
		{"uz", -time.Minute, ""},
	} {
		if got := timeLeft(tc.lang, tc.d); got != tc.want {
			t.Errorf("timeLeft(%s, %v) = %q, want %q", tc.lang, tc.d, got, tc.want)
		}
	}
}

func TestAvatarTone(t *testing.T) {
	css, err := fs.ReadFile(adminassets.Static, "static/admin.css")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int]bool{}
	for i := range 200 {
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		n := avatarTone(id)
		if n < 0 || n > 5 || avatarTone(id) != n {
			t.Fatalf("avatarTone(%s) = %d, want the same 0–5 every time", id, n)
		}
		seen[n] = true
	}
	for n := range 6 {
		if !seen[n] {
			t.Errorf("200 ids never use tone %d", n)
		}
		if !strings.Contains(string(css), ".tone-"+strconv.Itoa(n)+" ") {
			t.Errorf("admin.css has no .tone-%d", n)
		}
	}
}

func TestAuditRanges(t *testing.T) {
	// 20:30 UTC on 13 Dec is already 14 Dec in Tashkent (UTC+5): "today" is the panel's day.
	now := time.Date(2026, 12, 13, 20, 30, 0, 0, time.UTC)
	tests := []struct {
		name    string
		v       auditView
		wantURL []string
		wantOn  int // index of the period that is on, -1 for none
	}{
		{"no filters", auditView{}, []string{
			"/admin/audit",
			"/admin/audit?from=2026-12-14&to=2026-12-14",
			"/admin/audit?from=2026-12-08&to=2026-12-14",
			"/admin/audit?from=2026-11-15&to=2026-12-14",
		}, 0},
		{"other filters kept", auditView{Email: "a+b@example.com", Action: "video.delete", From: "2026-12-08", To: "2026-12-14"}, []string{
			"/admin/audit?action=video.delete&admin=a%2Bb%40example.com",
			"/admin/audit?action=video.delete&admin=a%2Bb%40example.com&from=2026-12-14&to=2026-12-14",
			"/admin/audit?action=video.delete&admin=a%2Bb%40example.com&from=2026-12-08&to=2026-12-14",
			"/admin/audit?action=video.delete&admin=a%2Bb%40example.com&from=2026-11-15&to=2026-12-14",
		}, 2},
		{"custom dates", auditView{From: "2026-12-01", To: "2026-12-14"}, nil, -1},
		{"open end", auditView{From: "2026-12-14"}, nil, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := auditRanges(tt.v, now)
			if len(got) != 4 {
				t.Fatalf("got %d periods, want 4", len(got))
			}
			for i, r := range got {
				if tt.wantURL != nil && r.URL != tt.wantURL[i] {
					t.Errorf("period %d: URL %q, want %q", i, r.URL, tt.wantURL[i])
				}
				if r.On != (i == tt.wantOn) {
					t.Errorf("period %d (%s): on = %v", i, r.Label, r.On)
				}
				if _, ok := messages["uz"][r.Label]; !ok {
					t.Errorf("period %d: no message %q", i, r.Label)
				}
			}
		})
	}
}

func TestParseDateInPanelZone(t *testing.T) {
	tests := []struct {
		in   string
		want string // UTC; "" = no filter
	}{
		{"2026-12-14", "2026-12-13T19:00:00Z"}, // midnight in Tashkent (UTC+5)
		{"2026-01-01", "2025-12-31T19:00:00Z"},
		{"", ""},
		{"14.12.2026", ""},
		{"2026-02-30", ""},
	}
	for _, tt := range tests {
		got := parseDate(tt.in)
		switch {
		case tt.want == "" && got != nil:
			t.Errorf("parseDate(%q) = %v, want nil", tt.in, got)
		case tt.want != "" && (got == nil || got.UTC().Format(time.RFC3339) != tt.want):
			t.Errorf("parseDate(%q) = %v, want %s", tt.in, got, tt.want)
		}
	}
}

func TestLongDateAndShortTime(t *testing.T) {
	for _, tt := range []struct {
		at       time.Time
		uz, en   string
		short    string // shortTime(at, now)
		nowUTC   time.Time
		descript string
	}{
		{time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC), "Shanba, 12-dekabr", "Saturday, 12 December", "15:00",
			time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC), "same day in Tashkent"},
		{time.Date(2026, 12, 12, 19, 30, 0, 0, time.UTC), "Yakshanba, 13-dekabr", "Sunday, 13 December", "00:30",
			time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC), "already the next day in Tashkent"},
		{time.Date(2026, 1, 5, 18, 59, 0, 0, time.UTC), "Dushanba, 5-yanvar", "Monday, 5 January", "2026-01-05",
			time.Date(2026, 1, 5, 19, 0, 0, 0, time.UTC), "a minute before midnight, seen after it"},
	} {
		if got := longDate("uz", tt.at); got != tt.uz {
			t.Errorf("%s: longDate uz = %q, want %q", tt.descript, got, tt.uz)
		}
		if got := longDate("en", tt.at); got != tt.en {
			t.Errorf("%s: longDate en = %q, want %q", tt.descript, got, tt.en)
		}
		if got := shortTime(tt.at, tt.nowUTC); got != tt.short {
			t.Errorf("%s: shortTime = %q, want %q", tt.descript, got, tt.short)
		}
	}
}

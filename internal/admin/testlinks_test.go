package admin

import (
	"strings"
	"testing"
)

func TestTestViewer(t *testing.T) {
	long := strings.Repeat("a", 70) + "@example.uz"
	for _, tc := range []struct{ email, want string }{
		{"editor@myrobo.uz", "test:editor@myrobo.uz"},
		{"o.ali+qa@myrobo.uz", "test:o.ali+qa@myrobo.uz"},
		{long, ("test:" + long)[:64]},
		{strings.Repeat("ж", 40) + "@x.uz", "test:" + strings.Repeat("ж", 29)}, // cut on a rune boundary
		{"a'b@x.uz", "test:admin"},                                             // outside the watermark alphabet
		{"a<b>@x.uz", "test:admin"},                                            // outside the watermark alphabet
	} {
		if got := testViewer(tc.email); got != tc.want {
			t.Errorf("testViewer(%q) = %q, want %q", tc.email, got, tc.want)
		}
	}
}

func TestValidTestLinkTTL(t *testing.T) {
	for sec, want := range map[int]bool{300: true, 3600: true, 86400: true, 0: false, 60: false, 86401: false, -300: false, 172800: false} {
		if validTestLinkTTL(sec) != want {
			t.Errorf("validTestLinkTTL(%d) != %v", sec, want)
		}
	}
}

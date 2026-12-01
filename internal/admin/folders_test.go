package admin

import "testing"

func TestTitleFromFilename(t *testing.T) {
	for in, want := range map[string]string{
		"Lesson 1.mp4": "Lesson 1", "Lesson 1.final.MOV": "Lesson 1.final", "no-ext": "no-ext", ".hidden": ".hidden",
		"Course/Week 1/intro.mkv": "intro", `C:\videos\a.webm`: "a", "  spaced .mp4": "spaced",
	} {
		if got := titleFromFilename(in); got != want {
			t.Errorf("titleFromFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanFolderName(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"Week 1", "Week 1", true},
		{"  Week 1  ", "Week 1", true},
		{"a/b", "a_b", true},
		{`a\b`, "a_b", true},
		{"tab\there", "tab_here", true},
		{"", "", false},
		{"   ", "", false},
		{".", ".", false},
		{"..", "..", false},
	}
	for _, tc := range tests {
		got, ok := cleanFolderName(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("cleanFolderName(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	long := make([]rune, 300)
	for i := range long {
		long[i] = 'ж'
	}
	if got, ok := cleanFolderName(string(long)); !ok || len([]rune(got)) != 255 {
		t.Errorf("long name: %d runes", len([]rune(got)))
	}
}

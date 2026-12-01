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

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSubstitute(t *testing.T) {
	vars := map[string]string{"BASE_URL": "https://media.example.com", "VIDEO_ID": "3f2b6c1e-8a4d-4f0b-9c7e-2d5a1b6e9f30",
		"UPLOAD_URL": "https://media.example.com/v1/uploads/ab12?x=1&y=%2F"}
	got, err := substitute(`curl "{{BASE_URL}}/v1/videos/{{VIDEO_ID}}" -I "{{UPLOAD_URL}}"`, vars)
	if err != nil || got != `curl "https://media.example.com/v1/videos/3f2b6c1e-8a4d-4f0b-9c7e-2d5a1b6e9f30" -I "https://media.example.com/v1/uploads/ab12?x=1&y=%2F"` {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := substitute(`curl "{{API_KEY}}"`, vars); err == nil {
		t.Error("missing value accepted")
	}
	for _, bad := range []string{`x"; rm -rf ~; "`, "$(id)", "`id`", "a b", "x'y", "a;b", "a|b", "a\nb", `a\b`} {
		if _, err := substitute(`curl "{{V}}"`, map[string]string{"V": bad}); err == nil {
			t.Errorf("unsafe value accepted: %q", bad)
		}
	}
}

func TestCapture(t *testing.T) {
	body := []byte(`{"data":{"id":"abc","n":3,"ok":true},"video":{"id":null}}`)
	hdr := map[string]string{"location": "https://media.example.com/v1/uploads/x"}
	for from, want := range map[string]string{"data.id": "abc", "data.n": "3", "data.ok": "true",
		"header:Location": "https://media.example.com/v1/uploads/x"} {
		if got, err := capture(from, body, hdr); err != nil || got != want {
			t.Errorf("%s: %q %v", from, got, err)
		}
	}
	for _, from := range []string{"video.id", "data.missing", "data.id.x", "header:X-None"} {
		if _, err := capture(from, body, hdr); err == nil {
			t.Errorf("%s: no error", from)
		}
	}
}

func TestMapFiles(t *testing.T) {
	src := t.TempDir() + "/a.srt"
	if err := os.WriteFile(src, []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := mapFiles("lesson.uz.srt=" + src)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if b, err := os.ReadFile(filepath.Join(dir, "lesson.uz.srt")); err != nil || string(b) != "1\n" {
		t.Fatalf("%q %v", b, err)
	}
	for _, bad := range []string{"x", "=a", "../x=" + src, "a/b=" + src, "ok=/does/not/exist"} {
		if d, err := mapFiles(bad); err == nil {
			_ = os.RemoveAll(d)
			t.Errorf("accepted %q", bad)
		}
	}
}

package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateKey(t *testing.T) {
	tests := []struct {
		key string
		ok  bool
	}{
		{"uploads/abc", true},
		{"videos/1f0e/360p/seg_00001.m4s", true},
		{"videos/1f0e/master.m3u8", true},
		{"", false},
		{"/etc/passwd", false},
		{"videos/../../etc/passwd", false},
		{"videos/./x", false},
		{"videos//x", false},
		{"videos/x/", false},
		{"videos/.hidden", false},
		{"videos/a b", false},
		{"videos/a\x00b", false},
		{`videos\..\x`, false},
		{strings.Repeat("a", 513), false},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			err := ValidateKey(tt.key)
			if (err == nil) != tt.ok {
				t.Fatalf("ValidateKey(%q) = %v, want ok=%v", tt.key, err, tt.ok)
			}
		})
	}
}

func TestLocalFS(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	s, err := NewLocalFS(root)
	if err != nil {
		t.Fatal(err)
	}

	key := RenditionKey("vid1", "360p", "index.m3u8")
	if ok, err := s.Exists(ctx, key); err != nil || ok {
		t.Fatalf("Exists before put = %v, %v", ok, err)
	}
	if _, err := s.Open(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Open missing: want ErrNotFound, got %v", err)
	}
	if _, err := s.Size(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Size missing: want ErrNotFound, got %v", err)
	}

	if err := s.Put(ctx, key, strings.NewReader("#EXTM3U\n")); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Exists(ctx, key); !ok {
		t.Fatal("Exists after put = false")
	}
	if n, _ := s.Size(ctx, key); n != 8 {
		t.Fatalf("Size = %d", n)
	}
	rc, err := s.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "#EXTM3U\n" {
		t.Fatalf("content %q", b)
	}

	// Overwrite is atomic and leaves no temp files.
	if err := s.Put(ctx, key, strings.NewReader("v2")); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "videos", "vid1", "360p"))
	if len(entries) != 1 {
		t.Fatalf("expected exactly one file, got %d", len(entries))
	}
	fi, _ := os.Stat(filepath.Join(root, "videos", "vid1", "360p", "index.m3u8"))
	if fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}

	p, err := s.PathFor(key)
	if err != nil || p != filepath.Join(root, "videos/vid1/360p/index.m3u8") {
		t.Fatalf("PathFor = %q, %v", p, err)
	}
	if _, err := s.PathFor("../x"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("PathFor traversal: %v", err)
	}
	if err := s.Put(ctx, "../escape", strings.NewReader("x")); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("Put traversal: %v", err)
	}

	if err := s.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatalf("Delete missing should be nil, got %v", err)
	}

	_ = s.Put(ctx, MasterPlaylistKey("vid1"), strings.NewReader("m"))
	_ = s.Put(ctx, PosterKey("vid1"), strings.NewReader("p"))
	if err := s.DeletePrefix(ctx, VideoPrefix("vid1")); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Exists(ctx, MasterPlaylistKey("vid1")); ok {
		t.Fatal("prefix not deleted")
	}

	dir, err := s.UploadsDir()
	if err != nil || dir != filepath.Join(root, "uploads") {
		t.Fatalf("UploadsDir = %q, %v", dir, err)
	}
}

func TestLocalFSPutCancelled(t *testing.T) {
	s, _ := NewLocalFS(t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Put(ctx, "uploads/x", strings.NewReader("data")); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if ok, _ := s.Exists(context.Background(), "uploads/x"); ok {
		t.Fatal("cancelled put left a file")
	}
}

package fetch

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	f := New(false)
	tests := []struct {
		url  string
		want error
	}{
		{"https://cdn.example.com/video.mp4", nil},
		{"http://cdn.example.com/video.mp4", nil},
		{"ftp://cdn.example.com/video.mp4", ErrBadURL},
		{"https://user:pass@cdn.example.com/v.mp4", ErrBadURL},
		{"/relative/v.mp4", ErrBadURL},
		{"https://www.youtube.com/watch?v=abc", ErrNotSupported},
		{"https://youtu.be/abc", ErrNotSupported},
		{"http://localhost/v.mp4", ErrBlocked},
		{"http://127.0.0.1/v.mp4", ErrBlocked},
		{"http://10.0.0.5/v.mp4", ErrBlocked},
		{"http://169.254.169.254/latest/meta-data", ErrBlocked},
		{"http://[::1]/v.mp4", ErrBlocked},
		{"http://metadata.google.internal/v.mp4", ErrBlocked},
		{"https://example.com/" + strings.Repeat("a", 2100), ErrBadURL},
	}
	for _, tt := range tests {
		if _, err := f.Validate(tt.url); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.url, err, tt.want)
		}
	}
}

// A public-looking name that resolves to loopback is refused at dial time (DNS rebinding), and
// so is a redirect to a private address.
func TestDialGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "x") }))
	defer srv.Close()
	f := New(false)
	for _, u := range []string{
		strings.Replace(srv.URL, "127.0.0.1", "localtest.me", 1), // public DNS name pointing at 127.0.0.1
	} {
		if _, _, err := f.Open(context.Background(), u, 10); err == nil {
			t.Errorf("%s was fetched", u)
		}
	}
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/secret", http.StatusFound)
	}))
	defer redir.Close()
	dev := New(true) // the first hop is allowed (test server), the redirect target is checked again
	dev.allowPrivate = false
	if _, _, err := dev.Open(context.Background(), redir.URL, 10); err == nil {
		t.Error("redirect to a private address was followed")
	}
}

func TestSizeLimitAndStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write(bytes.Repeat([]byte("x"), 100))
		case "/chunked":
			for range 10 {
				_, _ = w.Write(bytes.Repeat([]byte("x"), 10))
				w.(http.Flusher).Flush()
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := New(true)
	if _, _, err := f.Open(context.Background(), srv.URL+"/big", 50); !errors.Is(err, ErrTooLarge) {
		t.Errorf("declared size: %v", err)
	}
	rc, _, err := f.Open(context.Background(), srv.URL+"/chunked", 50)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(rc); !errors.Is(err, ErrTooLarge) {
		t.Errorf("streamed size: %v", err)
	}
	_, _, err = f.Open(context.Background(), srv.URL+"/missing", 50)
	var he *HTTPError
	if !errors.As(err, &he) || he.Status != 404 || !Permanent(err) {
		t.Errorf("404: %v", err)
	}
}

func TestImageJPEG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var pngData bytes.Buffer
	_ = png.Encode(&pngData, img)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p.png":
			_, _ = w.Write(append(pngData.Bytes(), []byte("<script>trailing</script>")...))
		default:
			_, _ = io.WriteString(w, "<html>not an image</html>")
		}
	}))
	defer srv.Close()
	f := New(true)
	out, err := f.ImageJPEG(context.Background(), srv.URL+"/p.png")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != 64 || cfg.Height != 48 || bytes.Contains(out, []byte("script")) {
		t.Fatalf("re-encoded: %+v %v", cfg, err)
	}
	if _, err := f.ImageJPEG(context.Background(), srv.URL+"/x.jpg"); !errors.Is(err, ErrNotImage) || !Permanent(err) {
		t.Fatalf("html as image: %v", err)
	}
}

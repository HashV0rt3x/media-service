// Package fetch downloads files from customer-supplied URLs (compatibility API: X-Video-URL,
// X-Poster-URL) without letting the URL reach our own network: only http(s), no credentials,
// a dialer that refuses non-public addresses after DNS resolution (also on every redirect, which
// defeats DNS rebinding), at most 5 redirects, bounded header time and a hard size limit.
package fetch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // decoders accepted for poster images
	"image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"media-service/internal/webhook"
)

// Errors.
var (
	ErrBadURL           = errors.New("url must be an absolute http(s) URL without credentials")
	ErrBlocked          = errors.New("url points to a non-public address")
	ErrTooLarge         = errors.New("file is larger than allowed")
	ErrNotSupported     = errors.New("this kind of link is not supported (direct file links only)")
	ErrNotImage         = errors.New("not a JPEG, PNG or GIF image")
	errTooManyRedirects = errors.New("too many redirects")
)

// HTTPError is a non-2xx answer of the remote server.
type HTTPError struct{ Status int }

func (e *HTTPError) Error() string { return fmt.Sprintf("remote server answered HTTP %d", e.Status) }

// Fetcher downloads from validated URLs.
type Fetcher struct {
	client       *http.Client
	allowPrivate bool
}

// New returns a Fetcher. allowPrivate is for tests and development only.
func New(allowPrivate bool) *Fetcher {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if !allowPrivate {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || !webhook.PublicAddr(ip) {
				return fmt.Errorf("%w: %s", ErrBlocked, host)
			}
			return nil
		}
	}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	f := &Fetcher{allowPrivate: allowPrivate}
	f.client = &http.Client{Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errTooManyRedirects
		}
		_, err := f.Validate(req.URL.String())
		return err
	}}
	return f
}

var youtubeHosts = []string{"youtube.com", "youtu.be", "youtube-nocookie.com"}

// Validate checks a URL before any request is made.
func (f *Fetcher) Validate(raw string) (*url.URL, error) {
	if len(raw) > 2048 {
		return nil, ErrBadURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Opaque != "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, ErrBadURL
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	for _, y := range youtubeHosts {
		if host == y || strings.HasSuffix(host, "."+y) {
			return nil, ErrNotSupported
		}
	}
	if f.allowPrivate {
		return u, nil
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") {
		return nil, ErrBlocked
	}
	if ip, err := netip.ParseAddr(host); err == nil && !webhook.PublicAddr(ip) {
		return nil, ErrBlocked
	}
	return u, nil
}

// Open starts a download. The body fails with ErrTooLarge once it exceeds maxBytes.
func (f *Fetcher) Open(ctx context.Context, raw string, maxBytes int64) (io.ReadCloser, int64, error) {
	u, err := f.Validate(raw)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, ErrBadURL
	}
	req.Header.Set("User-Agent", "media-service-fetch/1.0")
	res, err := f.client.Do(req)
	if err != nil {
		if errors.Is(err, ErrBlocked) {
			return nil, 0, ErrBlocked
		}
		return nil, 0, fmt.Errorf("download: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		_ = res.Body.Close()
		return nil, 0, &HTTPError{Status: res.StatusCode}
	}
	if res.ContentLength > maxBytes {
		_ = res.Body.Close()
		return nil, 0, ErrTooLarge
	}
	return &limited{rc: res.Body, left: maxBytes}, res.ContentLength, nil
}

type limited struct {
	rc   io.ReadCloser
	left int64
}

func (l *limited) Read(p []byte) (int, error) {
	if l.left < 0 {
		return 0, ErrTooLarge
	}
	if int64(len(p)) > l.left+1 {
		p = p[:l.left+1]
	}
	n, err := l.rc.Read(p)
	l.left -= int64(n)
	if l.left < 0 {
		return n, ErrTooLarge
	}
	return n, err
}

func (l *limited) Close() error { return l.rc.Close() }

// Image limits.
const (
	MaxImageBytes = 10 << 20
	MaxImageSide  = 8192
)

// ImageJPEG downloads an image (JPEG, PNG or GIF, at most 10 MB and 8192 px a side) and returns it
// re-encoded as JPEG, so nothing of the original file (metadata, trailing data) is served.
func (f *Fetcher) ImageJPEG(ctx context.Context, raw string) ([]byte, error) {
	rc, _, err := f.Open(ctx, raw, MaxImageBytes)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, ErrNotImage
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxImageSide || cfg.Height > MaxImageSide {
		return nil, fmt.Errorf("%w: %dx%d (max %d px a side)", ErrNotImage, cfg.Width, cfg.Height, MaxImageSide)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrNotImage
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 85}); err != nil {
		return nil, fmt.Errorf("encode poster: %w", err)
	}
	return out.Bytes(), nil
}

// Permanent reports whether retrying cannot help (bad URL, blocked, too large, not found, …).
func Permanent(err error) bool {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Status >= 400 && he.Status < 500 && he.Status != http.StatusTooManyRequests && he.Status != http.StatusRequestTimeout
	}
	return errors.Is(err, ErrBadURL) || errors.Is(err, ErrBlocked) || errors.Is(err, ErrTooLarge) ||
		errors.Is(err, ErrNotSupported) || errors.Is(err, ErrNotImage) || errors.Is(err, errTooManyRedirects)
}

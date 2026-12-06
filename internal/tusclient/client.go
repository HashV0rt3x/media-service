// Package tusclient is a minimal tus 1.0 client (creation + resumable PATCH) used by the
// operator CLI and integration tests.
package tusclient

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// Client talks to a tus server. Auth is sent as "Authorization: Bearer <Auth>".
type Client struct {
	HTTP *http.Client
	Auth string
}

func (c *Client) do(req *http.Request) (*http.Response, error) {
	req.Header.Set("Tus-Resumable", "1.0.0")
	if c.Auth != "" {
		req.Header.Set("Authorization", "Bearer "+c.Auth)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	return hc.Do(req)
}

// StatusError is returned for unexpected HTTP statuses.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string { return fmt.Sprintf("tus: HTTP %d: %s", e.Code, e.Body) }

func statusErr(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return &StatusError{Code: resp.StatusCode, Body: strings.TrimSpace(string(b))}
}

func encodeMeta(meta map[string]string) string {
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+" "+base64.StdEncoding.EncodeToString([]byte(meta[k])))
	}
	return strings.Join(parts, ",")
}

// Create creates an upload of size bytes and returns its URL.
func (c *Client) Create(ctx context.Context, endpoint string, size int64, meta map[string]string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Upload-Length", strconv.FormatInt(size, 10))
	if len(meta) > 0 {
		req.Header.Set("Upload-Metadata", encodeMeta(meta))
	}
	resp, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("tus create: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		return "", statusErr(resp)
	}
	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", errors.New("tus create: no Location header")
	}
	u, err := req.URL.Parse(loc)
	if err != nil {
		return "", fmt.Errorf("tus create: bad Location: %w", err)
	}
	return u.String(), nil
}

// Offset returns the number of bytes the server has for the upload.
func (c *Client) Offset(ctx context.Context, uploadURL string) (offset, length int64, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, uploadURL, nil)
	if err != nil {
		return 0, 0, err
	}
	resp, err := c.do(req)
	if err != nil {
		return 0, 0, fmt.Errorf("tus head: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, 0, &StatusError{Code: resp.StatusCode}
	}
	offset, err = strconv.ParseInt(resp.Header.Get("Upload-Offset"), 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("tus head: bad Upload-Offset: %w", err)
	}
	length, _ = strconv.ParseInt(resp.Header.Get("Upload-Length"), 10, 64)
	return offset, length, nil
}

// Patch sends n bytes from r starting at offset; returns the new offset.
func (c *Client) Patch(ctx context.Context, uploadURL string, offset int64, r io.Reader, n int64) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, uploadURL, io.LimitReader(r, n))
	if err != nil {
		return 0, err
	}
	req.ContentLength = n
	req.Header.Set("Content-Type", "application/offset+octet-stream")
	req.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))
	resp, err := c.do(req)
	if err != nil {
		return 0, fmt.Errorf("tus patch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		return 0, statusErr(resp)
	}
	return strconv.ParseInt(resp.Header.Get("Upload-Offset"), 10, 64)
}

// Progress is called after each chunk.
type Progress func(offset, total int64)

// Resume uploads the rest of src (size bytes) to uploadURL, starting from the server's
// offset, in chunks of chunkSize. src must support Seek.
func (c *Client) Resume(ctx context.Context, uploadURL string, src io.ReadSeeker, size, chunkSize int64, progress Progress) error {
	off, _, err := c.Offset(ctx, uploadURL)
	if err != nil {
		return err
	}
	for off < size {
		if _, err := src.Seek(off, io.SeekStart); err != nil {
			return fmt.Errorf("seek: %w", err)
		}
		n := min(chunkSize, size-off)
		next, err := c.Patch(ctx, uploadURL, off, src, n)
		if err != nil {
			return err
		}
		if next <= off {
			return fmt.Errorf("tus: server did not advance offset (%d)", next)
		}
		off = next
		if progress != nil {
			progress(off, size)
		}
	}
	return nil
}


package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"media-service/internal/tusclient"
)

// cmdUpload uploads a file through the public API (create video + resumable tus upload).
// The API key is read from MEDIA_API_KEY so it does not show up in process listings.
func cmdUpload(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("upload", flag.ContinueOnError)
	base := fs.String("base-url", "http://localhost:8000", "public base URL of the service")
	file := fs.String("file", "", "file to upload (required)")
	title := fs.String("title", "", "video title (default: file name)")
	chunkMB := fs.Int64("chunk-mb", 64, "PATCH chunk size in MiB")
	stopAfter := fs.Int64("stop-after-bytes", 0, "simulate a dropped connection after sending this many bytes in this run")
	videoID := fs.String("video", "", "resume the upload of an existing video id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	key := os.Getenv("MEDIA_API_KEY")
	if key == "" || *file == "" {
		return errors.New("MEDIA_API_KEY env and --file are required")
	}
	f, err := os.Open(*file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	size := st.Size()
	baseURL := strings.TrimRight(*base, "/")
	hc := &http.Client{Timeout: 0}
	tc := &tusclient.Client{HTTP: hc, Auth: key}

	var uploadURL string
	if *videoID == "" {
		if *title == "" {
			*title = filepath.Base(*file)
		}
		body, _ := json.Marshal(map[string]any{"title": *title, "size_bytes": size})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/videos", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(req)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusCreated {
			b, _ := io.ReadAll(resp.Body)
			return fmt.Errorf("create video: HTTP %d: %s", resp.StatusCode, b)
		}
		var cr struct {
			Video struct {
				ID string `json:"id"`
			} `json:"video"`
			Upload struct {
				URL      string            `json:"url"`
				Token    string            `json:"token"`
				Metadata map[string]string `json:"metadata"`
			} `json:"upload"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
			return err
		}
		*videoID = cr.Video.ID
		// Create the upload with the per-video upload token, exactly like a browser would.
		tokClient := &tusclient.Client{HTTP: hc, Auth: cr.Upload.Token}
		meta := map[string]string{"video_id": cr.Video.ID, "filename": filepath.Base(*file)}
		uploadURL, err = tokClient.Create(ctx, cr.Upload.URL, size, meta)
		if err != nil {
			return err
		}
		fmt.Printf("video %s created, upload %s\n", *videoID, uploadURL)
	} else {
		uploadURL = baseURL + "/v1/uploads/" + *videoID
	}

	runCtx := ctx
	var src io.ReadSeeker = f
	if *stopAfter > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithCancel(ctx)
		defer cancel()
		src = &cutoffReader{rs: f, left: *stopAfter, cancel: cancel}
	}
	start := time.Now()
	last := time.Now()
	err = tc.Resume(runCtx, uploadURL, src, size, *chunkMB<<20, func(off, total int64) {
		if time.Since(last) > 2*time.Second || off == total {
			fmt.Printf("  %6.1f%%  %d/%d bytes\n", float64(off)*100/float64(total), off, total)
			last = time.Now()
		}
	})
	off, _, herr := tc.Offset(ctx, uploadURL)
	if err != nil {
		if herr == nil {
			fmt.Printf("upload interrupted at server offset %d/%d (%v)\nresume with: mediactl upload --file %s --video %s\n", off, size, err, *file, *videoID)
		}
		return fmt.Errorf("upload interrupted: %w", err)
	}
	fmt.Printf("upload complete: %d bytes in %s (server offset %d)\n", size, time.Since(start).Round(time.Millisecond), off)
	return nil
}

// cutoffReader simulates a dropped connection: after left bytes it cancels the request.
type cutoffReader struct {
	rs     io.ReadSeeker
	left   int64
	cancel context.CancelFunc
}

func (c *cutoffReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		c.cancel()
		time.Sleep(200 * time.Millisecond) // let the cancellation abort the request mid-body
		return 0, errors.New("simulated connection drop")
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.rs.Read(p)
	c.left -= int64(n)
	return n, err
}

func (c *cutoffReader) Seek(off int64, whence int) (int64, error) { return c.rs.Seek(off, whence) }

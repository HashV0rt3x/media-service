package tusstore

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tus/tusd/v2/pkg/filestore"
	tusd "github.com/tus/tusd/v2/pkg/handler"
	expslog "golang.org/x/exp/slog"
)

// TestBrokenPatchOffsetMismatch reproduces the large-upload 409 (ADR 0015). A PATCH is cut
// in the middle of its chunk: the browser has given up on it, but the proxies still deliver
// buffered bytes to the API and the request stays open. Then the client continues, in one of
// two ways seen in real browsers:
//
//   - "head": tus-js-client's retry asks HEAD for the offset and PATCHes from there;
//   - "resend": the browser itself re-sends the failed request (it was on a reused keep-alive
//     connection), i.e. the same chunk with the old Upload-Offset.
//
// The old composer (no locker) fails both: 409, or both requests append and the stored file
// no longer matches. Composer makes HEAD stop the stale PATCH, which saves what it received;
// ResumeStalePatch lets the re-sent copy continue from the stored offset. Either way the upload
// finishes byte-identical, no response is 409, and no byte is stored twice.
func TestBrokenPatchOffsetMismatch(t *testing.T) {
	oldComposer := func(dir string) *tusd.StoreComposer {
		c := tusd.NewStoreComposer()
		filestore.New(dir).UseIn(c)
		return c
	}
	noWrap := func(_ string, h http.Handler) http.Handler { return h }
	resume := func(dir string, h http.Handler) http.Handler {
		return ResumeStalePatch(dir, slog.New(slog.DiscardHandler), h)
	}
	tests := []struct {
		name     string
		composer func(dir string) *tusd.StoreComposer
		wrap     func(dir string, h http.Handler) http.Handler
		retry    string // head | resend
		wantOK   bool
	}{
		{"no locker, HEAD retry (old behaviour)", oldComposer, noWrap, "head", false},
		{"no locker, browser re-send (old behaviour)", oldComposer, noWrap, "resend", false},
		{"locker, HEAD retry", Composer, resume, "head", true},
		{"locker, browser re-send", Composer, resume, "resend", true},
		{"locker without ResumeStalePatch, browser re-send: plain tus 409", Composer, noWrap, "resend", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			h, err := tusd.NewHandler(tusd.Config{
				StoreComposer: tt.composer(dir), BasePath: "/files/",
				GracefulRequestCompletionTimeout: time.Second, AcquireLockTimeout: 5 * time.Second,
				Logger: expslog.New(expslog.NewTextHandler(io.Discard, nil)),
			})
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.StripPrefix("/files", tt.wrap(dir, h)))
			defer srv.Close()

			const size, chunk = 6 << 20, 4 << 20
			data := make([]byte, size)
			if _, err := rand.Read(data); err != nil {
				t.Fatal(err)
			}
			url := create(t, srv.URL+"/files/", size)

			// 1. The stale PATCH of the first chunk: 1 MiB arrives, then it stalls, still open.
			pr, pw := io.Pipe()
			staleDone := make(chan int, 1)
			go func() {
				req, _ := http.NewRequest(http.MethodPatch, url, pr)
				req.ContentLength = chunk
				setTus(req)
				req.Header.Set("Content-Type", "application/offset+octet-stream")
				req.Header.Set("Upload-Offset", "0")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					staleDone <- -1
					return
				}
				_ = resp.Body.Close()
				staleDone <- resp.StatusCode
			}()
			if _, err := pw.Write(data[:1<<20]); err != nil {
				t.Fatal(err)
			}
			waitOffset(t, dir, 1<<20)

			// 2. The client continues (HEAD, or the browser re-sends) while the stale request
			//    still delivers buffered bytes. Once the server has asked the stale request to
			//    stop, nobody reads them any more: give up on them after a moment.
			var codes []int
			off := int64(0)
			if tt.retry == "head" {
				off = head(t, url)
			}
			late := make(chan error, 1)
			go func() { _, err := pw.Write(data[1<<20 : 2<<20]); late <- err }()
			select {
			case err := <-late:
				if tt.retry == "resend" {
					if err != nil {
						t.Fatalf("late bytes: %v", err)
					}
					waitOffset(t, dir, 2<<20) // the late bytes are on disk before the re-send
				}
			case <-time.After(500 * time.Millisecond):
			}
			// the rest of this chunk from off, then the next chunk from the offset the server says
			code, next := patch(t, url, off, data[off:chunk])
			codes = append(codes, code)
			if code == http.StatusNoContent {
				code, _ = patch(t, url, next, data[next:])
				codes = append(codes, code)
			}
			_ = pw.Close()
			<-staleDone

			stored, err := os.ReadFile(filepath.Join(dir, strings.TrimPrefix(url, srv.URL+"/files/")))
			if err != nil {
				t.Fatal(err)
			}
			ok := !contains(codes, http.StatusConflict) && codes[len(codes)-1] == http.StatusNoContent && bytes.Equal(stored, data)
			if ok != tt.wantOK {
				t.Fatalf("PATCH statuses %v (continued from %d), stored %d of %d bytes, identical=%v; want success=%v",
					codes, off, len(stored), size, bytes.Equal(stored, data), tt.wantOK)
			}
			if tt.wantOK && tt.retry == "head" && off < 1<<20 {
				t.Fatalf("HEAD offset %d: bytes the server had received were lost", off)
			}
		})
	}
}

func contains(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func setTus(r *http.Request) { r.Header.Set("Tus-Resumable", "1.0.0") }

func create(t *testing.T, endpoint string, size int) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, endpoint, nil)
	setTus(req)
	req.Header.Set("Upload-Length", strconv.Itoa(size))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "http") {
		loc = strings.TrimSuffix(endpoint, "/files/") + loc
	}
	return loc
}

func head(t *testing.T, url string) int64 {
	t.Helper()
	req, _ := http.NewRequest(http.MethodHead, url, nil)
	setTus(req)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD: %d", resp.StatusCode)
	}
	off, err := strconv.ParseInt(resp.Header.Get("Upload-Offset"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return off
}

// patch sends body at off and returns the status and the server's new offset.
func patch(t *testing.T, url string, off int64, body []byte) (int, int64) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPatch, url, bytes.NewReader(body))
	setTus(req)
	req.Header.Set("Content-Type", "application/offset+octet-stream")
	req.Header.Set("Upload-Offset", fmt.Sprint(off))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	next, _ := strconv.ParseInt(resp.Header.Get("Upload-Offset"), 10, 64)
	return resp.StatusCode, next
}

// waitOffset waits until the stale PATCH has written n bytes to disk.
func waitOffset(t *testing.T, dir string, n int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			if filepath.Ext(e.Name()) != "" {
				continue
			}
			if fi, err := e.Info(); err == nil && fi.Size() >= n {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("stale PATCH did not write %d bytes", n)
}

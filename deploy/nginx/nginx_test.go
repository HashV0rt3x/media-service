// Package nginx holds tests of the nginx image built from this directory. They run the real image
// and request /hls/ links with curl: signatures, expiry, link modes and the Fetch Metadata origin
// lock of Phase 18 (ADR 0018), for every combination of the headers browsers send.
//
// They run only when TEST_NGINX_IMAGE is set (make test-nginx builds the image and sets it);
// TEST_NGINX_ENGINE picks docker (default) or podman.
package nginx

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"media-service/internal/auth"
)

const (
	videoID = "0b6f2b5e-3c1e-4b8e-9a51-7a8f0b2f6a10"
	otherID = "5d1c7e2a-8b4f-4c3d-9e6a-1f2b3c4d5e6f"
)

// files of the test video: path -> content. The extension decides the expected Content-Type.
var files = map[string]string{
	"master.m3u8":          "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\n720p/index.m3u8\n",
	"720p/seg_00001.m4s":   "segment-bytes",
	"poster.jpg":           "\xff\xd8\xffposter",
	"sprites/1/sprite.jpg": "\xff\xd8\xffsprite",
	"sprites/1/thumbs.vtt": "WEBVTT\n",
}

var contentTypes = map[string]string{
	".m3u8": "application/vnd.apple.mpegurl",
	".m4s":  "video/iso.segment",
	".jpg":  "image/jpeg",
	".vtt":  "text/vtt",
}

// The values browsers send ("" = header absent, like curl, native players and apps).
var (
	fetchSites = []string{"", "same-origin", "same-site", "cross-site", "none"}
	fetchDests = []string{"", "empty", "video", "audio", "track", "image", "document", "iframe", "script", "style"}
	modes      = []auth.LinkMode{auth.LinkOpen, auth.LinkLocked, auth.LinkApp}
)

// allowed is the origin-lock rule of ADR 0018, stated independently of the nginx map:
//   - open links (tenant lock off) are served to everyone;
//   - locked and app links are served to our player on its own origin: same-origin with dest
//     empty (hls.js), video/audio/track (native playback), image for posters and frames (.jpg);
//   - app links also to clients that send no Fetch Metadata at all.
func allowed(mode auth.LinkMode, site, dest, file string) bool {
	switch {
	case mode == auth.LinkOpen:
		return true
	case site == "same-origin" && (dest == "empty" || dest == "video" || dest == "audio" || dest == "track"):
		return true
	case site == "same-origin" && dest == "image" && strings.HasSuffix(file, ".jpg"):
		return true
	case mode == auth.LinkApp && site == "" && dest == "":
		return true
	}
	return false
}

func TestNginxHLS(t *testing.T) {
	n := startNginx(t)
	links := auth.NewSecureLinker(n.secret)
	exp := time.Now().Add(time.Hour)
	url := func(mode auth.LinkMode, file string) string {
		return n.base + links.PrefixFor(videoID, exp, mode) + "/" + file
	}

	t.Run("matrix", func(t *testing.T) {
		for _, mode := range modes {
			for file := range files {
				for _, site := range fetchSites {
					for _, dest := range fetchDests {
						name := fmt.Sprintf("mode=%s/file=%s/site=%s/dest=%s", or(string(mode), "open"), file, or(site, "-"), or(dest, "-"))
						t.Run(name, func(t *testing.T) {
							t.Parallel()
							r := curl(t, url(mode, file), fetchHeaders(site, dest)...)
							want := http.StatusForbidden
							if allowed(mode, site, dest, file) {
								want = http.StatusOK
							}
							r.expect(t, want, mode)
							if want == http.StatusOK && r.body != files[file] {
								t.Fatalf("body %q, want %q\n%s", r.body, files[file], r.cmd)
							}
						})
					}
				}
			}
		}
	})

	// The cases of the Phase 18 spec, by name (the matrix covers them too).
	t.Run("named", func(t *testing.T) {
		cases := []struct {
			name       string
			mode       auth.LinkMode
			site, dest string
			want       int
		}{
			{"lock off: link opened in a tab", auth.LinkOpen, "none", "document", 200},
			{"lock off: other site's hls.js", auth.LinkOpen, "cross-site", "empty", 200},
			{"lock off: curl", auth.LinkOpen, "", "", 200},
			{"lock on: our player (hls.js)", auth.LinkLocked, "same-origin", "empty", 200},
			{"lock on: our player (native video)", auth.LinkLocked, "same-origin", "video", 200},
			{"lock on: link opened in a tab", auth.LinkLocked, "none", "document", 403},
			{"lock on: link clicked on our page", auth.LinkLocked, "same-origin", "document", 403},
			{"lock on: other site's hls.js", auth.LinkLocked, "cross-site", "empty", 403},
			{"lock on: same-site page", auth.LinkLocked, "same-site", "empty", 403},
			{"lock on: in a frame", auth.LinkLocked, "same-origin", "iframe", 403},
			{"lock on: curl with a web link", auth.LinkLocked, "", "", 403},
			{"lock on: app link in a native app", auth.LinkApp, "", "", 200},
			{"lock on: app link opened in a tab", auth.LinkApp, "none", "document", 403},
			{"lock on: app link on another site", auth.LinkApp, "cross-site", "empty", 403},
			{"lock on: partial headers (site only)", auth.LinkApp, "same-origin", "", 403},
			{"lock on: partial headers (dest only)", auth.LinkApp, "", "empty", 403},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				curl(t, url(c.mode, "master.m3u8"), fetchHeaders(c.site, c.dest)...).expect(t, c.want, c.mode)
			})
		}
		// Posters and frames: image dest only for .jpg.
		curl(t, url(auth.LinkLocked, "poster.jpg"), fetchHeaders("same-origin", "image")...).expect(t, 200, auth.LinkLocked)
		curl(t, url(auth.LinkLocked, "master.m3u8"), fetchHeaders("same-origin", "image")...).expect(t, 403, auth.LinkLocked)
	})

	t.Run("signature", func(t *testing.T) {
		player := fetchHeaders("same-origin", "empty") // passes the lock: only the signature decides
		e := exp.Unix()
		tok := func(mode auth.LinkMode, vid string, exp time.Time) string { return links.TokenFor(vid, exp, mode) }
		cases := []struct {
			name string
			path string // after the base URL
			mode auth.LinkMode
			want int
		}{
			{"locked token as an open link", fmt.Sprintf("/hls/%s/%d/%s/master.m3u8", tok(auth.LinkLocked, videoID, exp), e, videoID), auth.LinkOpen, 403},
			{"app token as an open link", fmt.Sprintf("/hls/%s/%d/%s/master.m3u8", tok(auth.LinkApp, videoID, exp), e, videoID), auth.LinkOpen, 403},
			{"open token with a mode added", fmt.Sprintf("/hls/%s/%d/l/%s/master.m3u8", tok(auth.LinkOpen, videoID, exp), e, videoID), auth.LinkLocked, 403},
			{"locked token as an app link", fmt.Sprintf("/hls/%s/%d/a/%s/master.m3u8", tok(auth.LinkLocked, videoID, exp), e, videoID), auth.LinkApp, 403},
			{"app token as a locked link", fmt.Sprintf("/hls/%s/%d/l/%s/master.m3u8", tok(auth.LinkApp, videoID, exp), e, videoID), auth.LinkLocked, 403},
			{"token of another video", fmt.Sprintf("/hls/%s/%d/l/%s/master.m3u8", tok(auth.LinkLocked, otherID, exp), e, videoID), auth.LinkLocked, 403},
			{"expiry changed", fmt.Sprintf("/hls/%s/%d/l/%s/master.m3u8", tok(auth.LinkLocked, videoID, exp), e+60, videoID), auth.LinkLocked, 403},
			{"bad token", fmt.Sprintf("/hls/%s/%d/l/%s/master.m3u8", strings.Repeat("A", 22), e, videoID), auth.LinkLocked, 403},
			{"unknown mode", fmt.Sprintf("/hls/%s/%d/x/%s/master.m3u8", tok(auth.LinkLocked, videoID, exp), e, videoID), "", 404},
			{"upper-case mode", fmt.Sprintf("/hls/%s/%d/L/%s/master.m3u8", tok(auth.LinkLocked, videoID, exp), e, videoID), "", 404},
			{"valid link, missing file", links.PrefixFor(videoID, exp, auth.LinkLocked) + "/1080p/index.m3u8", auth.LinkLocked, 404},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				r := curl(t, n.base+c.path, player...)
				if c.want == 404 && c.mode == "" { // no /hls/ location matched: only the status
					if r.status != 404 {
						t.Fatalf("status %d, want 404\n%s", r.status, r.cmd)
					}
					return
				}
				r.expect(t, c.want, c.mode)
			})
		}
		past := time.Now().Add(-time.Minute)
		for _, mode := range modes {
			t.Run("expired "+or(string(mode), "open"), func(t *testing.T) {
				curl(t, n.base+links.PrefixFor(videoID, past, mode)+"/master.m3u8", player...).expect(t, 403, mode)
			})
		}
	})

	t.Run("logs", func(t *testing.T) {
		// One refused request with a known user agent, and a page URL with a token in its query
		// string (the API is not running here: 502), then read the container's logs.
		curl(t, url(auth.LinkLocked, "master.m3u8"), "-A", "AppleCoreMedia/1.0 (test)").expect(t, 403, auth.LinkLocked)
		if r := curl(t, n.base+"/embed/"+videoID+"?token=query-token-must-not-be-logged"); r.status != http.StatusBadGateway {
			t.Fatalf("embed without an API: %d\n%s", r.status, r.cmd)
		}
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(n.engine, "logs", n.id)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("logs: %v", err)
		}
		// Error log (stderr): no link, so no token; refusals and missing files are not errors.
		// (An unreachable API is: nginx prints that request line, query string included.)
		for line := range strings.SplitSeq(stderr.String(), "\n") {
			if strings.Contains(line, n.secret) || strings.Contains(line, "/hls/") {
				t.Fatalf("secret or link in the error log: %s", line)
			}
		}
		var hls, refused, served, malformed int
		for line := range strings.SplitSeq(stdout.String(), "\n") {
			if strings.Contains(line, n.secret) {
				t.Fatal("the secret is in the log")
			}
			if strings.Contains(line, "/hls/") || strings.Contains(line, "query-token") { // any format
				t.Fatalf("a token is in the access log: %s", line)
			}
			var e struct {
				Kind, Mode, Link, UA string
				FetchSite            string `json:"fetch_site"`
				Status               int
				VideoID              string `json:"video_id"`
				File                 string
			}
			if json.Unmarshal([]byte(line), &e) != nil || e.Kind != "hls" {
				continue
			}
			hls++
			switch {
			case e.Link == "malformed" && e.Status == 404:
				malformed++
			case e.Status == 403 && e.Link == "ok" && e.Mode == "l" && e.FetchSite == "" && e.UA == "AppleCoreMedia/1.0 (test)":
				refused++
			case e.Status == 200 && e.UA != "":
				t.Fatalf("user agent logged for a served request: %s", line)
			case e.Status == 200 && e.VideoID == videoID && e.File != "":
				served++
			}
		}
		if hls < 500 || refused != 1 || served == 0 || malformed == 0 {
			t.Fatalf("hls lines %d, refused with user agent %d (want 1), served %d, malformed %d", hls, refused, served, malformed)
		}
	})
}

// TestNginxSecretCheck: the image refuses to start with a weak or unsafe SECURE_LINK_SECRET.
func TestNginxSecretCheck(t *testing.T) {
	image, engine := imageEngine(t)
	cases := []struct {
		name, secret, wantErr string
	}{
		{"48 hex characters (24 bytes)", strings.Repeat("ab", 24), "too short"},
		{"42 base64 characters", strings.Repeat("Ab+/", 10) + "Ab", "too short"},
		{"quote", strings.Repeat("a", 64) + `"`, "must not contain"},
		{"dollar", "$" + strings.Repeat("a", 64), "must not contain"},
		{"64 hex characters", strings.Repeat("ab", 32), ""},
		{"44 base64 characters", strings.Repeat("Ab+/", 10) + "Abc=", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			out, err := exec.CommandContext(ctx, engine, "run", "--rm", "-e", "SECURE_LINK_SECRET="+c.secret, image, "nginx", "-t").CombinedOutput()
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("nginx -t: %v\n%s", err, out)
				}
				return
			}
			if err == nil || !strings.Contains(string(out), c.wantErr) {
				t.Fatalf("want a failure with %q, got %v\n%s", c.wantErr, err, out)
			}
		})
	}
}

type nginx struct {
	engine, id, base, secret string
}

func imageEngine(t *testing.T) (image, engine string) {
	t.Helper()
	image = os.Getenv("TEST_NGINX_IMAGE")
	if image == "" {
		t.Skip("TEST_NGINX_IMAGE is not set (make test-nginx)")
	}
	return image, or(os.Getenv("TEST_NGINX_ENGINE"), "docker")
}

// startNginx runs the image with a temporary media directory holding the test video, the secret
// given as a file with a trailing newline (like a Swarm secret made with openssl rand | docker
// secret create), and a random local port.
func startNginx(t *testing.T) *nginx {
	t.Helper()
	image, engine := imageEngine(t)
	if _, err := exec.LookPath("curl"); err != nil {
		t.Fatal("curl is required")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	n := &nginx{engine: engine, secret: hex.EncodeToString(b)}

	dir := t.TempDir()
	media := filepath.Join(dir, "media")
	for name, body := range files {
		p := filepath.Join(media, "videos", videoID, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	secretFile := filepath.Join(dir, "link_secret")
	if err := os.WriteFile(secretFile, []byte(n.secret+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The nginx workers run as another user: everything must be world-readable.
	if err := filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.IsDir() {
			err = os.Chmod(p, 0o755)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(engine, "run", "-d", "-p", "127.0.0.1::80",
		"-e", "SECURE_LINK_SECRET_FILE=/run/secrets/link_secret",
		"-v", secretFile+":/run/secrets/link_secret:ro,z",
		"-v", media+":/data/media:ro,z", image).Output()
	if err != nil {
		t.Fatalf("%s run: %v\n%s", engine, err, stderr(err))
	}
	n.id = strings.TrimSpace(string(out))
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command(engine, "logs", "--tail", "40", n.id).CombinedOutput()
			t.Logf("nginx log (last lines):\n%s", logs)
		}
		_ = exec.Command(engine, "rm", "-f", n.id).Run()
	})
	out, err = exec.Command(engine, "port", n.id, "80/tcp").Output()
	if err != nil {
		t.Fatalf("%s port: %v\n%s", engine, err, stderr(err))
	}
	lines := strings.Fields(strings.TrimSpace(string(out)))
	if len(lines) == 0 {
		t.Fatalf("no published port: %q", out)
	}
	n.base = "http://" + lines[0]

	// Ready when /hls/ answers (anything malformed under /hls/ is a 404 from nginx itself).
	deadline := time.Now().Add(30 * time.Second)
	for {
		r, err := tryCurl(n.base + "/hls/ready")
		if err == nil && r.status == 404 {
			return n
		}
		if time.Now().After(deadline) {
			logs, _ := exec.Command(engine, "logs", n.id).CombinedOutput()
			t.Fatalf("nginx did not start: %v\n%s", err, logs)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

type response struct {
	url    string
	status int
	header http.Header
	body   string
	cmd    string // the curl command, to repeat a failure by hand
}

// expect checks the status and the headers every /hls/ response must have, on 200 and errors.
func (r response) expect(t *testing.T, status int, mode auth.LinkMode) {
	t.Helper()
	if r.status != status {
		t.Fatalf("status %d, want %d\n%s", r.status, status, r.cmd)
	}
	h := r.header
	if h.Get("Access-Control-Allow-Origin") != "*" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("CORS/nosniff/referrer headers missing on %d: %v\n%s", status, h, r.cmd)
	}
	wantVary := ""
	if mode != auth.LinkOpen {
		wantVary = "Sec-Fetch-Site, Sec-Fetch-Dest"
	}
	if got := strings.Join(h.Values("Vary"), ", "); got != wantVary {
		t.Fatalf("Vary %q, want %q\n%s", got, wantVary, r.cmd)
	}
	cc := h.Get("Cache-Control")
	if status != http.StatusOK {
		if cc != "" {
			t.Fatalf("Cache-Control %q on %d\n%s", cc, status, r.cmd)
		}
		return
	}
	ext := path.Ext(r.url)
	if got := h.Get("Content-Type"); got != contentTypes[ext] {
		t.Fatalf("Content-Type %q, want %q\n%s", got, contentTypes[ext], r.cmd)
	}
	wantCC := "private, max-age=31536000, immutable"
	if ext == ".m3u8" {
		wantCC = "private, max-age=10"
	}
	if cc != wantCC {
		t.Fatalf("Cache-Control %q, want %q\n%s", cc, wantCC, r.cmd)
	}
}

func fetchHeaders(site, dest string) []string {
	var args []string
	if site != "" {
		args = append(args, "-H", "Sec-Fetch-Site: "+site)
	}
	if dest != "" {
		args = append(args, "-H", "Sec-Fetch-Dest: "+dest)
	}
	return args
}

// curlSlots bounds concurrent curl processes.
var curlSlots = make(chan struct{}, 16)

func curl(t *testing.T, url string, args ...string) response {
	t.Helper()
	r, err := tryCurl(url, args...)
	if err != nil {
		t.Fatalf("%v\n%s", err, r.cmd)
	}
	return r
}

func tryCurl(url string, args ...string) (response, error) {
	curlSlots <- struct{}{}
	defer func() { <-curlSlots }()
	argv := append([]string{"-sS", "-i", "--max-time", "10"}, args...)
	argv = append(argv, url)
	r := response{url: url, cmd: "curl " + quote(argv)}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "curl", argv...).Output()
	if err != nil {
		return r, fmt.Errorf("curl: %w %s", err, stderr(err))
	}
	resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(out)), nil)
	if err != nil {
		return r, fmt.Errorf("parse curl output: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return r, fmt.Errorf("read body: %w", err)
	}
	r.status, r.header, r.body = resp.StatusCode, resp.Header, string(body)
	return r, nil
}

func quote(argv []string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}

func stderr(err error) string {
	if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
		return string(ee.Stderr)
	}
	return ""
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/playlink"
	"media-service/internal/playlink/playlinktest"
	"media-service/internal/video"
)

// readyVideo drives a video through the lifecycle to ready.
func (e *env) readyVideo(t *testing.T, tenantID string) string {
	t.Helper()
	ctx := context.Background()
	svc := video.NewService(e.pool, nil, nil, 1<<40)
	v, err := svc.Create(ctx, tenantID, "Lesson 1", nil)
	if err != nil {
		t.Fatal(err)
	}
	steps := []func() error{
		func() error { _, err := svc.BeginUpload(ctx, tenantID, v.ID, 10); return err },
		func() error { _, err := svc.CompleteUpload(ctx, v.ID, 10); return err },
		func() error { _, err := svc.StartProcessing(ctx, v.ID); return err },
		func() error { return svc.SetPoster(ctx, v.ID) },
		func() error { _, err := svc.Publish(ctx, v.ID, true); return err },
	}
	for _, s := range steps {
		if err := s(); err != nil {
			t.Fatal(err)
		}
	}
	return v.ID
}

var (
	dataSrcRe     = regexp.MustCompile(`data-src="([^"]*)/master\.m3u8"`)
	dataExpiresRe = regexp.MustCompile(`data-expires-in="(\d+)"`)
)

// pageLink is the HLS link of a player page: its data-src prefix and data-expires-in.
func pageLink(t *testing.T, page string) playlink.Link {
	t.Helper()
	src, exp := dataSrcRe.FindStringSubmatch(page), dataExpiresRe.FindStringSubmatch(page)
	if src == nil || exp == nil {
		t.Fatalf("player page without data-src or data-expires-in")
	}
	n, _ := strconv.Atoi(exp[1])
	return playlink.Link{Prefix: src[1], ExpiresIn: n}
}

func get(t *testing.T, rawURL string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestPlaybackTokenAndEmbed(t *testing.T) {
	e := newEnv(t)
	tn, key := e.tenantWithKey(t, 1<<30)
	_, otherKey := e.tenantWithKey(t, 1<<30)
	id := e.readyVideo(t, tn.ID)
	pending, _ := video.NewService(e.pool, nil, nil, 1<<40).Create(context.Background(), tn.ID, "pending", nil)

	tokenPath := "/v1/videos/" + id + "/playback-token"
	tests := []struct {
		name string
		key  string
		path string
		body any
		want int
	}{
		{"no auth", "", tokenPath, nil, 401},
		{"other tenant", otherKey, tokenPath, nil, 404},
		{"not ready", key, "/v1/videos/" + pending.ID + "/playback-token", nil, 409},
		{"bad viewer", key, tokenPath, map[string]any{"viewer_id": "<script>"}, 400},
		{"ttl too long", key, tokenPath, map[string]any{"ttl_seconds": 999999}, 400},
		{"ttl too short", key, tokenPath, map[string]any{"ttl_seconds": 5}, 400},
		{"ok", key, tokenPath, map[string]any{"viewer_id": "student 42", "ttl_seconds": 3600}, 201},
	}
	var tok struct {
		EmbedURL  string    `json:"embed_url"`
		HLSURL    string    `json:"hls_url"`
		PosterURL string    `json:"poster_url"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := e.call(t, http.MethodPost, tt.path, tt.key, tt.body)
			if resp.StatusCode != tt.want {
				t.Fatalf("status %d want %d: %s", resp.StatusCode, tt.want, body)
			}
			if tt.want == 201 {
				_ = json.Unmarshal(body, &tok)
			}
		})
	}
	exp := tok.ExpiresAt
	if time.Until(exp) < 59*time.Minute || time.Until(exp) > 61*time.Minute {
		t.Fatalf("expires_at %v", exp)
	}
	wantPrefix := e.srv.URL + auth.NewSecureLinker(strings.Repeat("s", 32)).Prefix(id, exp)
	if tok.HLSURL != wantPrefix+"/master.m3u8" || tok.PosterURL != wantPrefix+"/poster.jpg" {
		t.Fatalf("hls %s poster %s, want prefix %s", tok.HLSURL, tok.PosterURL, wantPrefix)
	}

	// Valid embed page.
	resp, page := get(t, tok.EmbedURL)
	csp := resp.Header.Get("Content-Security-Policy")
	if resp.StatusCode != 200 || !strings.Contains(csp, "frame-ancestors myrobo.uz") || !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("embed: %d csp=%q", resp.StatusCode, csp)
	}
	for _, want := range []string{`data-viewer="student 42"`, `data-src="/hls/`, `/master.m3u8"`, `src="/embed/assets/hls.min.js?v=`} {
		if !strings.Contains(page, want) {
			t.Fatalf("page lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "<script>") && strings.Contains(page, "</script>\n<script>") {
		t.Fatal("inline script found")
	}

	u, _ := url.Parse(tok.EmbedURL)
	good := u.Query().Get("token")
	expired, _, _ := auth.NewSigner(strings.Repeat("t", 32)).WithClock(func() time.Time { return time.Now().Add(-2 * time.Hour) }).
		Sign(auth.KindEmbed, auth.Claims{VideoID: id, TenantID: tn.ID}, time.Hour)
	otherVideo, _, _ := auth.NewSigner(strings.Repeat("t", 32)).Sign(auth.KindEmbed, auth.Claims{VideoID: pending.ID, TenantID: tn.ID}, time.Hour)
	uploadKind, _, _ := auth.NewSigner(strings.Repeat("t", 32)).Sign(auth.KindUpload, auth.Claims{VideoID: id, TenantID: tn.ID}, time.Hour)
	wrongTenant, _, _ := auth.NewSigner(strings.Repeat("t", 32)).Sign(auth.KindEmbed, auth.Claims{VideoID: id, TenantID: "00000000-0000-0000-0000-000000000000"}, time.Hour)
	bad := []struct {
		name  string
		token string
		want  int
	}{
		{"tampered", good[:len(good)-3] + "AAA", 403},
		{"expired", expired, 403},
		{"token for another video", otherVideo, 403},
		{"upload token", uploadKind, 403},
		{"missing", "", 403},
		{"wrong tenant", wrongTenant, 404},
	}
	for _, b := range bad {
		t.Run("embed "+b.name, func(t *testing.T) {
			resp, _ := get(t, e.srv.URL+"/embed/"+id+"?token="+url.QueryEscape(b.token))
			if resp.StatusCode != b.want || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
				t.Fatalf("status %d csp %q", resp.StatusCode, resp.Header.Get("Content-Security-Policy"))
			}
		})
	}

	// Static assets.
	resp, js := get(t, e.srv.URL+"/embed/assets/player.js?v=x")
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "javascript") || !strings.Contains(js, "watermark") {
		t.Fatalf("player.js %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if resp, _ := get(t, e.srv.URL+"/embed/assets/embed.html"); resp.StatusCode != 404 {
		t.Fatalf("template must not be served: %d", resp.StatusCode)
	}

	// Tenant without domains: frame-ancestors 'none'.
	if _, err := e.q.UpdateTenantDomains(context.Background(), db.UpdateTenantDomainsParams{ID: tn.ID, AllowedDomains: []string{}}); err != nil {
		t.Fatal(err)
	}
	resp, _ = get(t, tok.EmbedURL)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("no domains: %d %q", resp.StatusCode, resp.Header.Get("Content-Security-Policy"))
	}

	// Deleted video: embed no longer works.
	if r, _ := e.call(t, http.MethodDelete, "/v1/videos/"+id, key, nil); r.StatusCode != 204 {
		t.Fatal("delete failed")
	}
	if resp, _ := get(t, tok.EmbedURL); resp.StatusCode != 404 {
		t.Fatalf("deleted video embed: %d", resp.StatusCode)
	}
}

// TestPlaybackLinkModes (Phase 18, ADR 0018): hls_url follows the tenant's HLS origin lock and the
// request's kind; the embed page's links follow the lock and are never app links.
func TestPlaybackLinkModes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tn, key := e.tenantWithKey(t, 1<<30)
	id := e.readyVideo(t, tn.ID)
	links := auth.NewSecureLinker(strings.Repeat("s", 32))
	path := "/v1/videos/" + id + "/playback-token"

	for _, bad := range []string{"APP", "native", "a", "locked"} {
		if r, body := e.call(t, http.MethodPost, path, key, map[string]any{"kind": bad}); r.StatusCode != http.StatusBadRequest {
			t.Errorf("kind %q: %d %s", bad, r.StatusCode, body)
		}
	}
	for _, lock := range []bool{false, true} {
		if _, err := e.q.SetTenantHLSOriginLock(ctx, db.SetTenantHLSOriginLockParams{ID: tn.ID, HlsOriginLock: lock}); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"", "web", "app"} {
			body := map[string]any{"viewer_id": "s1"}
			if kind != "" {
				body["kind"] = kind
			}
			r, raw := e.call(t, http.MethodPost, path, key, body)
			var tok struct {
				Kind      string    `json:"kind"`
				EmbedURL  string    `json:"embed_url"`
				HLSURL    string    `json:"hls_url"`
				PosterURL string    `json:"poster_url"`
				ExpiresAt time.Time `json:"expires_at"`
			}
			if r.StatusCode != http.StatusCreated || json.Unmarshal(raw, &tok) != nil {
				t.Fatalf("lock %v kind %q: %d %s", lock, kind, r.StatusCode, raw)
			}
			wantKind, mode := "web", auth.PageLinkMode(lock)
			if kind == "app" {
				wantKind, mode = "app", auth.AppLinkMode(lock)
			}
			prefix := e.srv.URL + links.PrefixFor(id, tok.ExpiresAt, mode)
			if tok.Kind != wantKind || tok.HLSURL != prefix+"/master.m3u8" || tok.PosterURL != prefix+"/poster.jpg" {
				t.Errorf("lock %v kind %q: kind %q hls %s poster %s, want prefix %s", lock, kind, tok.Kind, tok.HLSURL, tok.PosterURL, prefix)
			}
			// The embed page of the same token runs our player: short-lived page links, never app
			// links, renewed at the refresh endpoint.
			_, page := get(t, tok.EmbedURL)
			playlinktest.Check(t, links, pageLink(t, page), id, lock, time.Now(), 10*time.Minute)
			for _, want := range []string{`data-refresh="/embed/` + id + `/refresh"`, `data-event="/embed/` + id + `/event"`} {
				if !strings.Contains(page, want) {
					t.Errorf("lock %v kind %q: embed page lacks %s", lock, kind, want)
				}
			}
		}
	}
}

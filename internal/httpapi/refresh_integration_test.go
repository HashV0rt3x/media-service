package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/httpapi"
	"media-service/internal/playlink"
	"media-service/internal/playlink/playlinktest"
	"media-service/internal/video"
)

// syncBuffer is a log sink the server's goroutines may write while a test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func postJSON(t *testing.T, rawURL string, body any, hdr map[string]string) (*http.Response, []byte) {
	t.Helper()
	b, ok := body.([]byte)
	if !ok {
		b, _ = json.Marshal(body)
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, rawURL, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return resp, out
}

// testSigner and testLinks match newEnv's secrets.
var (
	testSigner = auth.NewSigner(strings.Repeat("t", 32))
	testLinks  = auth.NewSecureLinker(strings.Repeat("s", 32))
)

func signEmbed(t *testing.T, s *auth.Signer, videoID, tenantID string, ttl time.Duration) string {
	t.Helper()
	tok, _, err := s.Sign(auth.KindEmbed, auth.Claims{VideoID: videoID, TenantID: tenantID, ViewerID: "s1"}, ttl)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// nativeSafari: native HLS playback sends no Fetch Metadata headers.
var nativeSafari = map[string]string{"User-Agent": playlinktest.AppleCoreMedia, "X-Playback-Session-Id": "5F2C"}

// TestEmbedRefresh (Phase 18, ADR 0018): the embed page renews its HLS link with its embed token.
// The link follows the tenant's origin lock and never outlives the token; it is never an app link,
// whatever the client looks like — app links are issued only to API keys.
func TestEmbedRefresh(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tn, _ := e.tenantWithKey(t, 1<<30)
	other, _ := e.tenantWithKey(t, 1<<30)
	id := e.readyVideo(t, tn.ID)
	sibling := e.readyVideo(t, tn.ID)
	foreign := e.readyVideo(t, other.ID)
	tok := signEmbed(t, testSigner, id, tn.ID, time.Hour)
	refresh := func(vid string, body any, hdr map[string]string) (*http.Response, []byte) {
		return postJSON(t, e.srv.URL+"/embed/"+vid+"/refresh", body, hdr)
	}

	for _, lock := range []bool{false, true} {
		if _, err := e.q.SetTenantHLSOriginLock(ctx, db.SetTenantHLSOriginLockParams{ID: tn.ID, HlsOriginLock: lock}); err != nil {
			t.Fatal(err)
		}
		for name, hdr := range map[string]map[string]string{"browser": nil, "native": nativeSafari,
			"cross-site": {"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}} {
			r, b := refresh(id, map[string]string{"token": tok}, hdr)
			if r.StatusCode != http.StatusOK || r.Header.Get("Cache-Control") != "no-store" {
				t.Fatalf("lock %v %s: %d %q %s", lock, name, r.StatusCode, r.Header.Get("Cache-Control"), b)
			}
			playlinktest.Check(t, testLinks, playlinktest.Decode(t, b), id, lock, time.Now(), 10*time.Minute)
			if strings.Contains(string(b), tok) || strings.Contains(string(b), `"page"`) {
				t.Errorf("lock %v %s: the answer carries a credential: %s", lock, name, b)
			}
		}
		// Asking for an app link is not part of the request.
		if r, b := refresh(id, map[string]string{"token": tok, "kind": "app"}, nativeSafari); r.StatusCode != http.StatusBadRequest {
			t.Errorf("lock %v: kind app: %d %s", lock, r.StatusCode, b)
		}
	}

	// A token that expires sooner caps the link.
	short := signEmbed(t, testSigner, id, tn.ID, 2*time.Minute)
	r, b := refresh(id, map[string]string{"token": short}, nil)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("short token: %d %s", r.StatusCode, b)
	}
	playlinktest.Check(t, testLinks, playlinktest.Decode(t, b), id, true, time.Now(), 2*time.Minute)

	upload, _, _ := testSigner.Sign(auth.KindUpload, auth.Claims{VideoID: id, TenantID: tn.ID}, time.Hour)
	expired := signEmbed(t, testSigner.WithClock(func() time.Time { return time.Now().Add(-2 * time.Hour) }), id, tn.ID, time.Hour)
	other1 := auth.NewSigner(strings.Repeat("x", 32))
	pending, err := video.NewService(e.pool, nil, nil, 1<<40).Create(ctx, tn.ID, "pending", nil)
	if err != nil {
		t.Fatal(err)
	}
	deleted := e.readyVideo(t, tn.ID)
	if _, err := e.pool.Exec(ctx, `UPDATE videos SET deleted_at = now() WHERE id = $1`, deleted); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		vid  string
		body any
		want int
	}{
		{"token of another video", sibling, map[string]string{"token": tok}, http.StatusForbidden},
		{"upload token", id, map[string]string{"token": upload}, http.StatusForbidden},
		{"expired token", id, map[string]string{"token": expired}, http.StatusForbidden},
		{"other key", id, map[string]string{"token": signEmbed(t, other1, id, tn.ID, time.Hour)}, http.StatusForbidden},
		{"page credential", id, map[string]string{"page": tok}, http.StatusForbidden},
		{"no token", id, map[string]string{}, http.StatusForbidden},
		{"empty body", id, []byte(""), http.StatusBadRequest},
		{"bad json", id, []byte("{"), http.StatusBadRequest},
		{"video of another tenant", foreign, map[string]string{"token": signEmbed(t, testSigner, foreign, tn.ID, time.Hour)}, http.StatusNotFound},
		{"not ready", pending.ID, map[string]string{"token": signEmbed(t, testSigner, pending.ID, tn.ID, time.Hour)}, http.StatusConflict},
		{"deleted", deleted, map[string]string{"token": signEmbed(t, testSigner, deleted, tn.ID, time.Hour)}, http.StatusNotFound},
		{"bad id", "not-a-video", map[string]string{"token": tok}, http.StatusNotFound},
	} {
		if r, b := refresh(c.vid, c.body, nil); r.StatusCode != c.want || strings.Contains(string(b), "/hls/") {
			t.Errorf("%s: %d %s, want %d", c.name, r.StatusCode, b, c.want)
		}
	}
}

// TestEmbedPageLink: the embed page's link never outlives its token, and the page's refresh
// round trip works with what the page carries.
func TestEmbedPageLink(t *testing.T) {
	e := newEnv(t)
	tn, _ := e.tenantWithKey(t, 1<<30)
	id := e.readyVideo(t, tn.ID)
	short := signEmbed(t, testSigner, id, tn.ID, 2*time.Minute)
	r, page := get(t, e.srv.URL+"/embed/"+id+"?token="+short)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("embed page: %d", r.StatusCode)
	}
	playlinktest.Check(t, testLinks, pageLink(t, page), id, false, time.Now(), 2*time.Minute)
	if !strings.Contains(page, `data-token="`+short+`"`) || strings.Contains(page, "data-page=") {
		t.Error("embed page credentials")
	}
	r2, b := postJSON(t, e.srv.URL+"/embed/"+id+"/refresh", map[string]string{"token": short}, nil)
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("refresh: %d %s", r2.StatusCode, b)
	}
	playlinktest.Check(t, testLinks, playlinktest.Decode(t, b), id, false, time.Now(), 2*time.Minute)
}

// TestRefreshRateLimits: refreshes are limited per client IP and per video.
func TestRefreshRateLimits(t *testing.T) {
	for _, c := range []struct {
		name      string
		cfg       playlink.Config
		sameVideo bool
	}{
		{"per ip", playlink.Config{IPRPS: 0.001, IPBurst: 3, VideoRPS: 1000, VideoBurst: 1000}, false},
		{"per video", playlink.Config{IPRPS: 1000, IPBurst: 1000, VideoRPS: 0.001, VideoBurst: 3}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, func(d *httpapi.Deps) {
				c.cfg.Links = d.Links
				d.PageLinks = playlink.New(c.cfg)
			})
			tn, _ := e.tenantWithKey(t, 1<<30)
			ids := []string{e.readyVideo(t, tn.ID), e.readyVideo(t, tn.ID), e.readyVideo(t, tn.ID), e.readyVideo(t, tn.ID)}
			call := func(i int) (*http.Response, []byte) {
				vid := ids[i]
				if c.sameVideo {
					vid = ids[0]
				}
				return postJSON(t, e.srv.URL+"/embed/"+vid+"/refresh", map[string]string{"token": signEmbed(t, testSigner, vid, tn.ID, time.Hour)}, nil)
			}
			for i := range 3 {
				if r, b := call(i); r.StatusCode != http.StatusOK {
					t.Fatalf("request %d: %d %s", i, r.StatusCode, b)
				}
			}
			r, b := call(3)
			if wait, _ := strconv.Atoi(r.Header.Get("Retry-After")); r.StatusCode != http.StatusTooManyRequests || wait < 1 ||
				!strings.Contains(string(b), "rate_limited") {
				t.Fatalf("4th request: %d Retry-After %q %s", r.StatusCode, r.Header.Get("Retry-After"), b)
			}
			if c.sameVideo { // another video is not affected
				r, b := postJSON(t, e.srv.URL+"/embed/"+ids[1]+"/refresh", map[string]string{"token": signEmbed(t, testSigner, ids[1], tn.ID, time.Hour)}, nil)
				if r.StatusCode != http.StatusOK {
					t.Errorf("another video: %d %s", r.StatusCode, b)
				}
			}
		})
	}
}

// TestEmbedEvent: a player's failure report is one log line without credentials, authenticated by
// the embed token, which may have expired up to an hour ago.
func TestEmbedEvent(t *testing.T) {
	logs := &syncBuffer{}
	e := newEnv(t, func(d *httpapi.Deps) { d.Log = slog.New(slog.NewJSONHandler(logs, nil)) })
	ctx := context.Background()
	tn, _ := e.tenantWithKey(t, 1<<30)
	id := e.readyVideo(t, tn.ID)
	sibling := e.readyVideo(t, tn.ID)
	if _, err := e.q.SetTenantHLSOriginLock(ctx, db.SetTenantHLSOriginLockParams{ID: tn.ID, HlsOriginLock: true}); err != nil {
		t.Fatal(err)
	}
	tok := signEmbed(t, testSigner, id, tn.ID, time.Hour)
	recent := signEmbed(t, testSigner.WithClock(func() time.Time { return time.Now().Add(-90 * time.Minute) }), id, tn.ID, time.Hour)
	stale := signEmbed(t, testSigner.WithClock(func() time.Time { return time.Now().Add(-3 * time.Hour) }), id, tn.ID, time.Hour)
	event := func(vid string, body map[string]string) (*http.Response, []byte) {
		return postJSON(t, e.srv.URL+"/embed/"+vid+"/event", body, nativeSafari)
	}
	ev := func(tok, event, engine, detail string) map[string]string {
		return map[string]string{"token": tok, "event": event, "engine": engine, "detail": detail}
	}

	if r, b := event(id, ev(tok, "playback_refused", "native", "media 403 after refresh")); r.StatusCode != http.StatusNoContent {
		t.Fatalf("event: %d %s", r.StatusCode, b)
	}
	if r, b := event(id, ev(recent, "refresh_failed", "hls.js", "")); r.StatusCode != http.StatusNoContent {
		t.Fatalf("token expired 30 min ago: %d %s", r.StatusCode, b)
	}
	for _, c := range []struct {
		name string
		vid  string
		body map[string]string
		want int
	}{
		{"unknown event", id, ev(tok, "play", "native", ""), http.StatusBadRequest},
		{"unknown engine", id, ev(tok, "refresh_failed", "flash", ""), http.StatusBadRequest},
		{"markup in detail", id, ev(tok, "refresh_failed", "native", "<script>"), http.StatusBadRequest},
		{"long detail", id, ev(tok, "refresh_failed", "native", strings.Repeat("a", 65)), http.StatusBadRequest},
		{"stale token", id, ev(stale, "refresh_failed", "native", ""), http.StatusForbidden},
		{"another video", sibling, ev(tok, "refresh_failed", "native", ""), http.StatusForbidden},
		{"no token", id, ev("", "refresh_failed", "native", ""), http.StatusForbidden},
	} {
		if r, b := event(c.vid, c.body); r.StatusCode != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, r.StatusCode, b, c.want)
		}
	}

	var lines []map[string]any
	for _, l := range strings.Split(logs.String(), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil && m["msg"] == "player event" {
			lines = append(lines, m)
		}
	}
	if len(lines) != 2 {
		t.Fatalf("%d player event lines, want 2:\n%s", len(lines), logs.String())
	}
	first := lines[0]
	if first["event"] != "playback_refused" || first["engine"] != "native" || first["detail"] != "media 403 after refresh" ||
		first["video_id"] != id || first["tenant_id"] != tn.ID || first["origin_lock"] != true ||
		first["user_agent"] != playlinktest.AppleCoreMedia {
		t.Errorf("player event line: %v", first)
	}
	for _, secret := range []string{tok, recent, strings.Split(tok, ".")[2]} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("a token is in the log")
		}
	}
}

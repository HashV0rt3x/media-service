package kinescopecompat_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/kinescopecompat"
	"media-service/internal/logx"
	"media-service/internal/playlink"
	"media-service/internal/playlink/playlinktest"
)

var nativeSafari = map[string]string{"User-Agent": playlinktest.AppleCoreMedia, "X-Playback-Session-Id": "5F2C"}

func (e *env) post(base, path string, body any, hdr map[string]string) resp {
	e.t.Helper()
	raw, ok := body.([]byte)
	if !ok {
		raw, _ = json.Marshal(body)
	}
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range hdr {
		h[k] = v
	}
	return e.callURL("POST", base+path, "", raw, h)
}

func (e *env) sign(kind string, c auth.Claims, ttl time.Duration) string {
	e.t.Helper()
	tok, _, err := e.signer.Sign(kind, c, ttl)
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// pageTok is a token-less page's credential, as the page gets it.
func (e *env) pageTok(v db.Video, issued time.Time, ttl time.Duration) string {
	return e.sign(auth.KindPage, auth.Claims{VideoID: v.ID, TenantID: v.TenantID, IssuedAt: issued.UnixMilli()}, ttl)
}

// TestCompatRefresh (Phase 18, ADR 0018): the player page renews its HLS link with the embed token
// it was opened with or, token-less, with its page token. Links follow the origin lock and are
// never app links, whatever the client looks like or asks for. A page token names one video, is
// renewed with each refresh and stops at the page's end (LinkTTL after the first load); the
// tenant's switch and the video's privacy are checked again on every refresh.
func TestCompatRefresh(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.tenant("Alpha")
	b := e.tenant("Beta")
	v := e.readyVideo(a.ID, "Dars", nil)
	sibling := e.readyVideo(a.ID, "Dars 2", nil)
	foreign := e.readyVideo(b.ID, "Beta", nil)
	links := auth.NewSecureLinker(strings.Repeat("s", 32))
	refresh := func(vid string, body any, hdr map[string]string) resp {
		return e.post(e.player.URL, "/embed/"+vid+"/refresh", body, hdr)
	}
	setTokenless := func(on bool) {
		if _, err := e.q.SetTenantCompat(ctx, db.SetTenantCompatParams{ID: a.ID, CompatTokenlessEmbed: on}); err != nil {
			t.Fatal(err)
		}
	}
	setPrivacy := func(id, privacy string, domains ...string) {
		if _, err := e.pool.Exec(ctx, `UPDATE videos SET privacy_type = $2, privacy_domains = $3 WHERE id = $1`, id, privacy, append([]string{}, domains...)); err != nil {
			t.Fatal(err)
		}
	}
	embedTok := e.sign(auth.KindEmbed, auth.Claims{VideoID: v.ID, TenantID: a.ID, ViewerID: "s1"}, time.Hour)
	issued := time.Now().Add(-time.Minute)
	page := e.pageTok(v, issued, 30*time.Minute)
	setTokenless(true)

	for _, lock := range []bool{false, true} {
		if _, err := e.q.SetTenantHLSOriginLock(ctx, db.SetTenantHLSOriginLockParams{ID: a.ID, HlsOriginLock: lock}); err != nil {
			t.Fatal(err)
		}
		for name, hdr := range map[string]map[string]string{"browser": nil, "native": nativeSafari,
			"cross-site": {"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}} {
			// Fields that ask for an app link are ignored: app links come only from API keys.
			r := refresh(v.ID, map[string]string{"token": embedTok, "kind": "app", "mode": "a"}, hdr)
			if r.Status != http.StatusOK || r.Header.Get("Cache-Control") != "no-store" {
				t.Fatalf("lock %v %s, embed token: %d %s", lock, name, r.Status, r.Body)
			}
			if l := playlinktest.Decode(t, r.Body); playlinktest.Check(t, links, l, v.ID, lock, time.Now(), 10*time.Minute).IsZero() || l.Page != "" {
				t.Errorf("lock %v %s: embed token got a page token", lock, name)
			}

			r = refresh(v.ID, map[string]string{"page": page, "kind": "app"}, hdr)
			if r.Status != http.StatusOK {
				t.Fatalf("lock %v %s, page token: %d %s", lock, name, r.Status, r.Body)
			}
			l := playlinktest.Decode(t, r.Body)
			playlinktest.Check(t, links, l, v.ID, lock, time.Now(), 10*time.Minute)
			c, err := e.signer.Verify(auth.KindPage, l.Page)
			if err != nil || c.VideoID != v.ID || c.TenantID != a.ID || c.IssuedAt != issued.UnixMilli() ||
				time.Until(c.ExpiresAt()) < 29*time.Minute || time.Until(c.ExpiresAt()) > 30*time.Minute+time.Second {
				t.Fatalf("lock %v %s: renewed page token %+v %v", lock, name, c, err)
			}
			page = l.Page // a page chains its tokens
		}
	}

	// Near the page's end (LinkTTL = 1 h after the first load) the link and the token stop there.
	r := refresh(v.ID, map[string]string{"page": e.pageTok(v, time.Now().Add(-56*time.Minute), 30*time.Minute)}, nil)
	if r.Status != http.StatusOK {
		t.Fatalf("near the end: %d %s", r.Status, r.Body)
	}
	l := playlinktest.Decode(t, r.Body)
	end := playlinktest.Check(t, links, l, v.ID, true, time.Now(), 4*time.Minute)
	if c, err := e.signer.Verify(auth.KindPage, l.Page); err != nil || c.ExpiresAt().After(end.Add(time.Second)) {
		t.Errorf("near the end: page token %+v %v outlives the page (%v)", c, err, end)
	}

	stalePage, _, _ := e.signer.WithClock(func() time.Time { return time.Now().Add(-40 * time.Minute) }).Sign(auth.KindPage,
		auth.Claims{VideoID: v.ID, TenantID: a.ID, IssuedAt: issued.UnixMilli()}, 30*time.Minute)
	for _, c := range []struct {
		name string
		vid  string
		body any
		want int
	}{
		{"page past its end", v.ID, map[string]string{"page": e.pageTok(v, time.Now().Add(-61*time.Minute), 30*time.Minute)}, http.StatusForbidden},
		{"expired page token", v.ID, map[string]string{"page": stalePage}, http.StatusForbidden},
		{"page token of another video", sibling.ID, map[string]string{"page": page}, http.StatusForbidden},
		{"page token without first load", v.ID, map[string]string{"page": e.sign(auth.KindPage, auth.Claims{VideoID: v.ID, TenantID: a.ID}, time.Minute)}, http.StatusForbidden},
		{"page token as embed token", v.ID, map[string]string{"token": page}, http.StatusForbidden},
		{"embed token as page token", v.ID, map[string]string{"page": embedTok}, http.StatusForbidden},
		{"page token of another tenant", foreign.ID, map[string]string{"page": e.sign(auth.KindPage, auth.Claims{VideoID: foreign.ID, TenantID: a.ID, IssuedAt: issued.UnixMilli()}, time.Minute)}, http.StatusForbidden},
		{"embed token of another tenant", foreign.ID, map[string]string{"token": e.sign(auth.KindEmbed, auth.Claims{VideoID: foreign.ID, TenantID: a.ID}, time.Minute)}, http.StatusNotFound},
		{"no credential", v.ID, map[string]string{}, http.StatusForbidden},
		{"bad json", v.ID, []byte("{"), http.StatusBadRequest},
		{"upper-case id", strings.ToUpper(v.ID), map[string]string{"token": embedTok}, http.StatusNotFound},
		{"hex id", strings.ReplaceAll(v.ID, "-", ""), map[string]string{"token": embedTok}, http.StatusNotFound},
	} {
		if r := refresh(c.vid, c.body, nil); r.Status != c.want || bytes.Contains(r.Body, []byte("/hls/")) {
			t.Errorf("%s: %d %s, want %d", c.name, r.Status, r.Body, c.want)
		}
	}

	// The gate again on every token-less refresh; a page opened with a token keeps native rules.
	for _, c := range []struct {
		name      string
		set       func()
		tokenless int
	}{
		{"switch off", func() { setTokenless(false) }, http.StatusForbidden},
		{"switch on, anywhere", func() { setTokenless(true) }, http.StatusOK},
		{"nowhere", func() { setPrivacy(v.ID, "nowhere") }, http.StatusForbidden},
		{"custom without domains", func() { setPrivacy(v.ID, "custom") }, http.StatusForbidden},
		{"custom with domains", func() { setPrivacy(v.ID, "custom", "lms.allowed.uz") }, http.StatusOK},
		{"processing", func() {
			if _, err := e.pool.Exec(ctx, `UPDATE videos SET status = 'processing' WHERE id = $1`, v.ID); err != nil {
				t.Fatal(err)
			}
		}, http.StatusConflict},
		{"deleted", func() {
			if _, err := e.pool.Exec(ctx, `UPDATE videos SET status = 'ready', deleted_at = now() WHERE id = $1`, v.ID); err != nil {
				t.Fatal(err)
			}
		}, http.StatusNotFound},
	} {
		c.set()
		if r := refresh(v.ID, map[string]string{"page": page}, nil); r.Status != c.tokenless {
			t.Errorf("%s, page token: %d %s, want %d", c.name, r.Status, r.Body, c.tokenless)
		}
		want := c.tokenless
		if want == http.StatusForbidden {
			want = http.StatusOK
		}
		if r := refresh(v.ID, map[string]string{"token": embedTok}, nil); r.Status != want {
			t.Errorf("%s, embed token: %d %s, want %d", c.name, r.Status, r.Body, want)
		}
	}
}

var (
	dataSrcRe     = regexp.MustCompile(`data-src="([^"]*)/master\.m3u8"`)
	dataExpiresRe = regexp.MustCompile(`data-expires-in="(\d+)"`)
	dataPageRe    = regexp.MustCompile(`data-page="([^"]*)"`)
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

// TestCompatPageLinks: the player page carries a short-lived link that follows the origin lock,
// the refresh endpoints and — token-less only — a page token for this video; the page's refresh
// round trip works with what the page carries.
func TestCompatPageLinks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.tenant("Alpha")
	v := e.readyVideo(a.ID, "Dars", nil)
	links := auth.NewSecureLinker(strings.Repeat("s", 32))
	if _, err := e.q.SetTenantCompat(ctx, db.SetTenantCompatParams{ID: a.ID, CompatTokenlessEmbed: true}); err != nil {
		t.Fatal(err)
	}
	for _, lock := range []bool{false, true} {
		if _, err := e.q.SetTenantHLSOriginLock(ctx, db.SetTenantHLSOriginLockParams{ID: a.ID, HlsOriginLock: lock}); err != nil {
			t.Fatal(err)
		}
		before := time.Now()
		page := string(e.callURL("GET", e.player.URL+"/embed/"+v.ID, "", nil, nil).Body)
		playlinktest.Check(t, links, pageLink(t, page), v.ID, lock, time.Now(), 10*time.Minute)
		for _, want := range []string{`data-refresh="/embed/` + v.ID + `/refresh"`, `data-event="/embed/` + v.ID + `/event"`, `data-token=""`} {
			if !strings.Contains(page, want) {
				t.Errorf("lock %v: token-less page lacks %s", lock, want)
			}
		}
		m := dataPageRe.FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("lock %v: token-less page without a page token", lock)
		}
		c, err := e.signer.Verify(auth.KindPage, m[1])
		if err != nil || c.VideoID != v.ID || c.TenantID != a.ID || c.IssuedTime().Before(before.Truncate(time.Millisecond)) ||
			c.IssuedTime().After(time.Now()) || time.Until(c.ExpiresAt()) > 30*time.Minute+time.Second {
			t.Fatalf("lock %v: page token %+v %v", lock, c, err)
		}
		r := e.post(e.player.URL, "/embed/"+v.ID+"/refresh", map[string]string{"page": m[1]}, nativeSafari)
		if r.Status != http.StatusOK {
			t.Fatalf("lock %v: refresh with the page's token: %d %s", lock, r.Status, r.Body)
		}
		playlinktest.Check(t, links, playlinktest.Decode(t, r.Body), v.ID, lock, time.Now(), 10*time.Minute)
	}

	// Opened with a token: no page token, and no link past the token.
	tok := e.sign(auth.KindEmbed, auth.Claims{VideoID: v.ID, TenantID: a.ID, ViewerID: "s1"}, 2*time.Minute)
	page := string(e.callURL("GET", e.player.URL+"/embed/"+v.ID+"?token="+tok, "", nil, nil).Body)
	playlinktest.Check(t, links, pageLink(t, page), v.ID, true, time.Now(), 2*time.Minute)
	if m := dataPageRe.FindStringSubmatch(page); m == nil || m[1] != "" {
		t.Errorf("token page carries a page token: %v", m)
	}
}

// TestCompatRefreshLimits: the player host's refreshes — token-less ones above all — are limited
// per client IP and per video.
func TestCompatRefreshLimits(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	if _, err := e.q.SetTenantCompat(context.Background(), db.SetTenantCompatParams{ID: a.ID, CompatTokenlessEmbed: true}); err != nil {
		t.Fatal(err)
	}
	vids := []db.Video{e.readyVideo(a.ID, "1", nil), e.readyVideo(a.ID, "2", nil), e.readyVideo(a.ID, "3", nil), e.readyVideo(a.ID, "4", nil)}
	for _, c := range []struct {
		name      string
		cfg       playlink.Config
		sameVideo bool
	}{
		{"per ip", playlink.Config{IPRPS: 0.001, IPBurst: 3, VideoRPS: 1000, VideoBurst: 1000}, false},
		{"per video", playlink.Config{IPRPS: 1000, IPBurst: 1000, VideoRPS: 0.001, VideoBurst: 3}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := e.deps
			c.cfg.Links = d.Links
			d.PageLinks = playlink.New(c.cfg)
			srv := httptest.NewServer(kinescopecompat.NewPlayer(d))
			t.Cleanup(srv.Close)
			call := func(i int) resp {
				v := vids[i]
				if c.sameVideo {
					v = vids[0]
				}
				return e.post(srv.URL, "/embed/"+v.ID+"/refresh", map[string]string{"page": e.pageTok(v, time.Now(), time.Hour)}, nil)
			}
			for i := range 3 {
				if r := call(i); r.Status != http.StatusOK {
					t.Fatalf("request %d: %d %s", i, r.Status, r.Body)
				}
			}
			r := call(3)
			if wait, _ := strconv.Atoi(r.Header.Get("Retry-After")); r.Status != http.StatusTooManyRequests || wait < 1 {
				t.Fatalf("4th request: %d Retry-After %q %s", r.Status, r.Header.Get("Retry-After"), r.Body)
			}
			if c.sameVideo {
				if r := e.post(srv.URL, "/embed/"+vids[1].ID+"/refresh", map[string]string{"page": e.pageTok(vids[1], time.Now(), time.Hour)}, nil); r.Status != http.StatusOK {
					t.Errorf("another video: %d %s", r.Status, r.Body)
				}
			}
		})
	}
}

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

// TestCompatEvent: a player's failure report is one log line without credentials, authenticated
// by the page's embed or page token, which may have expired up to an hour ago.
func TestCompatEvent(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	v := e.readyVideo(a.ID, "Dars", nil)
	sibling := e.readyVideo(a.ID, "Dars 2", nil)
	if _, err := e.q.SetTenantHLSOriginLock(context.Background(), db.SetTenantHLSOriginLockParams{ID: a.ID, HlsOriginLock: true}); err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	h := kinescopecompat.NewPlayer(e.deps)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(logx.With(r.Context(), logger)))
	}))
	t.Cleanup(srv.Close)
	event := func(vid string, body map[string]string) resp {
		return e.post(srv.URL, "/embed/"+vid+"/event", body, nativeSafari)
	}
	past := func(d time.Duration) *auth.Signer {
		return e.signer.WithClock(func() time.Time { return time.Now().Add(-d) })
	}
	page := e.pageTok(v, time.Now(), 30*time.Minute)
	embedTok := e.sign(auth.KindEmbed, auth.Claims{VideoID: v.ID, TenantID: a.ID}, time.Hour)
	recentPage, _, _ := past(time.Hour).Sign(auth.KindPage, auth.Claims{VideoID: v.ID, TenantID: a.ID, IssuedAt: 1}, 30*time.Minute)
	stalePage, _, _ := past(3*time.Hour).Sign(auth.KindPage, auth.Claims{VideoID: v.ID, TenantID: a.ID, IssuedAt: 1}, 30*time.Minute)

	for name, body := range map[string]map[string]string{
		"page token":                    {"page": page, "event": "playback_refused", "engine": "native", "detail": "media 403"},
		"embed token":                   {"token": embedTok, "event": "refresh_failed", "engine": "hls.js"},
		"page token expired 30 min ago": {"page": recentPage, "event": "refresh_failed", "engine": "native"},
	} {
		if r := event(v.ID, body); r.Status != http.StatusNoContent {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	for _, c := range []struct {
		name string
		vid  string
		body map[string]string
		want int
	}{
		{"stale page token", v.ID, map[string]string{"page": stalePage, "event": "refresh_failed", "engine": "native"}, http.StatusForbidden},
		{"another video", sibling.ID, map[string]string{"page": page, "event": "refresh_failed", "engine": "native"}, http.StatusForbidden},
		{"unknown event", v.ID, map[string]string{"page": page, "event": "seek", "engine": "native"}, http.StatusBadRequest},
		{"markup in detail", v.ID, map[string]string{"page": page, "event": "refresh_failed", "engine": "native", "detail": `"><img>`}, http.StatusBadRequest},
		{"no credential", v.ID, map[string]string{"event": "refresh_failed", "engine": "native"}, http.StatusForbidden},
	} {
		if r := event(c.vid, c.body); r.Status != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, r.Status, r.Body, c.want)
		}
	}
	var n int
	for _, line := range strings.Split(logs.String(), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil || m["msg"] != "player event" {
			continue
		}
		n++
		if m["video_id"] != v.ID || m["tenant_id"] != a.ID || m["origin_lock"] != true || m["user_agent"] != playlinktest.AppleCoreMedia {
			t.Errorf("player event line: %v", m)
		}
	}
	if n != 3 {
		t.Errorf("%d player event lines, want 3:\n%s", n, logs.String())
	}
	for _, secret := range []string{page, embedTok, recentPage} {
		if strings.Contains(logs.String(), secret) || strings.Contains(logs.String(), strings.Split(secret, ".")[2]) {
			t.Fatal("a token is in the log")
		}
	}
}

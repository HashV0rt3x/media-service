package admin_test

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"media-service/internal/db"
	"media-service/internal/playlink"
	"media-service/internal/playlink/playlinktest"
)

var (
	previewSrcRe = regexp.MustCompile(`data-src="([^"]*)/master\.m3u8"`)
	previewExpRe = regexp.MustCompile(`data-expires-in="(\d+)"`)
)

// TestPreviewLink (Phase 18, ADR 0018): the admin previews renew their HLS link like the embed
// page — the tenant's origin lock decides, locked or open, never an app link — and only for a
// ready video in the session's scope.
func TestPreviewLink(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	markReady(t, f.e, f.videoA.ID, f.videoB.ID)
	pending, err := f.e.videos.Create(ctx, f.tA.ID, "pending", nil)
	if err != nil {
		t.Fatal(err)
	}
	refresh := func(b *browser, videoID, csrf string, hdr map[string]string) (*http.Response, string) {
		h := map[string]string{"X-CSRF-Token": csrf, "Accept": "application/json"}
		for k, v := range hdr {
			h[k] = v
		}
		return b.do(http.MethodPost, "/admin/videos/"+videoID+"/hls-link", nil, h)
	}
	viewer := f.browsers["viewer-a"]
	csrf := viewer.csrf()
	for _, lock := range []bool{false, true} {
		if _, err := f.e.q.SetTenantHLSOriginLock(ctx, db.SetTenantHLSOriginLockParams{ID: f.tA.ID, HlsOriginLock: lock}); err != nil {
			t.Fatal(err)
		}
		// The previews carry a short-lived link and where to renew it.
		for _, path := range []string{"/admin/videos/" + f.videoA.ID, "/admin/videos/" + f.videoA.ID + "/quicklook",
			"/admin/videos/" + f.videoA.ID + "/quicklook?panel=gallery"} {
			page := mustPage(viewer, path)
			src, exp := previewSrcRe.FindStringSubmatch(page), previewExpRe.FindStringSubmatch(page)
			if src == nil || exp == nil || !strings.Contains(page, `data-refresh="/admin/videos/`+f.videoA.ID+`/hls-link"`) {
				t.Fatalf("lock %v %s: preview without a renewable link", lock, path)
			}
			n, _ := strconv.Atoi(exp[1])
			playlinktest.Check(t, testLinker, playlink.Link{Prefix: src[1], ExpiresIn: n}, f.videoA.ID, lock, f.e.clock.now(), 10*time.Minute)
		}
		for name, hdr := range map[string]map[string]string{"browser": {"Sec-Fetch-Site": "same-origin"},
			"native": {"User-Agent": playlinktest.AppleCoreMedia}} {
			r, body := refresh(viewer, f.videoA.ID, csrf, hdr)
			if r.StatusCode != http.StatusOK {
				t.Fatalf("lock %v %s: %d %s", lock, name, r.StatusCode, body)
			}
			playlinktest.Check(t, testLinker, playlinktest.Decode(t, []byte(body)), f.videoA.ID, lock, f.e.clock.now(), 10*time.Minute)
		}
	}
	// A platform admin previews any tenant's video, under that tenant's lock (B: off).
	platform := f.browsers["platform"]
	if r, body := refresh(platform, f.videoB.ID, platform.csrf(), nil); r.StatusCode != http.StatusOK {
		t.Fatalf("platform admin, B's video: %d %s", r.StatusCode, body)
	} else {
		playlinktest.Check(t, testLinker, playlinktest.Decode(t, []byte(body)), f.videoB.ID, false, f.e.clock.now(), 10*time.Minute)
	}
	for _, c := range []struct {
		name, video, csrf string
		want              int
	}{
		{"no csrf token", f.videoA.ID, "", http.StatusForbidden},
		{"another tenant's video", f.videoB.ID, csrf, http.StatusNotFound},
		{"not ready", pending.ID, csrf, http.StatusConflict},
		{"bad id", "nope", csrf, http.StatusNotFound},
	} {
		if r, body := refresh(viewer, c.video, c.csrf, nil); r.StatusCode != c.want || strings.Contains(body, "/hls/") {
			t.Errorf("%s: %d %s, want %d", c.name, r.StatusCode, body, c.want)
		}
	}
}

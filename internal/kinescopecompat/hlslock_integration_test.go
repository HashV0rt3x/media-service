package kinescopecompat_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"media-service/internal/db"
)

// TestOriginLockLinks (Phase 18, ADR 0018): the compat player page runs our player, so its links
// follow the tenant's HLS origin lock; the compatibility API's links (signed hls_link, the stable
// hls_link and poster redirects) stay open: customers play them in players of their own.
func TestOriginLockLinks(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	ctx := context.Background()
	v := e.readyVideo(a.ID, "Dars", nil)
	setCompat := func(stable bool) {
		if _, err := e.q.SetTenantCompat(ctx, db.SetTenantCompatParams{ID: a.ID, CompatTokenlessEmbed: true, CompatStableHlsLink: stable}); err != nil {
			t.Fatal(err)
		}
	}
	open := regexp.MustCompile(`/hls/[A-Za-z0-9_-]{22}/\d+/` + v.ID + `/`)
	locked := regexp.MustCompile(`/hls/[A-Za-z0-9_-]{22}/\d+/l/` + v.ID + `/`)
	for _, lock := range []bool{false, true} {
		if _, err := e.q.SetTenantHLSOriginLock(ctx, db.SetTenantHLSOriginLockParams{ID: a.ID, HlsOriginLock: lock}); err != nil {
			t.Fatal(err)
		}
		pageRe := open
		if lock {
			pageRe = locked
		}
		setCompat(false)
		page := string(e.callURL("GET", e.player.URL+"/"+v.ID, "", nil, nil).Body)
		if src := regexp.MustCompile(`data-src="([^"]*)"`).FindStringSubmatch(page); src == nil || !pageRe.MatchString(src[1]) {
			t.Errorf("lock %v: player page link %v", lock, src)
		}
		if strings.Contains(page, "/a/"+v.ID) {
			t.Errorf("lock %v: app link on the player page", lock)
		}
		if l, _ := e.call("GET", "/v1/videos/"+v.ID, a.token, nil).data(t)["hls_link"].(string); !open.MatchString(l) {
			t.Errorf("lock %v: signed hls_link %q is not an open link", lock, l)
		}
		setCompat(true)
		for _, p := range []string{"/master.m3u8", "/poster.jpg"} {
			r := e.callURL("GET", e.player.URL+"/"+v.ID+p, "", nil, nil)
			if loc := r.Header.Get("Location"); r.Status != 302 || !open.MatchString(loc) {
				t.Errorf("lock %v: %s → %d %q, want an open link", lock, p, r.Status, loc)
			}
		}
	}
}

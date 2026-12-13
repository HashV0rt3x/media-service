package admin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"media-service/internal/admin"
	"media-service/internal/auth"
	"media-service/internal/db"
)

// Same secrets as newEnv, so the test can check what the panel signed.
var (
	testSigner = auth.NewSigner(strings.Repeat("t", 32))
	testLinker = auth.NewSecureLinker(strings.Repeat("s", 32))
)

type linkResp struct {
	Kind        string    `json:"kind"`
	Mode        string    `json:"mode"`
	URL         string    `json:"url"`
	ExpiresAt   time.Time `json:"expires_at"`
	ExpiresText string    `json:"expires_text"`
	TTLSeconds  int       `json:"ttl_seconds"`
	Error       string    `json:"error"`
}

// genLink posts the "Test links" form like admin.js does (form body, Accept: application/json).
func genLink(b *browser, videoID string, form url.Values) (int, linkResp) {
	b.e.t.Helper()
	form.Set("_csrf", formCSRF(mustPage(b, "/admin/account")))
	r, body := b.do(http.MethodPost, "/admin/videos/"+videoID+"/test-link", form, map[string]string{"Accept": "application/json"})
	var out linkResp
	if err := json.Unmarshal([]byte(body), &out); err != nil && r.StatusCode != http.StatusForbidden { // 403 comes from the permission middleware (HTML)
		b.e.t.Fatalf("test-link %s: status %d, not JSON: %.200s", videoID, r.StatusCode, body)
	}
	return r.StatusCode, out
}

func markReady(t *testing.T, e *env, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if _, err := e.pool.Exec(context.Background(), `UPDATE videos SET status = 'ready', has_poster = true WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
}

func linkAudits(t *testing.T, e *env) []db.AdminAuditLog {
	t.Helper()
	action := "video.test_link"
	rows, err := e.q.ListAudit(context.Background(), db.ListAuditParams{Action: &action, Lim: 1000})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// TestTestLinks: who sees and may use the "Test links" box, what the generated URLs contain,
// the TTL whitelist, tenant isolation and the audit trail.
func TestTestLinks(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	markReady(t, f.e, f.videoA.ID, f.videoB.ID)
	base := f.e.srv.URL // PUBLIC_BASE_URL unset in this env: the request origin

	t.Run("box only for roles with the permission and ready videos", func(t *testing.T) {
		// The box lives on the Embed tab (Phase 19); viewers have no such tab and get the overview.
		for role, want := range map[string]bool{"viewer-a": false, "editor-a": true, "admin-a": true, "platform": true} {
			page := mustPage(f.browsers[role], "/admin/videos/"+f.videoA.ID)
			if strings.Contains(page, `id="test-links"`) || strings.Contains(page, `id="tab-embed"`) != want {
				t.Errorf("%s: overview has the box or a wrong Embed tab (want tab=%v)", role, want)
			}
			page = mustPage(f.browsers[role], "/admin/videos/"+f.videoA.ID+"?tab=embed")
			if got := strings.Contains(page, `id="test-links"`); got != want {
				t.Errorf("%s: box shown=%v, want %v", role, got, want)
			}
			if tab := strings.Contains(page, `id="tab-embed" aria-current="page"`); tab != want {
				t.Errorf("%s: Embed tab current=%v, want %v", role, tab, want)
			}
			if !want && !strings.Contains(page, `<a href="/admin/videos/`+f.videoA.ID+`" aria-current="page">`) {
				t.Errorf("%s: ?tab=embed does not fall back to the overview", role)
			}
		}
		notReady, err := f.e.q.FindVideosByTitle(ctx, db.FindVideosByTitleParams{TenantID: f.tA.ID, FolderID: &f.folderA.ID, Title: "in-folder-of-alpha"})
		if err != nil || len(notReady) != 1 {
			t.Fatalf("folder video: %v %d", err, len(notReady))
		}
		if page := mustPage(f.browsers["editor-a"], "/admin/videos/"+notReady[0]+"?tab=embed"); strings.Contains(page, `id="test-links"`) || strings.Contains(page, `id="tl-form"`) {
			t.Error("box shown for a video that is not ready")
		}
	})

	t.Run("embed link: fresh signed token of the video's tenant", func(t *testing.T) {
		var tokens []string
		for _, role := range []string{"editor-a", "admin-a", "platform"} {
			before := f.e.clock.now()
			st, l := genLink(f.browsers[role], f.videoA.ID, url.Values{"kind": {"embed"}, "ttl": {"300"},
				"tenant_id": {f.tB.ID}, "tenant": {f.tB.ID}}) // forged tenant fields are ignored
			if st != http.StatusCreated {
				t.Fatalf("%s: %d %s", role, st, l.Error)
			}
			prefix := base + "/embed/" + f.videoA.ID + "?token="
			if !strings.HasPrefix(l.URL, prefix) || l.Kind != "embed" || l.TTLSeconds != 300 {
				t.Fatalf("%s: %+v", role, l)
			}
			u, _ := url.Parse(l.URL)
			tok := u.Query().Get("token")
			c, err := testSigner.WithClock(f.e.clock.now).Verify(auth.KindEmbed, tok)
			if err != nil {
				t.Fatalf("%s: token does not verify: %v", role, err)
			}
			email := map[string]string{"editor-a": f.editorA.Email, "admin-a": f.adminA.Email, "platform": f.platform.Email}[role]
			if c.VideoID != f.videoA.ID || c.TenantID != f.tA.ID || c.ViewerID != "test:"+email {
				t.Errorf("%s: claims %+v", role, c)
			}
			if want := before.Add(5 * time.Minute).Unix(); c.Expires != want || !l.ExpiresAt.Equal(time.Unix(want, 0)) {
				t.Errorf("%s: expires %d / %s, want %d", role, c.Expires, l.ExpiresAt, want)
			}
			if l.ExpiresText == "" {
				t.Errorf("%s: no expiry text", role)
			}
			if _, err := testSigner.WithClock(f.e.clock.now).Verify(auth.KindUpload, tok); err == nil {
				t.Errorf("%s: embed token accepted as an upload token", role)
			}
			if _, err := testSigner.WithClock(func() time.Time { return before.Add(5*time.Minute + time.Second) }).Verify(auth.KindEmbed, tok); err == nil {
				t.Errorf("%s: token still valid after its TTL", role)
			}
			tokens = append(tokens, tok)
		}
		if tokens[0] == tokens[1] || tokens[1] == tokens[2] {
			t.Error("tokens are not fresh")
		}
	})

	t.Run("hls link: nginx secure link for each TTL", func(t *testing.T) {
		for _, ttl := range []int{300, 3600, 86400} {
			now := f.e.clock.now()
			st, l := genLink(f.browsers["editor-a"], f.videoA.ID, url.Values{"kind": {"hls"}, "ttl": {itoa(ttl)}})
			if st != http.StatusCreated {
				t.Fatalf("ttl %d: %d %s", ttl, st, l.Error)
			}
			exp := time.Unix(now.Add(time.Duration(ttl)*time.Second).Unix(), 0)
			if want := base + testLinker.Prefix(f.videoA.ID, exp) + "/master.m3u8"; l.URL != want || !l.ExpiresAt.Equal(exp) || l.Mode != "open" {
				t.Errorf("ttl %d: %s (exp %s, mode %q), want %s", ttl, l.URL, l.ExpiresAt, l.Mode, want)
			}
		}
	})

	t.Run("only 5 min, 1 h, 24 h and only embed/hls", func(t *testing.T) {
		n := len(linkAudits(t, f.e))
		for _, form := range []url.Values{
			{"kind": {"embed"}, "ttl": {"0"}}, {"kind": {"embed"}, "ttl": {"60"}}, {"kind": {"embed"}, "ttl": {"299"}},
			{"kind": {"embed"}, "ttl": {"86401"}}, {"kind": {"hls"}, "ttl": {"172800"}}, {"kind": {"hls"}, "ttl": {"-300"}},
			{"kind": {"embed"}, "ttl": {"1h"}}, {"kind": {"embed"}}, {"kind": {"upload"}, "ttl": {"300"}},
			{"ttl": {"300"}}, {"kind": {"EMBED"}, "ttl": {"300"}},
		} {
			if st, l := genLink(f.browsers["admin-a"], f.videoA.ID, form); st != http.StatusBadRequest || l.URL != "" {
				t.Errorf("%v: %d %s", form, st, l.URL)
			}
		}
		if len(linkAudits(t, f.e)) != n {
			t.Error("rejected requests were audited as generations")
		}
	})

	t.Run("roles and tenant isolation", func(t *testing.T) {
		n := len(linkAudits(t, f.e))
		// a viewer has no permission
		if st, l := genLink(f.browsers["viewer-a"], f.videoA.ID, url.Values{"kind": {"embed"}, "ttl": {"300"}}); st != http.StatusForbidden || l.URL != "" {
			t.Errorf("viewer: %d", st)
		}
		// another tenant's video is indistinguishable from a missing one, in both directions
		for _, x := range []struct{ role, video string }{{"admin-a", f.videoB.ID}, {"editor-a", f.videoB.ID}, {"admin-b", f.videoA.ID}} {
			if st, l := genLink(f.browsers[x.role], x.video, url.Values{"kind": {"hls"}, "ttl": {"300"}}); st != http.StatusNotFound || l.URL != "" {
				t.Errorf("%s on foreign video: %d", x.role, st)
			}
		}
		if st, _ := genLink(f.browsers["admin-a"], "00000000-0000-4000-8000-000000000000", url.Values{"kind": {"hls"}, "ttl": {"300"}}); st != http.StatusNotFound {
			t.Errorf("unknown video: %d", st)
		}
		if len(linkAudits(t, f.e)) != n {
			t.Error("denied requests were audited as generations")
		}
		// the platform admin may generate for any tenant; the token carries the video's tenant
		st, l := genLink(f.browsers["platform"], f.videoB.ID, url.Values{"kind": {"embed"}, "ttl": {"3600"}, "tenant_id": {f.tA.ID}})
		if st != http.StatusCreated {
			t.Fatalf("platform on B: %d", st)
		}
		u, _ := url.Parse(l.URL)
		if c, err := testSigner.WithClock(f.e.clock.now).Verify(auth.KindEmbed, u.Query().Get("token")); err != nil || c.TenantID != f.tB.ID {
			t.Errorf("platform on B: claims %+v %v", c, err)
		}
	})

	t.Run("not ready or deleted: 409", func(t *testing.T) {
		size := int64(1000)
		v, err := f.e.videos.Create(ctx, f.tA.ID, "still-processing", &size)
		if err != nil {
			t.Fatal(err)
		}
		if st, _ := genLink(f.browsers["editor-a"], v.ID, url.Values{"kind": {"embed"}, "ttl": {"300"}}); st != http.StatusConflict {
			t.Errorf("not ready: %d", st)
		}
		gone, _ := f.e.videos.Create(ctx, f.tA.ID, "deleted", &size)
		markReady(t, f.e, gone.ID)
		if err := f.e.videos.Delete(ctx, f.tA.ID, gone.ID); err != nil {
			t.Fatal(err)
		}
		if st, _ := genLink(f.browsers["editor-a"], gone.ID, url.Values{"kind": {"hls"}, "ttl": {"300"}}); st != http.StatusConflict {
			t.Errorf("deleted: %d", st)
		}
	})

	t.Run("every generation is audited without the token", func(t *testing.T) {
		rows := linkAudits(t, f.e)
		if len(rows) != 3+3+1 { // embed ×3 roles, hls ×3 TTLs, platform on B
			t.Fatalf("%d audit entries", len(rows))
		}
		for _, a := range rows {
			var d map[string]any
			if err := json.Unmarshal(a.Details, &d); err != nil {
				t.Fatal(err)
			}
			wantTenant := f.tA.ID
			if a.TargetID == f.videoB.ID {
				wantTenant = f.tB.ID
			}
			if !a.Success || a.TargetType != "video" || a.TenantID == nil || *a.TenantID != wantTenant || a.AdminID == nil || a.Ip == "" {
				t.Errorf("audit row %+v", a)
			}
			wantLen := 3
			if d["kind"] == "hls" {
				wantLen = 4 // + link_mode
				if d["link_mode"] != "open" {
					t.Errorf("hls test link mode %v", d["link_mode"])
				}
			}
			if (d["kind"] != "embed" && d["kind"] != "hls") || d["ttl_seconds"] == nil || d["expires_at"] == nil || len(d) != wantLen {
				t.Errorf("audit details %s", a.Details)
			}
			if strings.Contains(string(a.Details), "met.") || strings.Contains(string(a.Details), "/hls/") {
				t.Errorf("audit details leak the link: %s", a.Details)
			}
		}
		// tenant B's admin does not see tenant A's entries in the audit log
		if page := mustPage(f.browsers["admin-b"], "/admin/audit?action=video.test_link"); strings.Contains(page, f.videoA.ID) {
			t.Error("admin-b sees tenant A's test-link audit entries")
		}
		if page := mustPage(f.browsers["admin-a"], "/admin/audit?action=video.test_link"); !strings.Contains(page, f.videoA.ID) {
			t.Error("admin-a does not see their tenant's test-link audit entries")
		}
	})

	t.Run("without JavaScript the page shows the link", func(t *testing.T) {
		b := f.browsers["editor-a"]
		form := url.Values{"kind": {"hls"}, "ttl": {"3600"}, "_csrf": {formCSRF(mustPage(b, "/admin/account"))}}
		r, page := b.do(http.MethodPost, "/admin/videos/"+f.videoA.ID+"/test-link", form, nil)
		if r.StatusCode != http.StatusOK || !strings.Contains(page, `id="tl-url"`) || !strings.Contains(page, `id="tab-embed" aria-current="page"`) ||
			!strings.Contains(page, `value="`+base+"/hls/") || !strings.Contains(page, `<option value="3600" selected>`) {
			t.Fatalf("%d: %.300s", r.StatusCode, page)
		}
		if r.Header.Get("Cache-Control") != "no-store" {
			t.Error("page with a playback link is cacheable")
		}
	})

	t.Run("rate limited per user", func(t *testing.T) {
		u := f.e.createUser("burst@example.uz", admin.RoleTenantEditor, &f.tA.ID)
		b := f.e.browser()
		b.ip = "198.51.100.40"
		if r := b.login(u.Email, testPassword); r.StatusCode != http.StatusSeeOther {
			t.Fatal("login")
		}
		limited := 0
		for i := 0; i < 25; i++ {
			st, l := genLink(b, f.videoA.ID, url.Values{"kind": {"embed"}, "ttl": {"300"}})
			if st == http.StatusTooManyRequests {
				limited++
				if l.URL != "" || l.Error == "" {
					t.Errorf("429 body %+v", l)
				}
			}
		}
		if limited < 4 {
			t.Errorf("only %d of 25 rapid generations were limited", limited)
		}
		// other users are not affected
		if st, _ := genLink(f.browsers["admin-a"], f.videoA.ID, url.Values{"kind": {"embed"}, "ttl": {"300"}}); st != http.StatusCreated {
			t.Errorf("admin-a limited by another user's burst: %d", st)
		}
	})
}

// TestTestLinkPublicBase: links use PUBLIC_BASE_URL when it is configured.
func TestTestLinkPublicBase(t *testing.T) {
	e := newEnv(t, func(c *admin.Config) { c.PublicURL = "https://media.example.uz/" })
	tn, err := e.q.CreateTenant(context.Background(), db.CreateTenantParams{Name: "pub", AllowedDomains: []string{"pub.example.uz"},
		MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 10 << 30})
	if err != nil {
		t.Fatal(err)
	}
	size := int64(1000)
	v, err := e.videos.Create(context.Background(), tn.ID, "pub", &size)
	if err != nil {
		t.Fatal(err)
	}
	markReady(t, e, v.ID)
	u := e.createUser("editor@pub.example.uz", admin.RoleTenantEditor, &tn.ID)
	b := e.browser()
	if r := b.login(u.Email, testPassword); r.StatusCode != http.StatusSeeOther {
		t.Fatal("login")
	}
	for kind, prefix := range map[string]string{"embed": "https://media.example.uz/embed/" + v.ID + "?token=met.", "hls": "https://media.example.uz/hls/"} {
		if st, l := genLink(b, v.ID, url.Values{"kind": {kind}, "ttl": {"300"}}); st != http.StatusCreated || !strings.HasPrefix(l.URL, prefix) {
			t.Errorf("%s: %d %s", kind, st, l.URL)
		}
	}
}

// TestTestLinkOriginLock (Phase 18): while the tenant's HLS origin lock is on, the "HLS test link"
// is an app link (for VLC or an app; the only app link issued outside the API, ADR 0018), shown
// and audited as such; the video page's preview gets a locked link, never an app link.
func TestTestLinkOriginLock(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	markReady(t, f.e, f.videoA.ID)
	if _, err := f.e.q.SetTenantHLSOriginLock(ctx, db.SetTenantHLSOriginLockParams{ID: f.tA.ID, HlsOriginLock: true}); err != nil {
		t.Fatal(err)
	}
	b := f.browsers["editor-a"]
	now := f.e.clock.now()
	st, l := genLink(b, f.videoA.ID, url.Values{"kind": {"hls"}, "ttl": {"300"}})
	exp := time.Unix(now.Add(300*time.Second).Unix(), 0)
	if want := f.e.srv.URL + testLinker.PrefixFor(f.videoA.ID, exp, auth.LinkApp) + "/master.m3u8"; st != http.StatusCreated || l.URL != want || l.Mode != "app" {
		t.Fatalf("%d %s (mode %q), want %s", st, l.URL, l.Mode, want)
	}
	var details string
	if err := f.e.pool.QueryRow(ctx, `SELECT details::text FROM admin_audit_log WHERE action = 'video.test_link' AND target_id = $1
		ORDER BY id DESC LIMIT 1`, f.videoA.ID).Scan(&details); err != nil || !strings.Contains(details, `"link_mode": "app"`) {
		t.Fatalf("audit %s %v", details, err)
	}
	// Without JavaScript: the page labels it as an app link.
	form := url.Values{"kind": {"hls"}, "ttl": {"300"}, "_csrf": {formCSRF(mustPage(b, "/admin/account"))}}
	if _, page := b.do(http.MethodPost, "/admin/videos/"+f.videoA.ID+"/test-link", form, nil); !strings.Contains(page, "VLC") {
		t.Error("app link not labelled")
	}
	// The embed test link and the preview follow the page rule: locked, never app.
	page := mustPage(b, "/admin/videos/"+f.videoA.ID)
	if !strings.Contains(page, `data-src="/hls/`) || !strings.Contains(page, "/l/"+f.videoA.ID+"/master.m3u8") || strings.Contains(page, "/a/"+f.videoA.ID) {
		t.Errorf("preview link is not locked: %s", regexp.MustCompile(`data-src="[^"]*"`).FindString(page))
	}
}

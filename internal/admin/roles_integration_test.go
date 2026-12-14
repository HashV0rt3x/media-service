package admin_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"media-service/internal/admin"
	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/video"
)

// fixture: two tenants with one object of every kind each, and users of every role.
type fixture struct {
	e                *env
	tA, tB           db.Tenant
	videoA, videoB   db.Video
	keyA, keyB       db.ApiKey
	compatA, compatB db.CompatToken
	hookA, hookB     db.WebhookEndpoint
	delivA, delivB   db.WebhookDelivery
	userA, userB     db.Admin // tenant_viewer targets for user management
	folderA          db.Folder
	folderB          db.Folder
	subA, subB       string // subtitle track IDs
	audioA, audioB   string // audio track IDs
	platform         db.Admin
	adminA, editorA  db.Admin
	viewerA, adminB  db.Admin
	browsers         map[string]*browser
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	e := newEnv(t, nil)
	ctx := context.Background()
	f := &fixture{e: e, browsers: map[string]*browser{}}
	mkTenant := func(name string) db.Tenant {
		tn, err := e.q.CreateTenant(ctx, db.CreateTenantParams{Name: name, AllowedDomains: []string{name + ".example.uz"},
			MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 10 << 30})
		if err != nil {
			t.Fatal(err)
		}
		return tn
	}
	f.tA, f.tB = mkTenant("alpha"), mkTenant("bravo")
	for _, x := range []struct {
		tn    db.Tenant
		video *db.Video
		key   *db.ApiKey
		hook  *db.WebhookEndpoint
		deliv *db.WebhookDelivery
		comp  *db.CompatToken
	}{{f.tA, &f.videoA, &f.keyA, &f.hookA, &f.delivA, &f.compatA}, {f.tB, &f.videoB, &f.keyB, &f.hookB, &f.delivB, &f.compatB}} {
		size := int64(1000)
		v, err := e.videos.Create(ctx, x.tn.ID, "video-of-"+x.tn.Name, &size)
		if err != nil {
			t.Fatal(err)
		}
		*x.video = v
		_, prefix, hash, _ := auth.NewAPIKey()
		if *x.key, err = e.q.CreateAPIKey(ctx, db.CreateAPIKeyParams{TenantID: x.tn.ID, Name: "key-of-" + x.tn.Name, Prefix: prefix, KeyHash: hash}); err != nil {
			t.Fatal(err)
		}
		_, chash, _ := auth.NewCompatToken()
		if *x.comp, err = e.q.CreateCompatToken(ctx, db.CreateCompatTokenParams{TenantID: x.tn.ID, Name: "compat-of-" + x.tn.Name,
			TokenHash: chash, Scopes: auth.AllCompatScopes}); err != nil {
			t.Fatal(err)
		}
		sec, _ := e.sealer.Seal("s", "x")
		if *x.hook, err = e.q.CreateWebhookEndpoint(ctx, db.CreateWebhookEndpointParams{TenantID: x.tn.ID,
			Url: "https://hooks." + x.tn.Name + ".example.uz/in", SecretEnc: sec, Events: []string{"video.ready"}}); err != nil {
			t.Fatal(err)
		}
		if *x.deliv, err = e.q.CreateWebhookDelivery(ctx, db.CreateWebhookDeliveryParams{EndpointID: x.hook.ID, TenantID: x.tn.ID,
			EventID: x.video.ID, EventType: "video.ready", Payload: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range []struct {
		tn     db.Tenant
		folder *db.Folder
	}{{f.tA, &f.folderA}, {f.tB, &f.folderB}} {
		fd, err := e.q.CreateFolder(ctx, db.CreateFolderParams{TenantID: x.tn.ID, Name: "folder-of-" + x.tn.Name})
		if err != nil {
			t.Fatal(err)
		}
		*x.folder = fd
		size := int64(1000) // non-empty: deleting needs confirmation
		if _, _, err := e.videos.CreateIn(ctx, video.CreateParams{TenantID: x.tn.ID, FolderID: &fd.ID, Title: "in-folder-of-" + x.tn.Name, SizeBytes: &size}); err != nil {
			t.Fatal(err)
		}
	}
	f.subA, f.subB = f.newSubtitle(f.videoA), f.newSubtitle(f.videoB)
	f.audioA, f.audioB = f.newAudio(f.videoA), f.newAudio(f.videoB)
	f.platform = e.createAdmin("platform@example.uz")
	f.adminA = e.createUser("admin-a@example.uz", admin.RoleTenantAdmin, &f.tA.ID)
	f.editorA = e.createUser("editor-a@example.uz", admin.RoleTenantEditor, &f.tA.ID)
	f.viewerA = e.createUser("viewer-a@example.uz", admin.RoleTenantViewer, &f.tA.ID)
	f.adminB = e.createUser("admin-b@example.uz", admin.RoleTenantAdmin, &f.tB.ID)
	f.userA = e.createUser("target-a@example.uz", admin.RoleTenantViewer, &f.tA.ID)
	f.userB = e.createUser("target-b@example.uz", admin.RoleTenantViewer, &f.tB.ID)
	for name, u := range map[string]db.Admin{"platform": f.platform, "admin-a": f.adminA, "editor-a": f.editorA,
		"viewer-a": f.viewerA, "admin-b": f.adminB} {
		b := e.browser()
		b.ip = "198.51.100." + map[string]string{"platform": "10", "admin-a": "11", "editor-a": "12", "viewer-a": "13", "admin-b": "14"}[name]
		if r := b.login(u.Email, testPassword); r.StatusCode != http.StatusSeeOther {
			t.Fatalf("login %s: %d", name, r.StatusCode)
		}
		f.browsers[name] = b
	}
	return f
}

var trackSeq int

// newSubtitle/newAudio create a track of v directly in the database (unique labels).
func (f *fixture) newSubtitle(v db.Video) string {
	trackSeq++
	var id string
	if err := f.e.pool.QueryRow(context.Background(), `INSERT INTO subtitle_tracks (tenant_id, video_id, language, label, source, vtt, cue_count)
		VALUES ($1, $2, 'ru', $3, 'upload', 'WEBVTT', 1) RETURNING id`, v.TenantID, v.ID, "sub-"+itoa(trackSeq)).Scan(&id); err != nil {
		f.e.t.Fatal(err)
	}
	return id
}

func (f *fixture) newAudio(v db.Video) string {
	trackSeq++
	var id string
	if err := f.e.pool.QueryRow(context.Background(), `INSERT INTO audio_tracks (tenant_id, video_id, language, label, source, status)
		VALUES ($1, $2, 'ru', $3, 'upload', 'pending') RETURNING id`, v.TenantID, v.ID, "audio-"+itoa(trackSeq)).Scan(&id); err != nil {
		f.e.t.Fatal(err)
	}
	return id
}

// routePerm is the permission every admin route requires. A route missing here fails the test,
// so new routes cannot be added without deciding who may use them.
var routePerm = map[string]string{
	"POST /admin/logout": "self", "GET /admin/account": "self", "POST /admin/account/password": "self",
	"POST /admin/account/2fa/start": "self", "POST /admin/account/2fa/confirm": "self",
	"POST /admin/account/2fa/disable": "self", "POST /admin/account/theme": "self",
	"GET /admin/": "view", "GET /admin/videos": "view", "GET /admin/videos/{id}": "view",
	"GET /admin/upload": "upload", "POST /admin/upload/create": "upload",
	"POST /admin/videos/{id}/retry": "edit", "POST /admin/videos/{id}/delete": "edit",
	"GET /admin/apikeys": "keys", "POST /admin/apikeys": "keys", "POST /admin/apikeys/{id}/revoke": "keys",
	"POST /admin/apikeys/compat": "keys", "POST /admin/apikeys/compat/{id}/revoke": "keys",
	"POST /admin/tenants/{id}/compat": "tenants", "POST /admin/tenants/{id}/hls-lock": "tenants",
	"GET /admin/webhooks": "webhooks", "GET /admin/webhooks/{id}": "webhooks", "POST /admin/webhooks/deliveries/{id}/resend": "webhooks",
	"GET /admin/users": "users", "POST /admin/users": "users", "GET /admin/users/{id}": "users",
	"POST /admin/users/{id}/role": "users", "POST /admin/users/{id}/disable": "users", "POST /admin/users/{id}/enable": "users",
	"POST /admin/users/{id}/reset-2fa": "users", "POST /admin/users/{id}/invite": "users",
	"GET /admin/audit":   "audit",
	"GET /admin/tenants": "tenants", "POST /admin/tenants": "tenants", "GET /admin/tenants/{id}": "tenants",
	"POST /admin/tenants/{id}": "tenants", "POST /admin/tenants/{id}/logo": "tenants",
	"POST /admin/tenants/{id}/logo/clear": "tenants", "GET /admin/tenants/{id}/logo.png": "tenants",
	"POST /admin/upload/folders": "upload", "POST /admin/upload/cancel": "upload",
	"POST /admin/upload/token": "upload", "GET /admin/upload/langs": "upload",
	"GET /admin/videos/rows": "view", "GET /admin/videos/{id}/quicklook": "view", "POST /admin/videos/{id}/hls-link": "view",
	"POST /admin/items/move": "edit", "POST /admin/items/delete": "edit", "POST /admin/videos/{id}/rename": "edit", "POST /admin/session/keepalive": "self", "POST /admin/account/prefs": "self",
	"POST /admin/folders": "edit", "POST /admin/folders/{id}/rename": "edit", "POST /admin/folders/{id}/move": "edit",
	"GET /admin/folders/{id}/delete": "edit", "POST /admin/folders/{id}/delete": "edit",
	"POST /admin/videos/{id}/test-link": "links",
	"POST /admin/videos/{id}/subtitles": "edit", "POST /admin/videos/{id}/subtitles/{sid}/update": "edit",
	"POST /admin/videos/{id}/subtitles/{sid}/replace": "edit", "POST /admin/videos/{id}/subtitles/{sid}/delete": "edit",
	"POST /admin/videos/{id}/audio": "edit", "POST /admin/videos/{id}/audio/{aid}/update": "edit",
	"POST /admin/videos/{id}/audio/{aid}/delete": "edit",
}

var rolePermsWant = map[string]map[string]bool{
	"platform": {"self": true, "view": true, "upload": true, "edit": true, "links": true, "keys": true, "webhooks": true, "users": true, "audit": true, "tenants": true},
	"admin-a":  {"self": true, "view": true, "upload": true, "edit": true, "links": true, "keys": true, "webhooks": true, "users": true, "audit": true},
	"editor-a": {"self": true, "view": true, "upload": true, "edit": true, "links": true},
	"viewer-a": {"self": true, "view": true},
	"admin-b":  {"self": true, "view": true, "upload": true, "edit": true, "links": true, "keys": true, "webhooks": true, "users": true, "audit": true},
}

// objectPath fills {id} with tenant A's object of the route's kind.
func (f *fixture) objectPath(pattern string) (string, bool) {
	if !strings.Contains(pattern, "{id}") {
		return pattern, false
	}
	var id string
	switch {
	case pattern == "/admin/videos/{id}/rename":
		// a fresh video: the route order may have deleted videoA already (deleted videos are 404)
		size := int64(1000)
		v, err := f.e.videos.Create(context.Background(), f.tA.ID, "rename-me", &size)
		if err != nil {
			f.e.t.Fatal(err)
		}
		id = v.ID
	case strings.HasPrefix(pattern, "/admin/videos/"):
		id = f.videoA.ID
	case strings.HasPrefix(pattern, "/admin/apikeys/compat/"):
		id = f.compatA.ID
	case strings.HasPrefix(pattern, "/admin/apikeys/"):
		id = f.keyA.ID
	case strings.HasPrefix(pattern, "/admin/webhooks/deliveries/"):
		id = f.delivA.ID
	case strings.HasPrefix(pattern, "/admin/webhooks/"):
		id = f.hookA.ID
	case strings.HasPrefix(pattern, "/admin/users/"):
		id = f.userA.ID
	case strings.HasPrefix(pattern, "/admin/tenants/"):
		id = f.tA.ID
	case strings.HasPrefix(pattern, "/admin/folders/"):
		id = f.folderA.ID
	default:
		f.e.t.Fatalf("no fixture for %s", pattern)
	}
	p := strings.Replace(pattern, "{id}", id, 1)
	// a fresh track of tenant A's video for every request (delete routes remove it)
	if i := strings.Index(p, "{sid}"); i >= 0 {
		p = p[:i] + f.newSubtitle(f.videoA) + p[i+len("{sid}"):]
	}
	if i := strings.Index(p, "{aid}"); i >= 0 {
		p = p[:i] + f.newAudio(f.videoA) + p[i+len("{aid}"):]
	}
	return p, true
}

// TestRoleMatrix: every route × every role, including a cross-tenant tenant_admin.
func TestRoleMatrix(t *testing.T) {
	f := newFixture(t)
	seen := 0
	for _, rt := range f.e.routePatterns() {
		key := rt[0] + " " + rt[1]
		if publicRoutes[key] {
			continue
		}
		p, ok := routePerm[key]
		if !ok {
			t.Errorf("route %s has no entry in routePerm (decide who may use it)", key)
			continue
		}
		if key == "POST /admin/logout" {
			continue // ends the session; covered by TestLoginLogoutAndHeaders
		}
		seen++
		path, hasObj := f.objectPath(rt[1])
		for _, role := range []string{"viewer-a", "editor-a", "admin-a", "admin-b", "platform"} {
			b := f.browsers[role]
			if strings.Contains(rt[1], "{sid}") || strings.Contains(rt[1], "{aid}") {
				path, _ = f.objectPath(rt[1]) // a new track per role: a successful delete removes it
			}
			var r *http.Response
			if rt[0] == http.MethodGet {
				r, _ = b.get(path)
			} else {
				r, _ = b.post(path, url.Values{})
			}
			allowed := rolePermsWant[role][p]
			switch {
			case !allowed:
				if r.StatusCode != http.StatusForbidden {
					t.Errorf("%s as %s: %d, want 403", key, role, r.StatusCode)
				}
			case role == "admin-b" && hasObj:
				// permission yes, but tenant A's object: indistinguishable from a missing one
				if r.StatusCode != http.StatusNotFound {
					t.Errorf("%s as %s (cross-tenant object): %d, want 404", key, role, r.StatusCode)
				}
			case key == "GET /admin/tenants/{id}/logo.png" && r.StatusCode == http.StatusNotFound:
				// allowed; tenant A simply has no logo
			default:
				if r.StatusCode == http.StatusForbidden || r.StatusCode == http.StatusNotFound || r.StatusCode == http.StatusUnauthorized {
					t.Errorf("%s as %s: %d, want access", key, role, r.StatusCode)
				}
			}
		}
	}
	if seen < 50 { // every non-public route except logout (50 with test-link, tracks and hls-link)
		t.Fatalf("only %d routes checked", seen)
	}
}

// TestNavigationFollowsRole: menu entries are hidden for missing permissions (cosmetic; the
// matrix above proves the server enforces them).
func TestNavigationFollowsRole(t *testing.T) {
	f := newFixture(t)
	for role, want := range map[string][]string{
		"viewer-a": {"/admin/videos"}, "editor-a": {"/admin/upload"}, "admin-a": {"/admin/users", "/admin/apikeys", "/admin/audit"},
		"platform": {"/admin/tenants", "/admin/users"},
	} {
		_, page := f.browsers[role].get("/admin/")
		// the overview's recent activity comes from the audit log: only for those who may read it
		if got := strings.Contains(page, `id="ov-activity-h"`); got != rolePermsWant[role]["audit"] {
			t.Errorf("%s: recent activity shown = %v", role, got)
		}
		nav := page[strings.Index(page, `class="sb-nav"`):strings.Index(page, `class="sb-foot"`)]
		for _, h := range want {
			if !strings.Contains(nav, `href="`+h+`"`) {
				t.Errorf("%s: menu lacks %s", role, h)
			}
		}
		for _, h := range []string{"/admin/tenants", "/admin/users", "/admin/upload", "/admin/apikeys", "/admin/webhooks", "/admin/audit"} {
			p := map[string]string{"/admin/tenants": "tenants", "/admin/users": "users", "/admin/upload": "upload",
				"/admin/apikeys": "keys", "/admin/webhooks": "webhooks", "/admin/audit": "audit"}[h]
			if !rolePermsWant[role][p] && strings.Contains(nav, `href="`+h+`"`) {
				t.Errorf("%s: menu shows %s", role, h)
			}
		}
	}
}

// TestIDORCrossTenant: tenant A's users aim at tenant B's object IDs on every object route; the
// answer is 404 (or 403 without the permission) and nothing changes.
func TestIDORCrossTenant(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	objRoutes := map[string]string{
		"GET /admin/videos/" + f.videoB.ID: "view", "POST /admin/videos/" + f.videoB.ID + "/retry": "edit",
		"POST /admin/videos/" + f.videoB.ID + "/delete":          "edit",
		"POST /admin/apikeys/" + f.keyB.ID + "/revoke":           "keys",
		"POST /admin/apikeys/compat/" + f.compatB.ID + "/revoke": "keys",
		"POST /admin/tenants/" + f.tB.ID + "/compat":             "tenants",
		"POST /admin/tenants/" + f.tB.ID + "/hls-lock":           "tenants",
		"GET /admin/webhooks/" + f.hookB.ID:                      "webhooks", "POST /admin/webhooks/deliveries/" + f.delivB.ID + "/resend": "webhooks",
		"GET /admin/users/" + f.userB.ID: "users", "POST /admin/users/" + f.userB.ID + "/role": "users",
		"POST /admin/users/" + f.userB.ID + "/disable": "users", "POST /admin/users/" + f.userB.ID + "/enable": "users",
		"POST /admin/users/" + f.userB.ID + "/reset-2fa": "users", "POST /admin/users/" + f.userB.ID + "/invite": "users",
		"GET /admin/users/" + f.platform.ID: "users", "POST /admin/users/" + f.platform.ID + "/disable": "users",
		"GET /admin/tenants/" + f.tB.ID: "tenants", "POST /admin/tenants/" + f.tB.ID: "tenants",
		"GET /admin/tenants/" + f.tB.ID + "/logo.png":     "tenants",
		"GET /admin/videos?folder=" + f.folderB.ID:        "view",
		"POST /admin/folders/" + f.folderB.ID + "/rename": "edit", "POST /admin/folders/" + f.folderB.ID + "/move": "edit",
		"GET /admin/folders/" + f.folderB.ID + "/delete": "edit", "POST /admin/folders/" + f.folderB.ID + "/delete": "edit",
		"POST /admin/videos/" + f.videoB.ID + "/test-link": "links",
		// the Finder: another tenant's folder rows, quick look and rename
		"GET /admin/videos/rows?folder=" + f.folderB.ID + "&level=2": "view",
		"GET /admin/videos/" + f.videoB.ID + "/quicklook":            "view",
		"POST /admin/videos/" + f.videoB.ID + "/hls-link":            "view",
		"POST /admin/videos/" + f.videoB.ID + "/rename":              "edit",
		// another tenant's video, and the own video with another tenant's track
		"POST /admin/videos/" + f.videoB.ID + "/subtitles":                        "edit",
		"POST /admin/videos/" + f.videoB.ID + "/subtitles/" + f.subB + "/update":  "edit",
		"POST /admin/videos/" + f.videoB.ID + "/subtitles/" + f.subB + "/replace": "edit",
		"POST /admin/videos/" + f.videoB.ID + "/subtitles/" + f.subB + "/delete":  "edit",
		"POST /admin/videos/" + f.videoA.ID + "/subtitles/" + f.subB + "/update":  "edit",
		"POST /admin/videos/" + f.videoA.ID + "/subtitles/" + f.subB + "/delete":  "edit",
		"POST /admin/videos/" + f.videoB.ID + "/audio":                            "edit",
		"POST /admin/videos/" + f.videoB.ID + "/audio/" + f.audioB + "/update":    "edit",
		"POST /admin/videos/" + f.videoB.ID + "/audio/" + f.audioB + "/delete":    "edit",
		"POST /admin/videos/" + f.videoA.ID + "/audio/" + f.audioB + "/update":    "edit",
		"POST /admin/videos/" + f.videoA.ID + "/audio/" + f.audioB + "/delete":    "edit",
		"GET /admin/videos/" + f.videoB.ID + "?tab=tracks":                        "view",
	}
	for _, role := range []string{"viewer-a", "editor-a", "admin-a"} {
		b := f.browsers[role]
		for key, p := range objRoutes {
			method, path, _ := strings.Cut(key, " ")
			var r *http.Response
			if method == http.MethodGet {
				r, _ = b.get(path)
			} else {
				r, _ = b.post(path, url.Values{"role": {"tenant_admin"}, "name": {"hijack"}, "label": {"hijack"}, "language": {"en"}, "domains": {"evil.example"},
					"max_upload_gb": {"1"}, "max_duration_min": {"1"}, "quota_gb": {"1"}, "hls_origin_lock": {"1"}})
			}
			want := http.StatusNotFound
			if !rolePermsWant[role][p] {
				want = http.StatusForbidden
			}
			if r.StatusCode != want {
				t.Errorf("%s as %s: %d, want %d", key, role, r.StatusCode, want)
			}
		}
	}
	// nothing of tenant B changed
	if v, _ := f.e.videos.GetAny(ctx, f.videoB.ID); v.DeletedAt != nil {
		t.Error("B's video was deleted")
	}
	if k, _ := f.e.q.AdminGetAPIKey(ctx, f.keyB.ID); k.RevokedAt != nil {
		t.Error("B's key was revoked")
	}
	if k, _ := f.e.q.GetCompatToken(ctx, f.compatB.ID); k.RevokedAt != nil {
		t.Error("B's compat token was revoked")
	}
	if tb, _ := f.e.q.GetTenant(ctx, f.tB.ID); tb.CompatStrictDone || tb.CompatStableHlsLink {
		t.Error("B's compat settings changed")
	}
	if tb, _ := f.e.q.GetTenant(ctx, f.tB.ID); tb.HlsOriginLock {
		t.Error("B's HLS origin lock changed")
	}
	if u, _ := f.e.q.GetAdmin(ctx, f.userB.ID); u.Role != admin.RoleTenantViewer || u.DisabledAt != nil {
		t.Errorf("B's user changed: %+v", u)
	}
	if u, _ := f.e.q.GetAdmin(ctx, f.platform.ID); u.DisabledAt != nil {
		t.Error("platform admin was disabled by a tenant user")
	}
	if st, err := f.e.q.GetSubtitleTrack(ctx, f.subB); err != nil || st.Label == "hijack" {
		t.Errorf("B's subtitle track changed or deleted: %+v %v", st, err)
	}
	if at, err := f.e.q.GetAudioTrack(ctx, f.audioB); err != nil || at.Label == "hijack" {
		t.Errorf("B's audio track changed or deleted: %+v %v", at, err)
	}
	if ds, _ := f.e.q.AdminListDeliveries(ctx, db.AdminListDeliveriesParams{EndpointID: f.hookB.ID, Lim: 10}); len(ds) != 1 {
		t.Errorf("B's delivery was resent: %d deliveries", len(ds))
	}
	if tn, _ := f.e.q.GetTenant(ctx, f.tB.ID); tn.Name != "bravo" {
		t.Error("B's tenant was renamed")
	}
	if fd, err := f.e.q.GetFolder(ctx, f.folderB.ID); err != nil || fd.Name != "folder-of-bravo" || fd.ParentID != nil {
		t.Errorf("B's folder changed: %+v %v", fd, err)
	}
	// Folder IDs of tenant B inside otherwise valid requests of tenant A's users.
	for _, role := range []string{"editor-a", "admin-a"} {
		b := f.browsers[role]
		if r, _ := b.post("/admin/folders", url.Values{"parent_id": {f.folderB.ID}, "name": {"x"}}); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: folder under B's folder: %d", role, r.StatusCode)
		}
		if r, _ := b.post("/admin/folders/"+f.folderA.ID+"/move", url.Values{"parent_id": {f.folderB.ID}}); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: move into B's folder: %d", role, r.StatusCode)
		}
		csrfTok := formCSRF(mustPage(b, "/admin/account"))
		if r, _ := b.do(http.MethodPost, "/admin/upload/create", url.Values{"folder_id": {f.folderB.ID}, "filename": {"x.mp4"}, "size": {"10"}},
			map[string]string{"X-CSRF-Token": csrfTok}); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: upload into B's folder: %d", role, r.StatusCode)
		}
		if r, _ := b.doJSON("/admin/upload/folders", `{"parent_id":"`+f.folderB.ID+`","paths":["x/y"]}`, csrfTok); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: ensure folders under B's folder: %d", role, r.StatusCode)
		}
	}
	if kids, _ := f.e.q.ListChildFolders(ctx, db.ListChildFoldersParams{TenantID: f.tB.ID, ParentID: &f.folderB.ID}); len(kids) != 0 {
		t.Errorf("folders were created inside B's folder: %d", len(kids))
	}

	// Lists never show B's data, whatever the request asks for.
	a := f.browsers["admin-a"]
	for path, secret := range map[string]string{
		"/admin/videos?tenant=" + f.tB.ID:   "video-of-bravo",
		"/admin/videos?q=video-of-bravo":    f.videoB.ID, // the query itself is echoed in the search box
		"/admin/apikeys?tenant=" + f.tB.ID:  "key-of-bravo",
		"/admin/webhooks?tenant=" + f.tB.ID: "hooks.bravo",
		"/admin/users":                      "target-b@example.uz",
		"/admin/upload":                     "bravo",
		"/admin/":                           "bravo",
	} {
		if _, page := a.get(path); strings.Contains(page, secret) {
			t.Errorf("%s shows tenant B data (%s)", path, secret)
		}
	}
	if _, page := a.get("/admin/users"); strings.Contains(page, "platform@example.uz") {
		t.Error("tenant admin sees platform admins")
	}
	// The Videos header names what a search covers: a tenant user's own tenant; for a platform
	// admin every tenant, or the one in the tenant filter.
	for _, c := range []struct {
		who, path, want string
	}{
		{"admin-a", "/admin/videos?q=video", "alpha"},
		{"platform", "/admin/videos?q=video", "Barcha tenantlarning videolari"},
		{"platform", "/admin/videos?q=video&tenant=" + f.tB.ID, "bravo"},
	} {
		if _, page := f.browsers[c.who].get(c.path); !strings.Contains(page, `<p class="subtitle">`+c.want+`</p>`) {
			t.Errorf("%s %s: header %q, want %q", c.who, c.path, grep(page, `class="subtitle"`), c.want)
		}
	}
	// Grafana shows every tenant's metrics: platform admins only
	if _, page := a.get("/admin/"); strings.Contains(page, "grafana.local") {
		t.Error("tenant admin sees Grafana links")
	}
	if _, page := f.browsers["platform"].get("/admin/"); !strings.Contains(page, "grafana.local") {
		t.Error("platform admin lost the Grafana links")
	}

	// Writes take the tenant from the session, not from the form.
	r, body := a.do(http.MethodPost, "/admin/upload/create", url.Values{"tenant_id": {f.tB.ID}, "title": {"sneaky"}, "size": {"10"}},
		map[string]string{"X-CSRF-Token": formCSRF(mustPage(a, "/admin/account"))})
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("upload create: %d %s", r.StatusCode, body)
	}
	vid := regexp.MustCompile(`"video_id":"([0-9a-f-]{36})"`).FindStringSubmatch(body)[1]
	if v, _ := f.e.videos.GetAny(ctx, vid); v.TenantID != f.tA.ID {
		t.Errorf("upload landed in tenant %s, want A", v.TenantID)
	}
	keysB := func() int { ks, _ := f.e.q.AdminListAPIKeys(ctx, &f.tB.ID); return len(ks) }
	before := keysB()
	a.post("/admin/apikeys", url.Values{"tenant_id": {f.tB.ID}, "name": {"sneaky-key"}})
	if keysB() != before {
		t.Error("tenant admin created a key in another tenant")
	}
	compatB := func() int { ks, _ := f.e.q.ListCompatTokens(ctx, &f.tB.ID); return len(ks) }
	beforeC := compatB()
	a.post("/admin/apikeys/compat", url.Values{"tenant_id": {f.tB.ID}, "name": {"sneaky-token"}, "scope": {"read"}})
	if compatB() != beforeC {
		t.Error("tenant admin created a compat token in another tenant")
	}
	a.post("/admin/users", url.Values{"email": {"sneaky@example.uz"}, "role": {"tenant_admin"}, "tenant_id": {f.tB.ID}})
	if u, err := f.e.q.GetAdminByEmail(ctx, "sneaky@example.uz"); err != nil || u.TenantID == nil || *u.TenantID != f.tA.ID {
		t.Errorf("user created outside the session tenant: %+v %v", u, err)
	}
	if r, _ := a.post("/admin/users", url.Values{"email": {"boss@example.uz"}, "role": {"platform_admin"}}); r.StatusCode != http.StatusForbidden {
		t.Errorf("tenant admin creating a platform admin: %d", r.StatusCode)
	}
	if _, err := f.e.q.GetAdminByEmail(ctx, "boss@example.uz"); err == nil {
		t.Error("platform admin was created by a tenant admin")
	}
	// a tenant admin cannot promote anyone to platform_admin either
	a.post("/admin/users/"+f.userA.ID+"/role", url.Values{"role": {"platform_admin"}})
	if u, _ := f.e.q.GetAdmin(ctx, f.userA.ID); u.Role != admin.RoleTenantViewer {
		t.Errorf("role became %s", u.Role)
	}
}

func mustPage(b *browser, path string) string { _, p := b.get(path); return p }

// doJSON posts a JSON body with the session's CSRF token in the header (like upload.js).
func (b *browser) doJSON(path, body, csrfTok string) (*http.Response, string) {
	b.e.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, b.e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrfTok)
	req.Header.Set("X-Test-IP", b.ip)
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	return resp, string(data)
}

// routePatterns lists every admin route with its raw pattern ({id} kept).
func (e *env) routePatterns() [][2]string {
	var out [][2]string
	_ = chi.Walk(e.routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		path := "/admin" + strings.TrimSuffix(route, "/*")
		if path == "/admin" {
			path = "/admin/"
		}
		out = append(out, [2]string{method, path})
		return nil
	})
	return out
}

var inviteRe = regexp.MustCompile(`/admin/invite#([A-Za-z0-9_-]{43})`)

func (f *fixture) invite(b *browser, email, role string) (string, db.Admin) {
	f.e.t.Helper()
	r, page := b.post("/admin/users", url.Values{"email": {email}, "name": {"New"}, "role": {role}, "tenant_id": {f.tA.ID}})
	m := inviteRe.FindStringSubmatch(page)
	if r.StatusCode != http.StatusOK || m == nil {
		f.e.t.Fatalf("invite %s: %d", email, r.StatusCode)
	}
	u, err := f.e.q.GetAdminByEmail(context.Background(), email)
	if err != nil {
		f.e.t.Fatal(err)
	}
	return m[1], u
}

func accept(e *env, tok, pw string) (*browser, *http.Response, string) {
	b := e.browser()
	b.ip = "203.0.113.50"
	_, page := b.get("/admin/invite")
	r, body := b.do(http.MethodPost, "/admin/invite", url.Values{"_csrf": {formCSRF(page)}, "token": {tok}, "password": {pw}, "confirm": {pw}}, nil)
	return b, r, body
}

func TestInvites(t *testing.T) {
	f := newFixture(t)
	e := f.e
	ctx := context.Background()
	a := f.browsers["admin-a"]

	// Admins never see or set passwords: no password field when creating users, no hashes shown.
	if page := mustPage(a, "/admin/users"); strings.Contains(page, `name="password"`) || strings.Contains(page, "$argon2id") {
		t.Fatal("users page exposes a password field or hash")
	}
	tok, u := f.invite(a, "new@example.uz", admin.RoleTenantEditor)
	if u.PasswordHash != nil || !u.Require2fa || u.TenantID == nil || *u.TenantID != f.tA.ID {
		t.Fatalf("invited user: %+v", u)
	}
	// pending user cannot sign in
	if r := e.browser().login("new@example.uz", testPassword); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("pending login: %d", r.StatusCode)
	}
	// The link's token arrives in the URL fragment, which the page drops from the address bar; a
	// refusal that leaves the link valid sends the token back in the form, any other does not.
	formToken := func(page string) string {
		m := regexp.MustCompile(`<input type="hidden" name="token" value="([^"]*)" data-invite-token>`).FindStringSubmatch(page)
		if m == nil {
			t.Fatal("invite form without its token field")
		}
		return m[1]
	}
	// CSRF on the invite form (say, the form stood open too long)
	b0 := e.browser()
	if r, body := b0.do(http.MethodPost, "/admin/invite", url.Values{"token": {tok}, "password": {testPassword}, "confirm": {testPassword}}, nil); r.StatusCode != http.StatusForbidden || formToken(body) != tok {
		t.Fatalf("invite without CSRF: %d, token kept: %v", r.StatusCode, formToken(body) == tok)
	}
	bm := e.browser() // its own IP: accept's IP signs in more often below than the limiter allows
	bm.ip = "203.0.113.51"
	for _, bad := range []string{"short", strings.Repeat("A", 42) + "*"} { // a malformed token is never sent back
		_, page := bm.get("/admin/invite")
		r, body := bm.do(http.MethodPost, "/admin/invite", url.Values{"_csrf": {formCSRF(page)}, "token": {bad}, "password": {testPassword}, "confirm": {testPassword}}, nil)
		if r.StatusCode != http.StatusBadRequest || formToken(body) != "" {
			t.Fatalf("malformed token %q: %d, form token %q", bad, r.StatusCode, formToken(body))
		}
	}
	// a weak password does not use up the invite; the next try uses the token from the form
	_, r, body := accept(e, tok, "short")
	if r.StatusCode != http.StatusBadRequest || formToken(body) != tok {
		t.Fatalf("weak password: %d, token kept: %v", r.StatusCode, formToken(body) == tok)
	}
	b, r, _ := accept(e, formToken(body), "a brand new long passphrase")
	if r.StatusCode != http.StatusSeeOther || !strings.HasPrefix(r.Header.Get("Location"), "/admin/account") {
		t.Fatalf("accept: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	// signed in, but 2FA must be enrolled before anything else
	if r, _ := b.get("/admin/videos"); r.StatusCode != http.StatusSeeOther || !strings.Contains(r.Header.Get("Location"), "/admin/account") {
		t.Fatalf("before 2FA: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	// single use; a used token is not sent back
	if _, r, body := accept(e, tok, "another long passphrase!"); r.StatusCode != http.StatusBadRequest || !strings.Contains(body, "invite") || formToken(body) != "" {
		t.Fatalf("reused invite: %d", r.StatusCode)
	}
	// enrol 2FA, then it cannot be turned off (required for invited users)
	_, startPage := b.post("/admin/account/2fa/start", nil)
	key := regexp.MustCompile(`id="totp-key" class="secret">([A-Z2-7 ]+)<`).FindStringSubmatch(startPage)
	if key == nil {
		t.Fatal("no TOTP key shown")
	}
	code, _ := admin.TOTPCode(strings.ReplaceAll(key[1], " ", ""), e.clock.now())
	b.post("/admin/account/2fa/confirm", url.Values{"code": {code}})
	if got, _ := e.q.GetAdmin(ctx, u.ID); !got.TotpEnabled {
		t.Fatal("2FA not enabled")
	}
	if r, _ := b.get("/admin/videos"); r.StatusCode != http.StatusOK {
		t.Fatalf("after 2FA: %d", r.StatusCode)
	}
	b.post("/admin/account/2fa/disable", url.Values{"password": {"a brand new long passphrase"}, "code": {code}})
	if got, _ := e.q.GetAdmin(ctx, u.ID); !got.TotpEnabled {
		t.Fatal("required 2FA could be disabled")
	}

	// expiry: 48 h
	tok2, _ := f.invite(a, "late@example.uz", admin.RoleTenantViewer)
	e.clock.add(48*time.Hour + time.Minute)
	if _, r, _ := accept(e, tok2, "a brand new long passphrase"); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expired invite: %d", r.StatusCode)
	}
	// back to "now": sessions compare the database's last_seen_at with this clock
	e.clock.add(-(48*time.Hour + time.Minute))

	// disabled user: the invite stops working
	tok3, u3 := f.invite(a, "gone@example.uz", admin.RoleTenantViewer)
	a.post("/admin/users/"+u3.ID+"/disable", nil)
	if _, r, _ := accept(e, tok3, "a brand new long passphrase"); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("disabled user's invite: %d", r.StatusCode)
	}
	// a new link replaces the old one
	tok4, u4 := f.invite(a, "again@example.uz", admin.RoleTenantViewer)
	_, page := a.post("/admin/users/"+u4.ID+"/invite", nil)
	m := inviteRe.FindStringSubmatch(page)
	if m == nil || m[1] == tok4 {
		t.Fatal("no new invite link")
	}
	if _, r, _ := accept(e, tok4, "a brand new long passphrase"); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("replaced invite still works: %d", r.StatusCode)
	}
	if _, r, _ := accept(e, m[1], "a brand new long passphrase"); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("new invite: %d", r.StatusCode)
	}
	// garbage tokens
	for _, bad := range []string{"", "x", strings.Repeat("A", 43)} {
		if _, r, _ := accept(e, bad, "a brand new long passphrase"); r.StatusCode != http.StatusBadRequest {
			t.Errorf("token %q: %d", bad, r.StatusCode)
		}
	}
	// the invite was audited with the tenant and the IP
	rows, _ := e.q.ListAudit(ctx, db.ListAuditParams{Lim: 500, TenantID: &f.tA.ID})
	found := false
	for _, row := range rows {
		if row.Action == "invite.accept" && row.Success && row.Ip == "203.0.113.50" {
			found = true
		}
	}
	if !found {
		t.Error("invite.accept not audited with tenant and IP")
	}
}

func TestLastAdminAndSelfProtection(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p := f.browsers["platform"]
	// tenant A has one active tenant_admin (admin-a); a pending one does not count
	_, pending := f.invite(p, "pending-admin@example.uz", admin.RoleTenantAdmin)
	_ = pending
	r, _ := p.post("/admin/users/"+f.adminA.ID+"/role", url.Values{"role": {"tenant_editor"}})
	if !strings.Contains(r.Header.Get("Location"), "err.last_admin") {
		t.Fatalf("demoting the last tenant admin: %s", r.Header.Get("Location"))
	}
	r, _ = p.post("/admin/users/"+f.adminA.ID+"/disable", nil)
	if !strings.Contains(r.Header.Get("Location"), "err.last_admin") {
		t.Fatalf("disabling the last tenant admin: %s", r.Header.Get("Location"))
	}
	if u, _ := f.e.q.GetAdmin(ctx, f.adminA.ID); u.Role != admin.RoleTenantAdmin || u.DisabledAt != nil {
		t.Fatal("last tenant admin changed")
	}
	// self: no own role change, disable or 2FA reset
	a := f.browsers["admin-a"]
	for _, path := range []string{"/role", "/disable", "/reset-2fa"} {
		r, _ := a.post("/admin/users/"+f.adminA.ID+path, url.Values{"role": {"tenant_viewer"}})
		if !strings.Contains(r.Header.Get("Location"), "err.self") {
			t.Errorf("self %s: %s", path, r.Header.Get("Location"))
		}
	}
	// with a second active tenant admin the first may be demoted
	second := f.e.createUser("admin-a2@example.uz", admin.RoleTenantAdmin, &f.tA.ID)
	r, _ = p.post("/admin/users/"+f.adminA.ID+"/role", url.Values{"role": {"tenant_editor"}})
	if !strings.Contains(r.Header.Get("Location"), "ok.saved") {
		t.Fatalf("demote with a second admin: %s", r.Header.Get("Location"))
	}
	p.post("/admin/users/"+f.adminA.ID+"/role", url.Values{"role": {"tenant_admin"}})

	// Concurrency: two tenant admins demote each other at the same time — one must remain.
	b1, b2 := f.e.browser(), f.e.browser()
	b1.login("admin-a@example.uz", testPassword)
	b2.ip = "198.51.100.99"
	b2.login("admin-a2@example.uz", testPassword)
	c1, c2 := formCSRF(mustPage(b1, "/admin/account")), formCSRF(mustPage(b2, "/admin/account"))
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		b1.do(http.MethodPost, "/admin/users/"+second.ID+"/disable", url.Values{"_csrf": {c1}}, nil)
	}()
	go func() {
		defer wg.Done()
		b2.do(http.MethodPost, "/admin/users/"+f.adminA.ID+"/disable", url.Values{"_csrf": {c2}}, nil)
	}()
	wg.Wait()
	active := 0
	for _, id := range []string{f.adminA.ID, second.ID} {
		if u, _ := f.e.q.GetAdmin(ctx, id); u.DisabledAt == nil {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("%d active tenant admins after concurrent disables, want 1", active)
	}

	// Last platform admin: two platform admins disabling each other concurrently.
	p2 := f.e.createAdmin("platform2@example.uz")
	q1, q2 := f.e.browser(), f.e.browser()
	q1.login("platform@example.uz", testPassword)
	q2.ip = "198.51.100.98"
	q2.login("platform2@example.uz", testPassword)
	d1, d2 := formCSRF(mustPage(q1, "/admin/account")), formCSRF(mustPage(q2, "/admin/account"))
	wg.Add(2)
	go func() {
		defer wg.Done()
		q1.do(http.MethodPost, "/admin/users/"+p2.ID+"/disable", url.Values{"_csrf": {d1}}, nil)
	}()
	go func() {
		defer wg.Done()
		q2.do(http.MethodPost, "/admin/users/"+f.platform.ID+"/disable", url.Values{"_csrf": {d2}}, nil)
	}()
	wg.Wait()
	active = 0
	for _, id := range []string{f.platform.ID, p2.ID} {
		if u, _ := f.e.q.GetAdmin(ctx, id); u.DisabledAt == nil {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("%d active platform admins after concurrent disables, want 1", active)
	}
}

func TestUserManagementAndAudit(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.browsers["admin-a"]
	// role change, disable (sessions end), enable, 2FA reset
	if r, _ := a.post("/admin/users/"+f.userA.ID+"/role", url.Values{"role": {"tenant_editor"}}); !strings.Contains(r.Header.Get("Location"), "ok.saved") {
		t.Fatalf("role change: %s", r.Header.Get("Location"))
	}
	ub := f.e.browser()
	ub.ip = "198.51.100.77"
	ub.login("target-a@example.uz", testPassword)
	if r, _ := ub.get("/admin/upload"); r.StatusCode != http.StatusOK { // editor now
		t.Fatalf("new role not effective: %d", r.StatusCode)
	}
	a.post("/admin/users/"+f.userA.ID+"/role", url.Values{"role": {"tenant_viewer"}})
	if r, _ := ub.get("/admin/upload"); r.StatusCode != http.StatusForbidden { // immediately, same session
		t.Fatalf("demotion not effective immediately: %d", r.StatusCode)
	}
	a.post("/admin/users/"+f.userA.ID+"/disable", nil)
	if r, _ := ub.get("/admin/"); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("disabled user still signed in: %d", r.StatusCode)
	}
	if r := f.e.browser().login("target-a@example.uz", testPassword); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled user can sign in: %d", r.StatusCode)
	}
	a.post("/admin/users/"+f.userA.ID+"/enable", nil)
	if r := f.e.browser().login("target-a@example.uz", testPassword); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("re-enabled user cannot sign in: %d", r.StatusCode)
	}
	sec, _ := f.e.sealer.Seal("JBSWY3DPEHPK3PXP", "admin-totp:"+f.userA.ID)
	_ = f.e.q.SetAdminTOTP(ctx, db.SetAdminTOTPParams{ID: f.userA.ID, TotpSecretEnc: sec, TotpEnabled: true})
	a.post("/admin/users/"+f.userA.ID+"/reset-2fa", nil)
	if u, _ := f.e.q.GetAdmin(ctx, f.userA.ID); u.TotpEnabled {
		t.Fatal("2FA not reset")
	}

	// Audit: tenant and IP recorded; tenant admins see only their tenant's entries.
	f.browsers["admin-b"].post("/admin/apikeys", url.Values{"name": {"b-secret-key-name"}})
	rows, _ := f.e.q.ListAudit(ctx, db.ListAuditParams{Lim: 500, TenantID: &f.tA.ID})
	var sawRole bool
	for _, row := range rows {
		if row.Action == "user.role" && row.Success {
			sawRole = row.Ip == "198.51.100.11" && row.TenantID != nil && *row.TenantID == f.tA.ID
		}
	}
	if !sawRole {
		t.Error("user.role not audited with tenant A and the actor's IP")
	}
	// a platform admin acting on tenant A's object is recorded under tenant A
	f.browsers["platform"].post("/admin/videos/"+f.videoA.ID+"/delete", nil)
	rows, _ = f.e.q.ListAudit(ctx, db.ListAuditParams{Lim: 500, TenantID: &f.tA.ID})
	found := false
	for _, row := range rows {
		if row.Action == "video.delete" && row.AdminEmail == "platform@example.uz" && row.Ip == "198.51.100.10" {
			found = true
		}
	}
	if !found {
		t.Error("platform admin's action on tenant A not in A's audit log")
	}
	if _, page := a.get("/admin/audit"); strings.Contains(page, "b-secret-key-name") || strings.Contains(page, "admin-b@example.uz") {
		t.Error("tenant A's audit page shows tenant B's entries")
	}
	if _, page := f.browsers["platform"].get("/admin/audit"); !strings.Contains(page, "admin-b@example.uz") {
		t.Error("platform admin does not see all entries")
	}
	// denied access is audited
	f.browsers["viewer-a"].get("/admin/apikeys")
	rows, _ = f.e.q.ListAudit(ctx, db.ListAuditParams{Lim: 500, TenantID: &f.tA.ID})
	denied := false
	for _, row := range rows {
		if row.Action == "access.denied" && row.AdminEmail == "viewer-a@example.uz" {
			denied = true
		}
	}
	if !denied {
		t.Error("access.denied not audited")
	}
}

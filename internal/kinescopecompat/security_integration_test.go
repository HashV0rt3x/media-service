package kinescopecompat_test

import (
	"context"
	"encoding/hex"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/kinescopecompat"
	"media-service/internal/queue"
	"media-service/internal/ratelimit"
	"media-service/internal/video"
)

func TestAuthAndScopes(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	v := e.readyVideo(a.ID, "Dars", nil)
	tests := []struct {
		name, method, path, token, auth string
		want, code                      int
	}{
		{"no header", "GET", "/v1/videos", "", "", 400, 100101},
		{"not bearer", "GET", "/v1/videos", "", "Basic " + a.token, 401, 100102},
		{"unknown token", "GET", "/v1/videos", "6a8c1f0e-2b3d-4c5e-9f70-8192a3b4c5d6", "", 401, 100102},
		{"api key instead of token", "GET", "/v1/videos", "msk_0123456789ab_" + strings.Repeat("A", 43), "", 401, 100102},
		{"read-only token reads", "GET", "/v1/videos/" + v.ID, a.readOnly, "", 200, 0},
		{"read-only token writes", "PATCH", "/v1/videos/" + v.ID, a.readOnly, "", 403, 100103},
		{"read-only token deletes", "DELETE", "/v1/videos/" + v.ID, a.readOnly, "", 403, 100103},
		{"bearer is case-insensitive", "GET", "/v1/videos", "", "bearer " + strings.ToUpper(a.token), 200, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, _ := http.NewRequestWithContext(context.Background(), tt.method, e.srv.URL+tt.path, strings.NewReader(`{"title":"x"}`))
			switch {
			case tt.auth != "":
				req.Header.Set("Authorization", tt.auth)
			case tt.token != "":
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(res.Body)
			_ = res.Body.Close()
			if res.StatusCode != tt.want {
				t.Fatalf("status %d, want %d: %s", res.StatusCode, tt.want, body)
			}
			if tt.code != 0 {
				r := resp{}
				r.Body = body
				if got := r.errCode(t); got != tt.code {
					t.Fatalf("code %d, want %d", got, tt.code)
				}
				if err := e.spec.ValidateSchema("ErrorEnvelope", body); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	// revoking a token takes effect immediately
	rows, _ := e.q.ListCompatTokens(context.Background(), &a.ID)
	for _, row := range rows {
		_, _ = e.q.RevokeCompatToken(context.Background(), row.ID)
	}
	if r := e.call("GET", "/v1/videos", a.token, nil); r.Status != 401 {
		t.Fatalf("revoked token: %d", r.Status)
	}
}

func TestRateLimits(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	h := kinescopecompat.NewAPI(kinescopecompat.Deps{
		Pool: e.pool, Videos: e.videos, Tracks: e.tracks, Store: e.store, Links: auth.NewSecureLinker(strings.Repeat("s", 32)),
		Sealer: e.sealer, Tokens: auth.NewCompatTokenAuthenticator(e.q), PlayerBaseURL: playerBase, MediaBaseURL: mediaBase,
		TokenLimit: ratelimit.New(0.001, 2), AuthFailLimit: ratelimit.New(0.001, 2),
		ClientIP: func(context.Context) string { return "203.0.113.7" },
	})
	srv := httptest.NewServer(h)
	defer srv.Close()
	get := func(tok string) *http.Response {
		req, _ := http.NewRequestWithContext(context.Background(), "GET", srv.URL+"/v1/projects", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res
	}
	codes := []int{get(a.token).StatusCode, get(a.token).StatusCode}
	third := get(a.token)
	if codes[0] != 200 || codes[1] != 200 || third.StatusCode != 429 || third.Header.Get("Retry-After") == "" {
		t.Fatalf("token limit: %v then %d (Retry-After %q)", codes, third.StatusCode, third.Header.Get("Retry-After"))
	}
	bad := "6a8c1f0e-2b3d-4c5e-9f70-8192a3b4c5d6"
	codes = []int{get(bad).StatusCode, get(bad).StatusCode, get(bad).StatusCode}
	if codes[0] != 401 || codes[1] != 401 || codes[2] != 429 {
		t.Fatalf("auth failure limit: %v", codes)
	}
}

// TestTenantIsolation: tenant B's token aims at every object of tenant A; the answer is always
// 404 / 400404 and nothing of A changes (IDOR).
func TestTenantIsolation(t *testing.T) {
	e := newEnv(t)
	a, b := e.tenant("Alpha"), e.tenant("Bravo")
	ctx := context.Background()
	pr := e.call("POST", "/v1/projects", a.token, map[string]any{"name": "Kurs", "privacy_type": "anywhere", "privacy_domains": []string{}})
	proj := pr.data(t)["id"].(string)
	fold := e.call("POST", "/v1/projects/"+proj+"/folders", a.token, map[string]any{"name": "M1"}).data(t)["id"].(string)
	v := e.readyVideo(a.ID, "A video", &fold)
	_, subs, _ := e.tracks.List(ctx, v.ID)
	posters := e.call("GET", "/v1/videos/"+v.ID+"/posters", a.token, nil).list(t)
	poster := posters[0].(map[string]any)["id"].(string)
	hook := e.call("POST", "/v1/webhooks", a.token, map[string]any{"endpoint": "https://lms.alpha.uz/h", "events": []string{"media.update.status"}}).data(t)["id"].(string)
	doms := e.call("GET", "/v1/privacy-domains", a.token, nil).list(t)
	dom := doms[0].(map[string]any)["id"].(string)
	defA := e.call("GET", "/v1/projects", a.token, nil).list(t)[0].(map[string]any)["id"].(string)
	if _, err := e.q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: "199511994", TenantID: a.ID, VideoID: v.ID, Source: "test"}); err != nil {
		t.Fatal(err)
	}
	vp, sp := "/v1/videos/"+v.ID, "/v1/videos/"+v.ID+"/subtitles/"+subs[0].ID
	routes := []struct{ method, path string }{
		{"GET", "/v1/projects/" + proj}, {"PUT", "/v1/projects/" + proj}, {"DELETE", "/v1/projects/" + proj},
		{"GET", "/v1/projects/" + defA}, {"GET", "/v1/projects/" + proj + "/folders"}, {"POST", "/v1/projects/" + proj + "/folders"},
		{"GET", "/v1/projects/" + proj + "/folders/" + fold}, {"PUT", "/v1/projects/" + proj + "/folders/" + fold},
		{"DELETE", "/v1/projects/" + proj + "/folders/" + fold},
		{"GET", vp}, {"GET", "/v1/videos/199511994"}, {"PATCH", vp}, {"DELETE", vp}, {"PUT", vp + "/move"},
		{"GET", vp + "/subtitles"}, {"POST", vp + "/subtitles"}, {"PATCH", vp + "/subtitles/reorder"},
		{"GET", sp}, {"PATCH", sp}, {"DELETE", sp},
		{"GET", vp + "/posters"}, {"POST", vp + "/posters"}, {"GET", vp + "/posters/" + poster},
		{"DELETE", vp + "/posters/" + poster}, {"POST", vp + "/posters/" + poster + "/active"},
		{"PUT", "/v1/privacy-domains/" + dom}, {"DELETE", "/v1/privacy-domains/" + dom},
		{"PUT", "/v1/webhooks/" + hook}, {"DELETE", "/v1/webhooks/" + hook},
	}
	bodies := map[string]any{"PUT": map[string]any{"name": "hijack", "project_id": proj, "endpoint": "https://evil.example/h", "events": []string{"media.update.status"}, "domain": "evil.example"},
		"PATCH": map[string]any{"title": "hijack"}, "POST": map[string]any{"name": "hijack", "from_time": 1}}
	for _, rt := range routes {
		r := e.call(rt.method, rt.path, b.token, bodies[rt.method])
		if rt.path == vp+"/subtitles/reorder" {
			r = e.call(rt.method, rt.path, b.token, []string{subs[0].ID})
		}
		if r.Status != 404 || r.errCode(t) != 400404 {
			t.Errorf("B %s %s: %d %s", rt.method, rt.path, r.Status, r.Body)
		}
	}
	// B's lists show none of A's objects; B cannot move its video into A's folder
	for _, p := range []string{"/v1/videos", "/v1/projects", "/v1/webhooks", "/v1/privacy-domains", "/v1/videos?project_id=" + proj} {
		r := e.call("GET", p, b.token, nil)
		if strings.Contains(string(r.Body), v.ID) || strings.Contains(string(r.Body), proj) || strings.Contains(string(r.Body), hook) || strings.Contains(string(r.Body), "lms.alpha.uz") {
			t.Errorf("B list %s shows A's data: %s", p, r.Body)
		}
	}
	vb := e.readyVideo(b.ID, "B video", nil)
	if r := e.call("PUT", "/v1/videos/"+vb.ID+"/move", b.token, map[string]any{"folder_id": fold}); r.Status != 400 {
		t.Errorf("move into A's folder: %d %s", r.Status, r.Body)
	}
	// nothing of A changed
	if got, _ := e.videos.GetAny(ctx, v.ID); got.Title != "A video" || got.DeletedAt != nil || got.FolderID == nil || *got.FolderID != fold {
		t.Errorf("A's video changed: %+v", got)
	}
	if r := e.call("GET", "/v1/projects/"+proj, a.token, nil); r.data(t)["name"] != "Kurs" {
		t.Errorf("A's project changed: %s", r.Body)
	}
	if r := e.call("GET", "/v1/webhooks", a.token, nil); !strings.Contains(string(r.Body), "lms.alpha.uz") {
		t.Errorf("A's webhook changed: %s", r.Body)
	}
}

// TestStatusMapping: contract §7.1 in both compat_strict_done modes (decision D2), in the video
// object, the list filter and the progress value.
func TestStatusMapping(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	ctx := context.Background()
	expired := video.ReasonUploadExpired
	vs := map[string]db.Video{
		"created":    e.stateVideo(a.ID, "c", "created", false, nil),
		"uploading":  e.stateVideo(a.ID, "u", "uploading", false, nil),
		"uploaded":   e.stateVideo(a.ID, "d", "uploaded", false, nil),
		"processing": e.stateVideo(a.ID, "p", "processing", false, nil),
		"partial":    e.stateVideo(a.ID, "r1", "ready", true, nil),
		"ready":      e.stateVideo(a.ID, "r2", "ready", false, nil),
		"failed":     e.stateVideo(a.ID, "f", "failed", false, strPtr("transcoding failed: bad input")),
		"expired":    e.stateVideo(a.ID, "x", "failed", false, &expired),
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO renditions (video_id, name, width, height, bitrate_bps, codecs, status)
		VALUES ($1, '360p', 640, 360, 1, 'avc1', 'ready'), ($1, '720p', 1280, 720, 1, 'avc1', 'processing')`, vs["partial"].ID); err != nil {
		t.Fatal(err)
	}
	want := map[bool]map[string]string{
		false: {"created": "pending", "uploading": "uploading", "uploaded": "pre-processing", "processing": "processing",
			"partial": "done", "ready": "done", "failed": "error", "expired": "aborted"},
		true: {"created": "pending", "uploading": "uploading", "uploaded": "pre-processing", "processing": "processing",
			"partial": "processing", "ready": "done", "failed": "error", "expired": "aborted"},
	}
	for _, strict := range []bool{false, true} {
		if _, err := e.q.SetTenantCompat(ctx, db.SetTenantCompatParams{ID: a.ID, CompatStrictDone: strict}); err != nil {
			t.Fatal(err)
		}
		for name, v := range vs {
			r := e.call("GET", "/v1/videos/"+v.ID, a.token, nil)
			e.check("getVideo", map[string]string{"video_id": v.ID}, r, 200)
			if got := r.data(t)["status"]; got != want[strict][name] {
				t.Errorf("strict=%v %s: %v, want %s", strict, name, got, want[strict][name])
			}
			if name == "partial" {
				if p := r.data(t)["progress"].(float64); p != 50 {
					t.Errorf("partial progress %v, want 50", p)
				}
			}
		}
		for _, k := range []string{"pending", "uploading", "pre-processing", "processing", "done", "error", "aborted"} {
			r := e.call("GET", "/v1/videos?per_page=100&status[]="+k, a.token, nil)
			var got []string
			for _, x := range r.list(t) {
				got = append(got, x.(map[string]any)["status"].(string))
			}
			n := 0
			for _, w := range want[strict] {
				if w == k {
					n++
				}
			}
			if len(got) != n {
				t.Errorf("strict=%v filter %s: %d videos, want %d", strict, k, len(got), n)
			}
			for _, g := range got {
				if g != k {
					t.Errorf("strict=%v filter %s returned a %s video", strict, k, g)
				}
			}
		}
	}
}

func strPtr(s string) *string { return &s }

// TestHLSLinkModes: decision D6 / contract §7.2.
func TestHLSLinkModes(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	v := e.readyVideo(a.ID, "Dars", nil)
	pending := e.stateVideo(a.ID, "p", "processing", false, nil)
	link := func(id string) string {
		return e.call("GET", "/v1/videos/"+id, a.token, nil).data(t)["hls_link"].(string)
	}
	signed := link(v.ID)
	if !strings.HasPrefix(signed, mediaBase+"/hls/") || !strings.HasSuffix(signed, "/"+v.ID+"/master.m3u8") {
		t.Fatalf("default hls_link %q", signed)
	}
	if l := link(pending.ID); l != "" {
		t.Fatalf("not playable video has hls_link %q", l)
	}
	if _, err := e.q.SetTenantCompat(context.Background(), db.SetTenantCompatParams{ID: a.ID, CompatStableHlsLink: true}); err != nil {
		t.Fatal(err)
	}
	if l := link(v.ID); l != playerBase+"/"+v.ID+"/master.m3u8" {
		t.Fatalf("stable hls_link %q", l)
	}
}

// TestIdentifierForms: contract §5 — dashed, undashed, base58 and imported aliases.
func TestIdentifierForms(t *testing.T) {
	e := newEnv(t)
	a, b := e.tenant("Alpha"), e.tenant("Bravo")
	v := e.readyVideo(a.ID, "Dars", nil)
	ctx := context.Background()
	if _, err := e.q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: "199511994", TenantID: a.ID, VideoID: v.ID, Source: "kinescope"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: "3kAyiWTAZQKKZxg1GfjKvS", TenantID: a.ID, VideoID: v.ID, Source: "kinescope"}); err != nil {
		t.Fatal(err)
	}
	forms := map[string]int{
		v.ID:                                  200,
		strings.ToUpper(v.ID):                 200,
		strings.ReplaceAll(v.ID, "-", ""):     200,
		encodeBase58UUID(v.ID):                200,
		"199511994":                           200,
		"3kAyiWTAZQKKZxg1GfjKvS":              200,
		"299511994":                           404,
		"not-an-id":                           400,
		"0OIl0OIl0OIl0OIl0OIl0O":              400, // non-base58 characters → 400302
		"00000000-0000-4000-8000-00000000000": 400,
	}
	for id, want := range forms {
		r := e.call("GET", "/v1/videos/"+id, a.token, nil)
		if r.Status != want {
			t.Errorf("%q: %d, want %d (%s)", id, r.Status, want, r.Body)
		}
		if want == 200 && r.data(t)["id"] != v.ID {
			t.Errorf("%q resolved to %v", id, r.data(t)["id"])
		}
	}
	if r := e.call("GET", "/v1/videos/0OIl0OIl0OIl0OIl0OIl0O", a.token, nil); r.errCode(t) != 400302 {
		t.Errorf("non-base58: %s", r.Body)
	}
	if r := e.call("GET", "/v1/videos/not-an-id", a.token, nil); r.errCode(t) != 400301 {
		t.Errorf("unparseable: %s", r.Body)
	}
	// another tenant's alias is "not found"
	if r := e.call("GET", "/v1/videos/199511994", b.token, nil); r.Status != 404 {
		t.Errorf("B via A's alias: %d", r.Status)
	}
	if r := e.call("GET", "/v1/videos/"+v.ID, a.token, nil); r.data(t)["short_id"].(float64) != 199511994 {
		t.Errorf("short_id: %s", r.Body)
	}
}

var _ kinescopecompat.PosterJobs = (*queue.River)(nil)

// encodeBase58UUID is the inverse of decodeBase58UUID (22 characters, zero-padded with '1').
func encodeBase58UUID(id string) string {
	raw, err := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
	if err != nil || len(raw) != 16 {
		return ""
	}
	n := new(big.Int).SetBytes(raw)
	b58, mod := big.NewInt(58), new(big.Int)
	out := make([]byte, 0, 22)
	for n.Sign() > 0 {
		n.DivMod(n, b58, mod)
		out = append(out, b58Alphabet[mod.Int64()])
	}
	for len(out) < 22 {
		out = append(out, '1')
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

const b58Alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

package kinescopecompat_test

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"media-service/internal/auth"
	"media-service/internal/db"
)

// request kinds of the D7/D8 matrix, as a browser sends them
var requestKinds = []struct {
	name string
	hdr  map[string]string
}{
	{"direct", map[string]string{"Sec-Fetch-Dest": "document", "Sec-Fetch-Mode": "navigate"}},
	{"iframe on allowed domain", map[string]string{"Sec-Fetch-Dest": "iframe", "Referer": "https://lms.allowed.uz/lesson/1"}},
	{"iframe on allowed sub-domain (wildcard)", map[string]string{"Sec-Fetch-Dest": "iframe", "Referer": "https://kurs.school.uz/x"}},
	{"iframe on another domain", map[string]string{"Sec-Fetch-Dest": "iframe", "Referer": "https://evil.example/"}},
	{"iframe without referer", map[string]string{"Sec-Fetch-Dest": "iframe"}},
	{"no fetch metadata, allowed referer", map[string]string{"Referer": "https://lms.allowed.uz/"}},
	{"direct with allowed referer (link click)", map[string]string{"Sec-Fetch-Dest": "document", "Referer": "https://lms.allowed.uz/"}},
}

var frameAncRe = regexp.MustCompile(`frame-ancestors ([^;]*)`)

// TestTokenlessMatrix: compat_tokenless_embed on/off × privacy anywhere/domains/nowhere × every
// request kind, on /embed/<id> and /<id>; a valid signed token always works with native rules.
func TestTokenlessMatrix(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	ctx := context.Background()
	mk := func(title, privacy string, domains ...string) db.Video {
		v := e.readyVideo(a.ID, title, nil)
		pt := privacy
		if _, err := e.pool.Exec(ctx, `UPDATE videos SET privacy_type = $2, privacy_domains = $3 WHERE id = $1`, v.ID, pt, append([]string{}, domains...)); err != nil {
			t.Fatal(err)
		}
		return v
	}
	vids := map[string]db.Video{
		"anywhere": mk("ochiq", "anywhere"),
		"domains":  mk("domenli", "custom", "lms.allowed.uz", "*.school.uz"),
		"nowhere":  mk("yopiq", "nowhere"),
	}
	allowedOnDomains := map[string]bool{"iframe on allowed domain": true, "iframe on allowed sub-domain (wildcard)": true, "no fetch metadata, allowed referer": true}
	for _, on := range []bool{false, true} {
		if _, err := e.q.SetTenantCompat(ctx, db.SetTenantCompatParams{ID: a.ID, CompatTokenlessEmbed: on}); err != nil {
			t.Fatal(err)
		}
		for privacy, v := range vids {
			for _, k := range requestKinds {
				want := http.StatusForbidden
				switch {
				case !on:
				case privacy == "anywhere":
					want = http.StatusOK
				case privacy == "domains" && allowedOnDomains[k.name]:
					want = http.StatusOK
				}
				for _, path := range []string{"/embed/" + v.ID, "/" + v.ID} {
					r := e.callURL("GET", e.player.URL+path, "", nil, k.hdr)
					opID := map[bool]string{true: "embedPage", false: "playPage"}[strings.HasPrefix(path, "/embed/")]
					e.op(opID, map[string]string{"video_id": v.ID}, r, want)
					if r.Status != want {
						t.Errorf("switch=%v privacy=%s %s %s: %d, want %d", on, privacy, k.name, path, r.Status, want)
						continue
					}
					if want != http.StatusOK {
						continue
					}
					fa := frameAncRe.FindStringSubmatch(r.Header.Get("Content-Security-Policy"))
					wantFA := map[string]string{"anywhere": "*", "domains": "lms.allowed.uz *.school.uz"}[privacy]
					if len(fa) != 2 || fa[1] != wantFA {
						t.Errorf("%s: frame-ancestors %q, want %q", privacy, fa, wantFA)
					}
					if !strings.Contains(string(r.Body), `data-viewer="Alpha"`) || strings.Contains(string(r.Body), `data-token="v`) {
						t.Errorf("token-less page must show the tenant watermark and no token: %s", r.Body)
					}
				}
			}
		}
		// a valid signed token plays with native rules (tenant domains), whatever the switch says
		for privacy, v := range vids {
			tok, _, err := e.signer.Sign(auth.KindEmbed, auth.Claims{VideoID: v.ID, TenantID: a.ID, ViewerID: "talaba-7"}, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			r := e.callURL("GET", e.player.URL+"/embed/"+v.ID+"?token="+tok, "", nil, requestKinds[0].hdr)
			if r.Status != 200 || !strings.Contains(string(r.Body), `data-viewer="talaba-7"`) ||
				frameAncRe.FindStringSubmatch(r.Header.Get("Content-Security-Policy"))[1] != "lms.alpha.uz" {
				t.Errorf("switch=%v %s with token: %d %s", on, privacy, r.Status, r.Header.Get("Content-Security-Policy"))
			}
			other := e.readyVideo(a.ID, "boshqa", nil)
			if r := e.callURL("GET", e.player.URL+"/embed/"+other.ID+"?token="+tok, "", nil, nil); r.Status != 403 {
				t.Errorf("token of another video: %d", r.Status)
			}
		}
	}
}

func TestPlayerPageDetails(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	ctx := context.Background()
	if _, err := e.q.SetTenantCompat(ctx, db.SetTenantCompatParams{ID: a.ID, CompatTokenlessEmbed: true}); err != nil {
		t.Fatal(err)
	}
	v := e.readyVideo(a.ID, "Dars <1>", nil)
	if _, err := e.q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: "199511994", TenantID: a.ID, VideoID: v.ID, Source: "kinescope"}); err != nil {
		t.Fatal(err)
	}
	r := e.callURL("GET", e.player.URL+"/embed/199511994?autoplay=1&muted&t=5&seek=60&duration=30&quality=720p&texttrack=uz&no_poster=1&watermark=Talaba&title=1&enableIframeApi&bogus=1", "", nil, nil)
	if r.Status != 200 {
		t.Fatalf("alias page: %d %s", r.Status, r.Body)
	}
	body := string(r.Body)
	m := regexp.MustCompile(`data-compat="([^"]*)"`).FindStringSubmatch(body)
	var cfg map[string]any
	if m == nil || json.Unmarshal([]byte(html.UnescapeString(m[1])), &cfg) != nil {
		t.Fatalf("data-compat: %v", m)
	}
	for k, want := range map[string]any{"autoplay": true, "muted": true, "t": 5.0, "seek": 60.0, "duration": 30.0, "quality": "720",
		"texttrack": "uz", "title": true, "api": true, "origins": "*", "videoId": v.ID} {
		if cfg[k] != want {
			t.Errorf("config %s = %v, want %v", k, cfg[k], want)
		}
	}
	if _, ok := cfg["bogus"]; ok || !strings.Contains(body, `data-viewer="Talaba"`) || !strings.Contains(body, `data-poster=""`) ||
		!strings.Contains(body, "Dars &lt;1&gt;") || !strings.Contains(body, "/embed/assets/compat-player.js") {
		t.Errorf("page: %s", body)
	}
	if r.Header.Get("Cache-Control") != "no-store" || !strings.Contains(r.Header.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Errorf("headers: %v", r.Header)
	}
	// poster shown by default; processing video → 409; unknown → 404
	if r := e.callURL("GET", e.player.URL+"/"+v.ID, "", nil, nil); !strings.Contains(string(r.Body), `data-poster="/hls/`) {
		t.Errorf("poster missing: %s", r.Body)
	}
	p := e.stateVideo(a.ID, "p", "processing", false, nil)
	e.op("embedPage", map[string]string{"video_id": p.ID}, e.callURL("GET", e.player.URL+"/embed/"+p.ID, "", nil, nil), 409)
	e.op("playPage", map[string]string{"video_id": "x"}, e.callURL("GET", e.player.URL+"/6a8c1f0e-2b3d-4c5e-9f70-8192a3b4c5d6", "", nil, nil), 404)
	// static files and the IFrame API script
	r = e.callURL("GET", e.player.URL+"/latest/iframe.player.js?auto", "", nil, nil)
	e.op("iframeAPIScript", nil, r, 200)
	if !strings.Contains(string(r.Body), "onKinescopeIframeAPIReady") || strings.Contains(strings.ToLower(string(r.Body)), "copyright kinescope") {
		t.Error("iframe api script")
	}
	if r := e.callURL("GET", e.player.URL+"/embed/assets/compat-player.js", "", nil, nil); r.Status != 200 {
		t.Errorf("asset: %d", r.Status)
	}
}

func TestStableLinkAndPosters(t *testing.T) {
	e := newEnv(t)
	a := e.tenant("Alpha")
	ctx := context.Background()
	v := e.readyVideo(a.ID, "Dars", nil)
	custom := e.readyVideo(a.ID, "Domenli", nil)
	if _, err := e.pool.Exec(ctx, `UPDATE videos SET privacy_type = 'custom', privacy_domains = '{lms.allowed.uz}' WHERE id = $1`, custom.ID); err != nil {
		t.Fatal(err)
	}
	hlsP, posterP := map[string]string{"video_id": v.ID}, map[string]string{"video_id": v.ID}
	// settings off: nothing
	e.op("stableHLSLink", hlsP, e.callURL("GET", e.player.URL+"/"+v.ID+"/master.m3u8", "", nil, nil), 404)
	e.op("posterJPEG", posterP, e.callURL("GET", e.player.URL+"/"+v.ID+"/poster.jpg", "", nil, nil), 404)
	if _, err := e.q.SetTenantCompat(ctx, db.SetTenantCompatParams{ID: a.ID, CompatStableHlsLink: true, CompatTokenlessEmbed: true}); err != nil {
		t.Fatal(err)
	}
	r := e.callURL("GET", e.player.URL+"/"+v.ID+"/master.m3u8", "", nil, nil)
	e.op("stableHLSLink", hlsP, r, 302)
	if loc := r.Header.Get("Location"); !strings.HasPrefix(loc, mediaBase+"/hls/") || !strings.HasSuffix(loc, v.ID+"/master.m3u8") {
		t.Errorf("Location %q", loc)
	}
	cases := []struct {
		hdr  map[string]string
		want int
	}{
		{nil, 302}, // native apps send neither Origin nor Referer
		{map[string]string{"Origin": "https://lms.allowed.uz"}, 302},
		{map[string]string{"Referer": "https://evil.example/page"}, 403},
		{map[string]string{"Origin": "https://evil.example"}, 403},
	}
	for _, c := range cases {
		e.op("stableHLSLink", map[string]string{"video_id": custom.ID}, e.callURL("GET", e.player.URL+"/"+custom.ID+"/master.m3u8", "", nil, c.hdr), c.want)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE videos SET privacy_type = 'nowhere' WHERE id = $1`, custom.ID); err != nil {
		t.Fatal(err)
	}
	e.op("stableHLSLink", map[string]string{"video_id": custom.ID}, e.callURL("GET", e.player.URL+"/"+custom.ID+"/master.m3u8", "", nil, nil), 403)
	// posters: one JPEG behind every documented name
	for _, x := range []struct{ op, path string }{
		{"posterJPEG", "/poster.jpg"}, {"posterWebP", "/poster.webp"}, {"posterSized", "/poster/md.jpg"}, {"posterSized", "/poster/xs.webp"},
	} {
		r := e.callURL("GET", e.player.URL+"/"+v.ID+x.path, "", nil, nil)
		e.op(x.op, map[string]string{"video_id": v.ID, "size_file": strings.TrimPrefix(x.path, "/poster/")}, r, 302)
		if !strings.HasSuffix(r.Header.Get("Location"), "/poster.jpg") {
			t.Errorf("%s → %q", x.path, r.Header.Get("Location"))
		}
	}
	e.op("posterSized", map[string]string{"video_id": v.ID, "size_file": "huge.png"}, e.callURL("GET", e.player.URL+"/"+v.ID+"/poster/huge.png", "", nil, nil), 404)
}

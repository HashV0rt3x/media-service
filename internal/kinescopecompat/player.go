package kinescopecompat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/logx"
	"media-service/internal/playlink"
	"media-service/internal/tenant"
	playerassets "media-service/web/embed"
)

// The player host (contract §12, decisions D6–D8): /embed/<id> and /<id> pages, the IFrame API
// script, poster URLs and the stable hls_link.
//
// Who may watch without a signed token (D7, D8):
//   - tenant switch compat_tokenless_embed OFF: nothing plays without a valid ?token= (our
//     signed embed token, as on the native embed page);
//   - ON, effective privacy "anywhere": the page plays directly and inside any page;
//   - ON, privacy "custom" with domains: only inside an iframe on one of those domains —
//     Sec-Fetch-Dest must not say otherwise, the Referer host must be on the list, and the
//     browser enforces CSP frame-ancestors with the same list; never directly;
//   - ON, "nowhere" (or "custom" without domains): never without a token.
// Media URLs are always signed and short-lived; there is no viewer identity without a token, so
// the moving watermark shows the tenant's name (or the documented `watermark` parameter).

type player struct {
	*api
	signer    *auth.Signer
	public    func(http.Handler) http.Handler
	pageLinks *playlink.Minter
}

// NewPlayer returns the handler for COMPAT_PLAYER_HOST (and COMPAT_PLAYER_SCRIPT_HOST).
func NewPlayer(d Deps) http.Handler {
	a := newAPI(d)
	p := &player{api: a, signer: d.Signer, pageLinks: d.PageLinks}
	if p.pageLinks == nil {
		p.pageLinks = playlink.New(playlink.Config{Links: d.Links, Now: d.Now})
	}
	limit := d.PublicLimit
	p.public = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit != nil {
				if ok, wait := limit.Allow("compat-player:" + a.clientIP(r.Context())); !ok {
					retryAfter(w, wait)
					http.Error(w, "too many requests", http.StatusTooManyRequests)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
	r := chi.NewRouter()
	r.NotFound(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	r.Get("/embed/assets/{file}", assets)
	r.Get("/latest/iframe.player.js", iframeAPIScript)
	r.Group(func(r chi.Router) {
		r.Use(p.public)
		r.Get("/embed/{video_id}", p.page)
		r.Get("/{video_id}", p.page)
		r.Get("/{video_id}/master.m3u8", p.stableHLS)
		r.Get("/{video_id}/poster.jpg", p.poster)
		r.Get("/{video_id}/poster.webp", p.poster)
		r.Get("/{video_id}/poster/{size_file}", p.poster)
		r.Post("/embed/{video_id}/refresh", p.refresh)
		r.Post("/embed/{video_id}/event", p.event)
	})
	return r
}

func assets(w http.ResponseWriter, r *http.Request) {
	name := path.Base(chi.URLParam(r, "file"))
	switch path.Ext(name) {
	case ".js", ".css":
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // URLs carry ?v=<hash>
	w.Header().Set("X-Content-Type-Options", "nosniff")
	r2 := r.Clone(r.Context())
	r2.URL.Path = "/" + name
	http.FileServerFS(playerassets.Static).ServeHTTP(w, r2)
}

func iframeAPIScript(w http.ResponseWriter, _ *http.Request) {
	b, err := playerassets.IframeAPI()
	if err != nil {
		http.Error(w, "unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300") // "latest": short cache
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_, _ = w.Write(b)
}

// ---- gate ---------------------------------------------------------------------------------

// domainAllowed matches a host ("name" or "name:port") against privacy domains: "a.uz" is the
// name a.uz on any port, "a.uz:8443" only that port, "*.a.uz" any sub-domain of a.uz.
func domainAllowed(host string, domains []string) bool {
	host = strings.ToLower(host)
	name := host
	if h, _, ok := strings.Cut(host, ":"); ok {
		name = h
	}
	for _, d := range domains {
		d = strings.ToLower(d)
		switch {
		case strings.HasPrefix(d, "*."):
			base := d[2:]
			if strings.HasSuffix(name, "."+base) {
				return true
			}
		case strings.Contains(d, ":"):
			if host == d {
				return true
			}
		case name == d:
			return true
		}
	}
	return false
}

func refererHost(r *http.Request) string {
	for _, h := range []string{"Origin", "Referer"} {
		if v := r.Header.Get(h); v != "" && v != "null" {
			if u, err := url.Parse(v); err == nil && u.Host != "" {
				return u.Host
			}
		}
	}
	return ""
}

// framedFrom reports whether a page request comes from an iframe on one of domains.
func framedFrom(r *http.Request, domains []string) bool {
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "iframe" {
		return false // a top-level navigation (direct link), an <img>, a fetch…
	}
	ref := r.Header.Get("Referer")
	if ref == "" {
		return false // cannot verify the embedding page
	}
	u, err := url.Parse(ref)
	return err == nil && u.Host != "" && domainAllowed(u.Host, domains)
}

type access struct {
	v          db.Video
	t          db.Tenant
	privacy    string
	domains    []string
	viewer     string    // from a signed token
	token      string    // the signed token, if any
	expires    time.Time // the page's end: no media link outlives it
	issued     time.Time // token-less: when the page was served
	frameAnc   string
	tokenless  bool
	reason     string // when refused
	statusCode int
}

// resolve loads a video for the player host and decides the privacy that applies.
func (p *player) resolve(ctx context.Context, raw string) (db.Video, db.Tenant, string, []string, error) {
	id, err := p.resolveVideoID(ctx, raw)
	if err != nil {
		return db.Video{}, db.Tenant{}, "", nil, err
	}
	v, err := p.videos.GetAny(ctx, id)
	if err != nil || v.DeletedAt != nil {
		return v, db.Tenant{}, "", nil, errNotFound()
	}
	t, err := p.q.GetTenant(ctx, v.TenantID)
	if err != nil {
		return v, t, "", nil, err
	}
	f, err := p.loadForest(ctx, t)
	if err != nil {
		return v, t, "", nil, err
	}
	project, _ := f.place(v.FolderID)
	privacy, domains := f.projectPrivacy(project)
	if v.PrivacyType != nil {
		privacy, domains = *v.PrivacyType, nonNil(v.PrivacyDomains)
	}
	return v, t, privacy, domains, nil
}

// pageAccess applies the gate to a player page request.
func (p *player) pageAccess(r *http.Request) access {
	v, t, privacy, domains, err := p.resolve(r.Context(), chi.URLParam(r, "video_id"))
	if err != nil {
		var ae *apiError
		if !errors.As(err, &ae) {
			logx.From(r.Context()).Error("compat player: load video", "err", err)
			return access{statusCode: http.StatusInternalServerError, reason: "Something went wrong."}
		}
		return access{statusCode: http.StatusNotFound, reason: "This video is not available."}
	}
	a := access{v: v, t: t, privacy: privacy, domains: domains}
	if tok := r.URL.Query().Get("token"); tok != "" {
		claims, err := p.signer.Verify(auth.KindEmbed, tok)
		if err != nil || claims.VideoID != v.ID || claims.TenantID != v.TenantID {
			a.statusCode, a.reason = http.StatusForbidden, "This video link is invalid or has expired."
			return a
		}
		a.viewer, a.token, a.expires = claims.ViewerID, tok, claims.ExpiresAt()
		a.frameAnc = tenant.FrameAncestors(t.AllowedDomains)
		return a
	}
	if !t.CompatTokenlessEmbed {
		a.statusCode, a.reason = http.StatusForbidden, "This video can only be played with a signed link."
		return a
	}
	a.tokenless, a.issued = true, p.now()
	a.expires = p.pageEnd(a.issued)
	switch {
	case privacy == "anywhere":
		a.frameAnc = "frame-ancestors *"
	case privacy == "custom" && len(domains) > 0:
		if !framedFrom(r, domains) {
			a.statusCode, a.reason = http.StatusForbidden, "This video can only be played on the websites it is published on."
			return a
		}
		a.frameAnc = tenant.FrameAncestors(domains)
	default:
		a.statusCode, a.reason = http.StatusForbidden, "This video is private."
	}
	return a
}

// ---- page ---------------------------------------------------------------------------------

// pageCSP is the native embed CSP; frame-ancestors is appended per request.
const pageCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"media-src 'self' blob: data:; connect-src 'self'; worker-src 'self' blob:; base-uri 'none'; form-action 'none'; "

type compatPage struct {
	Title, Subtitle, AssetVersion, HLSURL, PosterURL, Watermark, VideoID, Token, QoEURL, Compat string
	Transparent                                                                                 bool
	// Link refresh (Phase 18): the player renews its short-lived link before ExpiresIn seconds
	// with its embed token or, token-less, with Page.
	RefreshURL, EventURL, Page string
	ExpiresIn                  int
}

func (p *player) errorPage(w http.ResponseWriter, status int, msg string) {
	h := w.Header()
	h.Set("Content-Security-Policy", pageCSP+"frame-ancestors *") // the message may be shown in any frame
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	var buf bytes.Buffer
	_ = playerassets.Templates.ExecuteTemplate(&buf, "error.html", struct{ Title, AssetVersion, Message string }{"Video unavailable", playerassets.Version, msg})
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// boolParam reads a documented boolean query parameter: true|false|1|0, a bare ?name is true.
func boolParam(q url.Values, name string) (bool, bool) {
	vs, ok := q[name]
	if !ok {
		return false, false
	}
	switch strings.ToLower(vs[0]) {
	case "", "1", "true":
		return true, true
	case "0", "false":
		return false, true
	}
	return false, false
}

func numParam(q url.Values, name string) float64 {
	f, err := strconv.ParseFloat(q.Get(name), 64)
	if err != nil || f < 0 || f > 1e7 {
		return 0
	}
	return f
}

// compatConfig turns the documented query parameters (contract §12.2) into the player config.
func compatConfig(q url.Values, a access) map[string]any {
	c := map[string]any{"videoId": a.v.ID}
	for _, n := range []string{"autoplay", "autopause", "muted", "loop", "playsinline", "preload", "background",
		"controls", "title", "keyboard", "speedbtn", "dnt", "autofocus", "notifications"} {
		if b, ok := boolParam(q, n); ok {
			c[n] = b
		}
	}
	for _, n := range []string{"t", "seek", "duration"} {
		if f := numParam(q, n); f > 0 {
			c[n] = f
		}
	}
	if s := q.Get("quality"); s == "auto" || (s != "" && strings.Trim(s, "0123456789p") == "") {
		c["quality"] = strings.TrimSuffix(s, "p")
	}
	if s := q.Get("audiotrack"); len(s) >= 2 && len(s) <= 3 {
		c["audiotrack"] = strings.ToLower(s)
	}
	if s, ok := q["texttrack"]; ok {
		switch strings.ToLower(s[0]) {
		case "", "1", "true":
			c["texttrack"] = true
		case "0", "false":
		default:
			if len(s[0]) <= 3 {
				c["texttrack"] = strings.ToLower(s[0])
			}
		}
	}
	if b, _ := boolParam(q, "enableIframeApi"); b {
		c["api"] = true
		if a.tokenless && a.privacy == "anywhere" {
			c["origins"] = "*"
		} else if a.tokenless {
			c["origins"] = a.domains
		} else {
			c["origins"] = a.t.AllowedDomains
		}
	}
	return c
}

func (p *player) page(w http.ResponseWriter, r *http.Request) {
	a := p.pageAccess(r)
	if a.statusCode != 0 {
		logx.From(r.Context()).Info("compat player refused", "video_id", a.v.ID, "status", a.statusCode,
			"referer_host", refererHost(r), "sec_fetch_dest", r.Header.Get("Sec-Fetch-Dest"))
		p.errorPage(w, a.statusCode, a.reason)
		return
	}
	if !playable(a.v) {
		p.errorPage(w, http.StatusConflict, "This video is still being processed. Please try again shortly.")
		return
	}
	q := r.URL.Query()
	// The page runs our player: its short-lived links follow the tenant's origin lock (ADR 0018),
	// unlike the API's links and the redirects below, which other players use. The player renews
	// them with its token or, token-less, with the page token.
	link := p.pageLinks.Mint(a.v.ID, a.t.HlsOriginLock, a.expires)
	prefix := link.Prefix
	page := compatPage{Title: titleOr(a.v.Title), Subtitle: a.v.Subtitle, AssetVersion: playerassets.Version,
		HLSURL: prefix + "/master.m3u8", VideoID: a.v.ID, ExpiresIn: link.ExpiresIn,
		RefreshURL: "/embed/" + a.v.ID + "/refresh", EventURL: "/embed/" + a.v.ID + "/event"}
	if a.tokenless {
		pageTok, err := p.signPage(a.v, a.issued)
		if err != nil {
			logx.From(r.Context()).Error("compat player: sign page token", "err", err)
			p.errorPage(w, http.StatusInternalServerError, "Something went wrong.")
			return
		}
		page.Page = pageTok
	}
	if b, _ := boolParam(q, "transparent"); b {
		page.Transparent = true
	}
	if a.tokenless {
		// no viewer identity: the moving watermark shows the tenant (or the documented parameter)
		page.Watermark = a.t.Name
		if wm := strings.TrimSpace(q.Get("watermark")); wm != "" {
			page.Watermark = truncateRunes(wm, 100)
		}
	} else {
		page.Watermark, page.Token, page.QoEURL = a.viewer, a.token, "/v1/qoe"
	}
	if b, _ := boolParam(q, "no_poster"); !b {
		if ap, err := p.q.CompatActivePostersByVideos(r.Context(), []string{a.v.ID}); err == nil && len(ap) == 1 && ap[0].Status == "done" {
			file := "poster.jpg"
			if ap[0].StorageKey != nil {
				file = "posters/" + ap[0].ID + ".jpg"
			}
			page.PosterURL = prefix + "/" + file
		}
	}
	cfg, _ := json.Marshal(compatConfig(q, a))
	page.Compat = string(cfg)
	var buf bytes.Buffer
	if err := playerassets.Templates.ExecuteTemplate(&buf, "compat.html", page); err != nil {
		logx.From(r.Context()).Error("render compat page", "err", err)
		p.errorPage(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", pageCSP+a.frameAnc)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	if a.tokenless {
		logx.From(r.Context()).Info("compat player token-less view", "video_id", a.v.ID, "tenant_id", a.t.ID,
			"privacy", a.privacy, "referer_host", refererHost(r))
	}
	_, _ = w.Write(buf.Bytes())
}

func titleOr(t string) string {
	if strings.TrimSpace(t) == "" {
		return "Video"
	}
	return t
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// ---- stable hls_link and posters ------------------------------------------------------------

// linkAccess applies the rules for media redirects (contract §7.2): the video is playable and not
// "nowhere"; with a domain list, a request that names its page (Origin/Referer) must come from one
// of the domains (requests without either — native apps — are allowed).
func linkAccess(v db.Video, privacy string, domains []string, r *http.Request) (int, string) {
	if !playable(v) {
		return http.StatusNotFound, "not playable"
	}
	switch privacy {
	case "anywhere":
		return 0, ""
	case "custom":
		if len(domains) == 0 {
			return http.StatusForbidden, "private"
		}
		if host := refererHost(r); host != "" && !domainAllowed(host, domains) {
			return http.StatusForbidden, "not allowed on " + host
		}
		return 0, ""
	}
	return http.StatusForbidden, "private"
}

func (p *player) redirect(w http.ResponseWriter, r *http.Request, file string, allowed func(db.Tenant) bool, what string) {
	v, t, privacy, domains, err := p.resolve(r.Context(), chi.URLParam(r, "video_id"))
	if err != nil || !allowed(t) {
		http.NotFound(w, r)
		return
	}
	if p.tokenLimit != nil {
		if ok, wait := p.tokenLimit.Allow("compat-video:" + v.ID); !ok {
			retryAfter(w, wait)
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
	}
	if code, why := linkAccess(v, privacy, domains, r); code != 0 {
		logx.From(r.Context()).Info("compat "+what+" refused", "video_id", v.ID, "tenant_id", t.ID, "reason", why,
			"client_ip", p.clientIP(r.Context()))
		http.Error(w, http.StatusText(code), code)
		return
	}
	if file == "" { // active poster
		ap, err := p.q.CompatActivePostersByVideos(r.Context(), []string{v.ID})
		if err != nil || len(ap) != 1 || ap[0].Status != "done" {
			http.NotFound(w, r)
			return
		}
		file = "poster.jpg"
		if ap[0].StorageKey != nil {
			file = "posters/" + ap[0].ID + ".jpg"
		}
	}
	logx.From(r.Context()).Info("compat "+what+" redirect", "video_id", v.ID, "tenant_id", t.ID,
		"client_ip", p.clientIP(r.Context()), "referer_host", refererHost(r))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", p.mediaURL(v.ID, file))
	w.WriteHeader(http.StatusFound)
}

// stableHLS is the stable hls_link (decision D6): only for tenants with compat_stable_hls_link.
func (p *player) stableHLS(w http.ResponseWriter, r *http.Request) {
	p.redirect(w, r, "master.m3u8", func(t db.Tenant) bool { return t.CompatStableHlsLink }, "stable hls")
}

// poster serves /<id>/poster.{jpg,webp} and /<id>/poster/{xs,sm,md,lg}.{jpg,webp}: one size,
// JPEG (contract §9). Like the player pages, they exist only for token-less tenants.
func (p *player) poster(w http.ResponseWriter, r *http.Request) {
	if f := chi.URLParam(r, "size_file"); f != "" {
		name, ext, _ := strings.Cut(f, ".")
		if (name != "xs" && name != "sm" && name != "md" && name != "lg") || (ext != "jpg" && ext != "webp") {
			http.NotFound(w, r)
			return
		}
	}
	p.redirect(w, r, "", func(t db.Tenant) bool { return t.CompatTokenlessEmbed }, "poster")
}

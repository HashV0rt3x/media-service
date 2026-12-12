package httpapi

import (
	"bytes"
	"errors"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/logx"
	"media-service/internal/tenant"
	"media-service/internal/video"
	playerassets "media-service/web/embed"
)

// Viewer IDs are shown in the watermark; keep them short and printable.
var viewerIDRe = regexp.MustCompile(`^[\p{L}\p{N} ._@:+#-]{1,64}$`)

type playbackTokenRequest struct {
	ViewerID   string `json:"viewer_id"`
	TTLSeconds int    `json:"ttl_seconds"`
	// Kind of hls_url (Phase 18, ADR 0018): "web" (default) for players in web pages, "app" for
	// clients that send no Fetch Metadata (native apps, smart TVs, VLC). Matters only while the
	// tenant's HLS origin lock is on.
	Kind string `json:"kind"`
}

type playbackTokenResponse struct {
	VideoID   string    `json:"video_id"`
	Kind      string    `json:"kind"`
	EmbedURL  string    `json:"embed_url"`
	HLSURL    string    `json:"hls_url"`
	PosterURL string    `json:"poster_url,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

func playable(v db.Video) bool {
	return v.Status == string(video.StatusReady) && v.DeletedAt == nil
}

func (s *server) createPlaybackToken(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validUUID(id) {
		writeError(w, r, http.StatusNotFound, "not_found", "video not found")
		return
	}
	var req playbackTokenRequest
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	if req.ViewerID != "" && !viewerIDRe.MatchString(req.ViewerID) {
		writeError(w, r, http.StatusBadRequest, "invalid_argument", "viewer_id must be 1-64 letters, digits, spaces or ._@:+#-")
		return
	}
	switch req.Kind {
	case "":
		req.Kind = "web"
	case "web", "app":
	default:
		writeError(w, r, http.StatusBadRequest, "invalid_argument", `kind must be "web" or "app"`)
		return
	}
	ttl := s.cfg.PlaybackTTL
	if req.TTLSeconds != 0 {
		ttl = time.Duration(req.TTLSeconds) * time.Second
		if ttl < time.Minute || ttl > s.cfg.PlaybackMaxTTL {
			writeError(w, r, http.StatusBadRequest, "invalid_argument", "ttl_seconds out of range")
			return
		}
	}
	p := principal(r)
	v, err := s.videos.Get(r.Context(), p.TenantID, id)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	if !playable(v) {
		writeError(w, r, http.StatusConflict, "not_ready", "video is not ready for playback (status "+v.Status+")")
		return
	}
	t, err := s.videos.Tenant(r.Context(), p.TenantID)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	tok, claims, err := s.signer.Sign(auth.KindEmbed, auth.Claims{VideoID: v.ID, TenantID: p.TenantID, ViewerID: req.ViewerID}, ttl)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	// With the origin lock on, web links play only in our player pages and app links also in
	// clients without Fetch Metadata; app links come only from here (an API key), ADR 0018.
	mode := auth.PageLinkMode(t.HlsOriginLock)
	if req.Kind == "app" {
		mode = auth.AppLinkMode(t.HlsOriginLock)
	}
	base := s.cfg.PublicBaseURL.String()
	prefix := s.links.PrefixFor(v.ID, claims.ExpiresAt(), mode)
	resp := playbackTokenResponse{
		VideoID:   v.ID,
		Kind:      req.Kind,
		EmbedURL:  base + "/embed/" + v.ID + "?token=" + url.QueryEscape(tok),
		HLSURL:    base + prefix + "/master.m3u8",
		ExpiresAt: claims.ExpiresAt().UTC(),
	}
	if v.HasPoster {
		resp.PosterURL = base + prefix + "/poster.jpg"
	}
	writeJSON(w, r, http.StatusCreated, resp)
}

// ---- embed page -----------------------------------------------------------------------

type embedPage struct {
	Title        string
	AssetVersion string
	HLSURL       string
	PosterURL    string
	ViewerID     string
	VideoID      string
	Token        string
	QoEURL       string
	// Link refresh (Phase 18): the player renews its short-lived link before ExpiresIn seconds.
	RefreshURL, EventURL string
	ExpiresIn            int
}

type errorPage struct {
	Title        string
	AssetVersion string
	Message      string
}

// embedCSP: no inline script or style. media-src data: is for the empty <track src="data:,WEBVTT">
// elements hls.js creates for subtitle tracks (media data cannot run script).
const embedCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"media-src 'self' blob: data:; connect-src 'self'; worker-src 'self' blob:; base-uri 'none'; form-action 'none'; "

func setPageHeaders(w http.ResponseWriter, frameAncestors string) {
	h := w.Header()
	h.Set("Content-Security-Policy", embedCSP+frameAncestors)
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}

func (s *server) embedError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	setPageHeaders(w, tenant.FrameAncestors(nil))
	var buf bytes.Buffer
	if err := playerassets.Templates.ExecuteTemplate(&buf, "error.html", errorPage{Title: "Video unavailable", AssetVersion: playerassets.Version, Message: msg}); err != nil {
		logx.From(r.Context()).Error("render error page", "err", err)
	}
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func (s *server) embed(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	tok := r.URL.Query().Get("token")
	claims, err := s.signer.Verify(auth.KindEmbed, tok)
	if !validUUID(id) || err != nil || claims.VideoID != id {
		s.embedError(w, r, http.StatusForbidden, "This video link is invalid or has expired.")
		return
	}
	v, err := s.videos.GetAny(r.Context(), id)
	if err != nil || v.TenantID != claims.TenantID || v.DeletedAt != nil {
		if err != nil && !errors.Is(err, video.ErrNotFound) {
			logx.From(r.Context()).Error("embed: load video", "err", err)
		}
		s.embedError(w, r, http.StatusNotFound, "This video is not available.")
		return
	}
	if !playable(v) {
		s.embedError(w, r, http.StatusConflict, "This video is still being processed. Please try again shortly.")
		return
	}
	t, err := s.videos.Tenant(r.Context(), v.TenantID)
	if err != nil {
		logx.From(r.Context()).Error("embed: load tenant", "err", err)
		s.embedError(w, r, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	// A short-lived link that follows the tenant's origin lock (ADR 0018); the player renews it
	// at RefreshURL with its token, never past the token's expiry.
	link := s.pageLinks.Mint(v.ID, t.HlsOriginLock, claims.ExpiresAt())
	page := embedPage{
		Title:        titleOr(v.Title),
		AssetVersion: playerassets.Version,
		HLSURL:       link.Prefix + "/master.m3u8", // same origin as the page (nginx serves /hls/)
		ViewerID:     claims.ViewerID,
		VideoID:      v.ID,
		Token:        tok,
		QoEURL:       "/v1/qoe",
		RefreshURL:   "/embed/" + v.ID + "/refresh",
		EventURL:     "/embed/" + v.ID + "/event",
		ExpiresIn:    link.ExpiresIn,
	}
	if v.HasPoster {
		page.PosterURL = link.Prefix + "/poster.jpg"
	}
	var buf bytes.Buffer
	if err := playerassets.Templates.ExecuteTemplate(&buf, "embed.html", page); err != nil {
		logx.From(r.Context()).Error("render embed page", "err", err)
		s.embedError(w, r, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	setPageHeaders(w, tenant.FrameAncestors(t.AllowedDomains))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func titleOr(t string) string {
	if strings.TrimSpace(t) == "" {
		return "Video"
	}
	return t
}

// embedAssets serves the player's static files.
func embedAssets() http.Handler {
	fsrv := http.FileServerFS(playerassets.Static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Base(r.URL.Path)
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
		fsrv.ServeHTTP(w, r2)
	})
}

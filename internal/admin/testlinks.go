package admin

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"media-service/internal/auth"
	"media-service/internal/video"
)

// testLinkTTL is one choice of a test link's lifetime.
type testLinkTTL struct {
	Seconds int
	Label   string // i18n key
}

// testLinkTTLs are the only lifetimes a test link may have; 24 h is also the API's maximum.
var testLinkTTLs = []testLinkTTL{{300, "links.ttl_5m"}, {3600, "links.ttl_1h"}, {86400, "links.ttl_24h"}}

func validTestLinkTTL(sec int) bool {
	for _, t := range testLinkTTLs {
		if t.Seconds == sec {
			return true
		}
	}
	return false
}

// testLink is a freshly generated playback URL for one video.
type testLink struct {
	Kind        string    `json:"kind"` // embed | hls
	Mode        string    `json:"mode"` // of an hls link: open, or app while the tenant's origin lock is on
	URL         string    `json:"url"`
	ExpiresAt   time.Time `json:"expires_at"`
	ExpiresText string    `json:"expires_text"` // in the panel's time zone
	TTLSeconds  int       `json:"ttl_seconds"`
}

// Same alphabet and length as the API's viewer_id: it is shown in the player's watermark.
var testViewerRe = regexp.MustCompile(`^[\p{L}\p{N} ._@:+#-]{1,64}$`)

// testViewer is the watermark of an embed test link: who generated it.
func testViewer(email string) string {
	v := "test:" + email
	for len(v) > 64 {
		_, size := utf8.DecodeLastRuneInString(v)
		v = v[:len(v)-size]
	}
	if !testViewerRe.MatchString(v) {
		return "test:admin"
	}
	return v
}

// createTestLink issues a short-lived playback URL (embed page or HLS master playlist) for a
// ready video, exactly like the API's playback-token endpoint does for the tenant's backend.
// The tenant is the video's own (checked against the session's scope), never a form value.
// Every generation is audited (kind, lifetime, expiry; never the token). JavaScript asks for
// JSON and copies the URL; without JavaScript the video page is rendered with the link.
func (s *Server) createTestLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	wantJSON := strings.Contains(r.Header.Get("Accept"), "application/json")
	fail := func(status int, key string) {
		if wantJSON {
			writeJSON(w, status, map[string]string{"error": tr(langFrom(ctx), key)})
			return
		}
		s.errorPage(w, r, status, key)
	}
	actor := s.actor(r)
	if actor == nil {
		fail(http.StatusForbidden, "err.forbidden")
		return
	}
	id := chi.URLParam(r, "id")
	if !validID(id) {
		fail(http.StatusNotFound, "err.not_found")
		return
	}
	vid, err := s.Videos.GetAny(ctx, id)
	if err != nil || !inScope(s.scope(r), vid.TenantID) {
		fail(http.StatusNotFound, "err.not_found") // another tenant's video looks like a missing one
		return
	}
	kind := r.PostFormValue("kind")
	ttlSec, err := strconv.Atoi(r.PostFormValue("ttl"))
	if (kind != "embed" && kind != "hls") || err != nil || !validTestLinkTTL(ttlSec) {
		fail(http.StatusBadRequest, "err.invalid")
		return
	}
	if video.Status(vid.Status) != video.StatusReady || vid.DeletedAt != nil {
		fail(http.StatusConflict, "err.state")
		return
	}
	if ok, _ := s.linkLimit.Allow(actor.ID); !ok {
		fail(http.StatusTooManyRequests, "links.err_rate")
		return
	}

	ttl := time.Duration(ttlSec) * time.Second
	base := s.publicBase(r)
	link := testLink{Kind: kind, TTLSeconds: ttlSec}
	switch kind {
	case "embed":
		tok, claims, err := s.Signer.WithClock(s.Now).Sign(auth.KindEmbed,
			auth.Claims{VideoID: vid.ID, TenantID: vid.TenantID, ViewerID: testViewer(actor.Email)}, ttl)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		link.ExpiresAt = claims.ExpiresAt()
		link.URL = base + "/embed/" + vid.ID + "?token=" + url.QueryEscape(tok)
	case "hls":
		// For VLC or an app: while the tenant's origin lock is on, an app link (the only one
		// issued outside the API, ADR 0018: VPN + session, audited with its mode below).
		lock, err := s.q.TenantHLSOriginLock(ctx, vid.TenantID)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		mode := auth.AppLinkMode(lock)
		link.Mode = mode.String()
		link.ExpiresAt = time.Unix(s.Now().Add(ttl).Unix(), 0)
		link.URL = base + s.Links.PrefixFor(vid.ID, link.ExpiresAt, mode) + "/master.m3u8"
	}
	link.ExpiresAt = link.ExpiresAt.UTC()
	link.ExpiresText = localTime(link.ExpiresAt)
	details := map[string]any{"kind": kind, "ttl_seconds": ttlSec, "expires_at": link.ExpiresAt.Format(time.RFC3339)}
	if link.Mode != "" {
		details["link_mode"] = link.Mode
	}
	s.auditT(r, &vid.TenantID, actor, "", "video.test_link", "video", vid.ID, details, true)

	if wantJSON {
		writeJSON(w, http.StatusCreated, link)
		return
	}
	s.renderVideo(w, r, vid, videoOpts{Link: &link, Tab: "embed"})
}

// publicBase is the external base URL of the deployment (PUBLIC_BASE_URL), the same one the
// API's playback-token endpoint uses; without it, the origin of this request.
func (s *Server) publicBase(r *http.Request) string {
	if s.Config.PublicURL != "" {
		return s.Config.PublicURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

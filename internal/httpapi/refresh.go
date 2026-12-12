package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/logx"
	"media-service/internal/playlink"
	"media-service/internal/video"
)

// embedRefresh gives an embed page a fresh HLS link before its current one expires (Phase 18,
// ADR 0018). The page's embed token authenticates it: the link is for the token's video and
// tenant, never outlives the token, and follows the tenant's origin lock (locked or open, never
// an app link).
func (s *server) embedRefresh(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validUUID(id) {
		writeError(w, r, http.StatusNotFound, "not_found", "video not found")
		return
	}
	if ok, wait := s.pageLinks.Allow("embed", ClientIPFrom(r.Context()), id); !ok {
		tooMany(w, r, "hls_refresh", wait)
		return
	}
	var req playlink.RefreshRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	claims, err := s.signer.Verify(auth.KindEmbed, req.Token)
	if err != nil || claims.VideoID != id {
		playlink.Counted("embed", false)
		writeError(w, r, http.StatusForbidden, "forbidden", "invalid or expired token")
		return
	}
	_, t, ok := s.pageVideo(w, r, id, claims.TenantID)
	if !ok {
		playlink.Counted("embed", false)
		return
	}
	playlink.Counted("embed", true)
	writeJSON(w, r, http.StatusOK, s.pageLinks.Mint(id, t.HlsOriginLock, claims.ExpiresAt()))
}

// embedEvent records a player's failure report (one log line without tokens, and a metric), e.g.
// native playback refused with the origin lock on. Authenticated by the page's embed token, which
// may have expired up to an hour ago.
func (s *server) embedEvent(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req playlink.RefreshRequest
	if !validUUID(id) || !s.pageLinks.AllowEvent(ClientIPFrom(r.Context())) {
		w.WriteHeader(http.StatusNoContent) // nothing to tell the player either way
		return
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !playlink.ValidEvent(req) {
		writeError(w, r, http.StatusBadRequest, "invalid_argument", "unknown event")
		return
	}
	claims, err := playlink.VerifyRecent(s.signer, auth.KindEmbed, req.Token)
	if err != nil || claims.VideoID != id {
		writeError(w, r, http.StatusForbidden, "forbidden", "invalid token")
		return
	}
	t, err := s.videos.Tenant(r.Context(), claims.TenantID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "video not found")
		return
	}
	playlink.LogEvent(r.Context(), r, req, id, t.ID, t.HlsOriginLock)
	w.WriteHeader(http.StatusNoContent)
}

// pageVideo loads a playable video of tenantID and its tenant for a page's request, or answers
// 404/409 itself.
func (s *server) pageVideo(w http.ResponseWriter, r *http.Request, id, tenantID string) (db.Video, db.Tenant, bool) {
	v, err := s.videos.GetAny(r.Context(), id)
	if err != nil || v.TenantID != tenantID || v.DeletedAt != nil {
		if err != nil && !errors.Is(err, video.ErrNotFound) {
			logx.From(r.Context()).Error("page link: load video", "err", err)
			writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
			return v, db.Tenant{}, false
		}
		writeError(w, r, http.StatusNotFound, "not_found", "video not found")
		return v, db.Tenant{}, false
	}
	if !playable(v) {
		writeError(w, r, http.StatusConflict, "not_ready", "video is not ready for playback")
		return v, db.Tenant{}, false
	}
	t, err := s.videos.Tenant(r.Context(), v.TenantID)
	if err != nil {
		logx.From(r.Context()).Error("page link: load tenant", "err", err)
		writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
		return v, t, false
	}
	return v, t, true
}

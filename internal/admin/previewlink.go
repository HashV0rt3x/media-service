package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"media-service/internal/auth"
	"media-service/internal/playlink"
	"media-service/internal/video"
)

// previewLink gives an admin preview player (video page, quick look, gallery) a fresh HLS link
// before its current one expires (Phase 18, ADR 0018). The rules of the previews themselves
// apply: view permission, the video in the session's scope (404 outside it), and the tenant's
// origin lock — locked or open, never an app link (app links come only from API keys and the
// audited HLS test link).
func (s *Server) previewLink(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validID(id) {
		s.notFound(w, r)
		return
	}
	if ok, wait := s.PageLinks.Allow("admin", ClientIP(r.Context()), id); !ok {
		w.Header().Set("Retry-After", itoa(int(wait.Seconds())+1))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many requests"})
		return
	}
	v, err := s.Videos.GetAny(r.Context(), id)
	if err != nil || !inScope(s.scope(r), v.TenantID) {
		playlink.Counted("admin", false)
		s.notFound(w, r)
		return
	}
	if v.Status != string(video.StatusReady) || v.DeletedAt != nil {
		playlink.Counted("admin", false)
		writeJSON(w, http.StatusConflict, map[string]string{"error": "not ready"})
		return
	}
	playlink.Counted("admin", true)
	writeJSON(w, http.StatusOK, s.previewLinkFor(r.Context(), v.ID, v.TenantID))
}

// previewLinkFor mints the HLS link of an admin preview of videoID (HLS_LINK_TTL, renewed by the
// player at /admin/videos/{id}/hls-link): same-origin, so the tenant's origin lock decides.
func (s *Server) previewLinkFor(ctx context.Context, videoID, tenantID string) playlink.Link {
	return s.PageLinks.Mint(videoID, s.pageLinkMode(ctx, tenantID) == auth.LinkLocked, time.Time{})
}

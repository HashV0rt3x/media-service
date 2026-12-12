package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/logx"
)

// Upload tokens issued by the admin panel (Phase 16, ADR 0016).
//
// A token carries the user's id and its issue time. The tus handler asks UploadGrantValid on
// every request, so a token stops working as soon as its user:
//   - logged out (any session) — upload_tokens_valid_after is bumped,
//   - was disabled or had their sessions reset — bumped, and no live session remains,
//   - lost the upload permission (role changed to viewer) — bumped, and the role is checked,
//   - no longer belongs to the token's tenant — the tenant is checked,
//   - has no live session (idle timeout or 12 h limit reached).
//
// Bodies of uploads in flight at that moment are stopped by Deps.Uploads.Revoke.

// uploadTokenTTL bounds an admin-issued upload token; revocation usually ends it much earlier.
const uploadTokenTTL = 24 * time.Hour

// keepaliveWindow: the session keepalive extends the idle timeout only if upload bytes of the
// user arrived within this window (a paused or stalled upload does not keep a session alive).
const keepaliveWindow = 2 * time.Minute

// signUpload issues an upload token bound to the signed-in user.
func (s *Server) signUpload(r *http.Request, c auth.Claims) (string, auth.Claims, error) {
	if sess, ok := sessionFrom(r.Context()); ok {
		c.AdminID = sess.Admin.ID
	}
	c.IssuedAt = s.Now().UnixMilli()
	return s.Signer.Sign(auth.KindUpload, c, uploadTokenTTL)
}

// UploadGrantValid reports whether an upload token issued at issued to adminID for tenantID is
// still valid. It implements httpapi.AdminUploadGrants.
func (s *Server) UploadGrantValid(ctx context.Context, adminID, tenantID string, issued time.Time) (bool, error) {
	if !validID(adminID) || issued.IsZero() {
		return false, nil
	}
	now := s.Now()
	g, err := s.q.GetAdminUploadGrant(ctx, db.GetAdminUploadGrantParams{ID: adminID, Now: now, IdleBefore: now.Add(-s.Config.SessionIdle)})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	a := db.Admin{Role: g.Role, TenantID: g.TenantID}
	switch {
	case g.DisabledAt != nil, !g.Activated, !g.HasLiveSession:
		return false, nil
	case !can(&a, permUpload) || !inScope(scopeOf(&a), tenantID):
		return false, nil
	case g.UploadTokensValidAfter != nil && !issued.After(*g.UploadTokensValidAfter):
		return false, nil
	}
	return true, nil
}

// revokeUploadTokens makes every upload token issued to adminID so far invalid (q may be a
// transaction). The caller stops in-flight bodies with s.Uploads.Revoke after committing.
func (s *Server) revokeUploadTokens(ctx context.Context, q *db.Queries, adminID string) error {
	at := s.Now()
	return q.RevokeAdminUploadTokens(ctx, db.RevokeAdminUploadTokensParams{ID: adminID, At: &at})
}

// stopUploads stops the user's uploads in flight (after revokeUploadTokens committed).
func (s *Server) stopUploads(ctx context.Context, adminID string) {
	if n := s.Uploads.Revoke(adminID); n > 0 {
		logx.From(ctx).Info("in-flight uploads stopped", "admin_id", adminID, "uploads", n)
	}
}

// sessionKeepalive extends the session's idle timeout while the user's uploads are moving.
// loadSession never touches the session for this route, so polling it alone keeps nothing
// alive. The absolute lifetime (expires_at) is never changed.
func (s *Server) sessionKeepalive(w http.ResponseWriter, r *http.Request) {
	sess, _ := sessionFrom(r.Context())
	now := s.Now()
	last := s.Uploads.LastProgress(sess.Admin.ID)
	extended := !last.IsZero() && now.Sub(last) <= keepaliveWindow
	if extended {
		if err := s.q.TouchAdminSession(r.Context(), db.TouchAdminSessionParams{ID: sess.ID, At: now}); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"extended": extended})
}

// uploadToken issues a fresh upload token for an upload that has not finished — a video, or an
// extra audio track (track_id) — so the queue can resume after a reload or a new sign-in.
func (s *Server) uploadToken(w http.ResponseWriter, r *http.Request) {
	vid, tid := r.PostFormValue("video_id"), r.PostFormValue("track_id")
	if !validID(vid) || (tid != "" && !validID(tid)) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid"})
		return
	}
	notFound := func() { writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"}) }
	v, err := s.Videos.GetAny(r.Context(), vid)
	if err != nil || !inScope(s.scope(r), v.TenantID) || v.DeletedAt != nil {
		notFound()
		return
	}
	c := auth.Claims{VideoID: v.ID, TenantID: v.TenantID}
	if tid != "" {
		if !can(s.actor(r), permEditContent) { // audio tracks belong to the edit permission
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}
		t, err := s.q.GetAudioTrack(r.Context(), tid)
		if err != nil || t.VideoID != v.ID || t.TenantID != v.TenantID {
			notFound()
			return
		}
		if t.Status != "pending" && t.Status != "uploading" {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "finished"})
			return
		}
		c.TrackID = t.ID
	} else if v.Status != "created" && v.Status != "uploading" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "finished", "status": v.Status})
		return
	}
	tok, claims, err := s.signUpload(r, c)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"video_id": v.ID, "track_id": c.TrackID, "upload_url": "/v1/uploads/" + uploadIDOf(c),
		"upload_token": tok, "expires_at": claims.ExpiresAt().UTC(),
	})
}

// uploadLangs gives the upload manager the language tags it recognises in sidecar file names
// ("lesson1.uz.srt") and their names. Static data, cached by the browser.
func (s *Server) uploadLangs(w http.ResponseWriter, r *http.Request) {
	alias, names := sidecarLanguages()
	w.Header().Set("Cache-Control", "private, max-age=3600")
	writeJSON(w, http.StatusOK, map[string]json.RawMessage{"alias": json.RawMessage(alias), "names": json.RawMessage(names)})
}

func uploadIDOf(c auth.Claims) string {
	if c.TrackID != "" {
		return c.TrackID
	}
	return c.VideoID
}

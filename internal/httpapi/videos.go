package httpapi

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/logx"
	"media-service/internal/video"
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func validUUID(s string) bool { return uuidRe.MatchString(s) }

type renditionJSON struct {
	Name       string `json:"name"`
	Width      int32  `json:"width"`
	Height     int32  `json:"height"`
	BitrateBps int32  `json:"bitrate_bps"`
	Status     string `json:"status"`
}

type videoJSON struct {
	ID              string          `json:"id"`
	Title           string          `json:"title"`
	Status          string          `json:"status"`
	Partial         bool            `json:"partial"`
	FailureReason   *string         `json:"failure_reason,omitempty"`
	DurationSeconds *float64        `json:"duration_seconds,omitempty"`
	Width           *int32          `json:"width,omitempty"`
	Height          *int32          `json:"height,omitempty"`
	SourceSizeBytes *int64          `json:"source_size_bytes,omitempty"`
	UploadSizeBytes *int64          `json:"upload_size_bytes,omitempty"`
	HasPoster       bool            `json:"has_poster"`
	Renditions      []renditionJSON `json:"renditions,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	ReadyAt         *time.Time      `json:"ready_at,omitempty"`
}

func toVideoJSON(v db.Video, rs []db.Rendition) videoJSON {
	out := videoJSON{
		ID: v.ID, Title: v.Title, Status: v.Status, Partial: v.Partial, FailureReason: v.FailureReason,
		DurationSeconds: v.DurationSeconds, Width: v.Width, Height: v.Height,
		SourceSizeBytes: v.SourceSizeBytes, UploadSizeBytes: v.UploadSizeBytes, HasPoster: v.HasPoster,
		CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, ReadyAt: v.ReadyAt,
	}
	for _, r := range rs {
		out.Renditions = append(out.Renditions, renditionJSON{
			Name: r.Name, Width: r.Width, Height: r.Height, BitrateBps: r.BitrateBps, Status: r.Status,
		})
	}
	return out
}

// serviceError maps domain errors to HTTP responses.
func serviceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, video.ErrNotFound), errors.Is(err, video.ErrDeleted):
		writeError(w, r, http.StatusNotFound, "not_found", "video not found")
	case errors.Is(err, video.ErrTooLarge):
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", err.Error())
	case errors.Is(err, video.ErrQuotaExceeded):
		writeError(w, r, http.StatusForbidden, "quota_exceeded", err.Error())
	case errors.Is(err, video.ErrUploadStarted):
		writeError(w, r, http.StatusConflict, "upload_started", err.Error())
	case errors.Is(err, video.ErrInvalidTransition):
		writeError(w, r, http.StatusConflict, "invalid_state", "operation not allowed in the video's current state")
	case errors.Is(err, video.ErrInvalidArgument), errors.Is(err, video.ErrInvalidCursor):
		writeError(w, r, http.StatusBadRequest, "invalid_argument", err.Error())
	default:
		logx.From(r.Context()).Error("request failed", "err", err)
		writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
	}
}

type createVideoRequest struct {
	Title     string `json:"title"`
	SizeBytes *int64 `json:"size_bytes"`
}

type uploadInfo struct {
	Protocol  string            `json:"protocol"`
	URL       string            `json:"url"`
	Token     string            `json:"token"`
	ExpiresAt time.Time         `json:"expires_at"`
	Metadata  map[string]string `json:"metadata"`
}

type createVideoResponse struct {
	Video  videoJSON  `json:"video"`
	Upload uploadInfo `json:"upload"`
}

func (s *server) createVideo(w http.ResponseWriter, r *http.Request) {
	var req createVideoRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	p := principal(r)
	v, err := s.videos.Create(r.Context(), p.TenantID, req.Title, req.SizeBytes)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	tok, claims, err := s.signer.Sign(auth.KindUpload, auth.Claims{VideoID: v.ID, TenantID: p.TenantID}, s.cfg.UploadTokenTTL)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	logx.From(r.Context()).Info("video created", "video_id", v.ID)
	writeJSON(w, r, http.StatusCreated, createVideoResponse{
		Video: toVideoJSON(v, nil),
		Upload: uploadInfo{
			Protocol:  "tus",
			URL:       s.cfg.PublicBaseURL.String() + "/v1/uploads/",
			Token:     tok,
			ExpiresAt: claims.ExpiresAt().UTC(),
			Metadata:  map[string]string{"video_id": v.ID},
		},
	})
}

func (s *server) getVideo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validUUID(id) {
		writeError(w, r, http.StatusNotFound, "not_found", "video not found")
		return
	}
	v, err := s.videos.Get(r.Context(), principal(r).TenantID, id)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	rs, err := s.videos.Renditions(r.Context(), v.ID)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, toVideoJSON(v, rs))
}

type listVideosResponse struct {
	Data       []videoJSON `json:"data"`
	NextCursor string      `json:"next_cursor,omitempty"`
}

func (s *server) listVideos(w http.ResponseWriter, r *http.Request) {
	limit := 25
	if l := r.URL.Query().Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 || n > 100 {
			writeError(w, r, http.StatusBadRequest, "invalid_argument", "limit must be between 1 and 100")
			return
		}
		limit = n
	}
	vs, next, err := s.videos.List(r.Context(), principal(r).TenantID, r.URL.Query().Get("cursor"), limit)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	out := listVideosResponse{Data: make([]videoJSON, 0, len(vs)), NextCursor: next}
	for _, v := range vs {
		out.Data = append(out.Data, toVideoJSON(v, nil))
	}
	writeJSON(w, r, http.StatusOK, out)
}

func (s *server) deleteVideo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !validUUID(id) {
		writeError(w, r, http.StatusNotFound, "not_found", "video not found")
		return
	}
	if err := s.videos.Delete(r.Context(), principal(r).TenantID, id); err != nil {
		serviceError(w, r, err)
		return
	}
	logx.From(r.Context()).Info("video deleted", "video_id", id)
	w.WriteHeader(http.StatusNoContent)
}

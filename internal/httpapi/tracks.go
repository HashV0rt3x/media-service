package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/logx"
	"media-service/internal/subtitle"
	"media-service/internal/tracks"
)

// trackError maps track errors to HTTP responses.
func trackError(w http.ResponseWriter, r *http.Request, err error) {
	var ie *tracks.InputError
	switch {
	case errors.As(err, &ie):
		code := "invalid_argument"
		if ie.Field == "file" {
			code = "invalid_subtitle"
		}
		writeError(w, r, http.StatusBadRequest, code, ie.Error())
	case errors.Is(err, tracks.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "track not found")
	case errors.Is(err, tracks.ErrLegacyAudio):
		writeError(w, r, http.StatusConflict, "legacy_audio", err.Error())
	case errors.Is(err, tracks.ErrVideoState), errors.Is(err, tracks.ErrUploadState):
		writeError(w, r, http.StatusConflict, "invalid_state", err.Error())
	default:
		serviceError(w, r, err)
	}
}

// trackVideo loads the {id} video of the caller's tenant (404 for any other).
func (s *server) trackVideo(w http.ResponseWriter, r *http.Request) (db.Video, bool) {
	id := chi.URLParam(r, "id")
	if !validUUID(id) {
		writeError(w, r, http.StatusNotFound, "not_found", "video not found")
		return db.Video{}, false
	}
	v, err := s.videos.Get(r.Context(), principal(r).TenantID, id)
	if err != nil {
		serviceError(w, r, err)
		return db.Video{}, false
	}
	return v, true
}

func trackID(w http.ResponseWriter, r *http.Request, param string) (string, bool) {
	id := chi.URLParam(r, param)
	if !validUUID(id) {
		writeError(w, r, http.StatusNotFound, "not_found", "track not found")
		return "", false
	}
	return id, true
}

type tracksResponse struct {
	VideoID     string                 `json:"video_id"`
	AudioLayout string                 `json:"audio_layout"`
	Audio       []tracks.AudioView     `json:"audio"`
	Subtitles   []tracks.SubtitleView  `json:"subtitles"`
	Ignored     []tracks.IgnoredStream `json:"ignored_streams"`
}

func (s *server) listTracks(w http.ResponseWriter, r *http.Request) {
	v, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	as, ss, err := s.tracks.List(r.Context(), v.ID)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	p := tracks.Payload(as, ss)
	ig := tracks.Ignored(v)
	if ig == nil {
		ig = []tracks.IgnoredStream{}
	}
	writeJSON(w, r, http.StatusOK, tracksResponse{VideoID: v.ID, AudioLayout: v.AudioLayout,
		Audio: p["audio"].([]tracks.AudioView), Subtitles: p["subtitles"].([]tracks.SubtitleView), Ignored: ig})
}

// subtitleUpload reads a subtitle file and its fields from a multipart form ("file" plus
// fields) or from a raw body with the fields as query parameters.
type subtitleUpload struct {
	data     []byte
	language string
	label    string
	def      bool
	forced   bool
	offset   int
}

func readSubtitleUpload(w http.ResponseWriter, r *http.Request) (subtitleUpload, bool) {
	var up subtitleUpload
	r.Body = http.MaxBytesReader(w, r.Body, subtitle.MaxFileBytes+(64<<10))
	field := r.URL.Query().Get
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt == "multipart/form-data" {
		if err := r.ParseMultipartForm(subtitle.MaxFileBytes + (64 << 10)); err != nil { // #nosec G120 -- body capped by MaxBytesReader above
			writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "the subtitle file must be at most 2 MiB")
			return up, false
		}
		field = r.FormValue
		f, _, err := r.FormFile("file")
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_argument", "multipart field \"file\" is required")
			return up, false
		}
		defer func() { _ = f.Close() }()
		if up.data, err = io.ReadAll(f); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_argument", "could not read the file")
			return up, false
		}
	} else {
		var err error
		if up.data, err = io.ReadAll(r.Body); err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "the subtitle file must be at most 2 MiB")
			} else {
				writeError(w, r, http.StatusBadRequest, "invalid_argument", "could not read the body")
			}
			return up, false
		}
	}
	up.language, up.label = field("language"), field("label")
	up.def, up.forced = field("default") == "true", field("forced") == "true"
	if o := field("offset_ms"); o != "" {
		n, err := strconv.Atoi(o)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_argument", "offset_ms must be an integer")
			return up, false
		}
		up.offset = n
	}
	return up, true
}

func (s *server) addSubtitle(w http.ResponseWriter, r *http.Request) {
	v, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	up, ok := readSubtitleUpload(w, r)
	if !ok {
		return
	}
	if up.language == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_argument", "language is required (ISO 639-1, e.g. uz, ru, en)")
		return
	}
	t, err := s.tracks.AddSubtitle(r.Context(), v, tracks.SubtitleInput{Language: up.language, Label: up.label,
		Default: up.def, Forced: up.forced, OffsetMs: up.offset, Data: up.data})
	if err != nil {
		trackError(w, r, err)
		return
	}
	logx.From(r.Context()).Info("subtitle added", "video_id", v.ID, "track_id", t.ID, "language", t.Language)
	writeJSON(w, r, http.StatusCreated, tracks.SubtitleJSON(t))
}

func (s *server) replaceSubtitle(w http.ResponseWriter, r *http.Request) {
	v, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	id, ok := trackID(w, r, "sid")
	if !ok {
		return
	}
	up, ok := readSubtitleUpload(w, r)
	if !ok {
		return
	}
	t, err := s.tracks.ReplaceSubtitle(r.Context(), v, id, up.data)
	if err != nil {
		trackError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, tracks.SubtitleJSON(t))
}

type subtitlePatchRequest struct {
	Language *string `json:"language"`
	Label    *string `json:"label"`
	OffsetMs *int    `json:"offset_ms"`
	Default  *bool   `json:"default"`
	Forced   *bool   `json:"forced"`
}

func (s *server) patchSubtitle(w http.ResponseWriter, r *http.Request) {
	v, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	id, ok := trackID(w, r, "sid")
	if !ok {
		return
	}
	var req subtitlePatchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	t, err := s.tracks.UpdateSubtitle(r.Context(), v, id, tracks.SubtitlePatch{Language: req.Language, Label: req.Label,
		OffsetMs: req.OffsetMs, Default: req.Default, Forced: req.Forced})
	if err != nil {
		trackError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, tracks.SubtitleJSON(t))
}

func (s *server) deleteSubtitle(w http.ResponseWriter, r *http.Request) {
	v, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	id, ok := trackID(w, r, "sid")
	if !ok {
		return
	}
	if err := s.tracks.DeleteSubtitle(r.Context(), v, id); err != nil {
		trackError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type createAudioRequest struct {
	Language  string `json:"language"`
	Label     string `json:"label"`
	SizeBytes int64  `json:"size_bytes"`
	Default   bool   `json:"default"`
}

type createAudioResponse struct {
	AudioTrack tracks.AudioView `json:"audio_track"`
	Upload     uploadInfo       `json:"upload"`
}

func (s *server) createAudioTrack(w http.ResponseWriter, r *http.Request) {
	v, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	var req createAudioRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	t, err := s.tracks.CreateAudioUpload(r.Context(), v, tracks.AudioInput{Language: req.Language, Label: req.Label,
		SizeBytes: req.SizeBytes, Default: req.Default})
	if err != nil {
		trackError(w, r, err)
		return
	}
	tok, claims, err := s.signer.Sign(auth.KindUpload, auth.Claims{VideoID: v.ID, TenantID: v.TenantID, TrackID: t.ID}, s.cfg.UploadTokenTTL)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	logx.From(r.Context()).Info("audio track created", "video_id", v.ID, "track_id", t.ID, "language", t.Language)
	writeJSON(w, r, http.StatusCreated, createAudioResponse{AudioTrack: tracks.AudioJSON(t), Upload: uploadInfo{
		Protocol: "tus", URL: s.cfg.PublicBaseURL.String() + "/v1/uploads/", Token: tok, ExpiresAt: claims.ExpiresAt().UTC(),
		Metadata: map[string]string{"track_id": t.ID},
	}})
}

type audioPatchRequest struct {
	Language *string `json:"language"`
	Label    *string `json:"label"`
	Default  *bool   `json:"default"`
}

func (s *server) patchAudioTrack(w http.ResponseWriter, r *http.Request) {
	v, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	id, ok := trackID(w, r, "aid")
	if !ok {
		return
	}
	var req audioPatchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Default != nil && !*req.Default {
		writeError(w, r, http.StatusBadRequest, "invalid_argument", "make another track the default instead")
		return
	}
	t, err := s.tracks.UpdateAudio(r.Context(), v, id, tracks.AudioPatch{Language: req.Language, Label: req.Label, Default: req.Default})
	if err != nil {
		trackError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, tracks.AudioJSON(t))
}

func (s *server) deleteAudioTrack(w http.ResponseWriter, r *http.Request) {
	v, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	id, ok := trackID(w, r, "aid")
	if !ok {
		return
	}
	if err := s.tracks.DeleteAudio(r.Context(), v, id); err != nil {
		trackError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// isTrackUpload reports whether a tus upload is the file of an audio track.
func isTrackUpload(meta map[string]string) bool { return strings.TrimSpace(meta["track_id"]) != "" }

package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/lang"
	"media-service/internal/subtitle"
	"media-service/internal/tracks"
	"media-service/internal/video"
)

// tracksView is the "Til va subtitrlar" tab of the video page.
type tracksView struct {
	Audio     []db.AudioTrack
	Subtitles []db.SubtitleTrack
	Ignored   []ignoredView
	Languages []lang.Language
	Legacy    bool    // muxed audio: extra audio languages need a re-transcode
	Duration  float64 // seconds; 0 when not known yet
	Error     string  // validation error of the last action (re-rendered, not a flash key)
	Count     int
}

type ignoredView struct {
	Index    int // 1-based for people
	Codec    string
	Language string
	Reason   string
}

func (s *Server) loadTracks(r *http.Request, vid db.Video) (*tracksView, error) {
	tv := &tracksView{Languages: lang.All(), Legacy: vid.AudioLayout != "demuxed"}
	l := langFrom(r.Context())
	for _, ig := range tracks.Ignored(vid) {
		reason := ig.Reason
		switch {
		case strings.HasPrefix(reason, "image-based"):
			reason = tr(l, "tracks.ignored_image")
		case strings.HasPrefix(reason, "unsupported subtitle format"):
			reason = tr(l, "tracks.ignored_format")
		}
		tv.Ignored = append(tv.Ignored, ignoredView{Index: ig.Index + 1, Codec: ig.Codec, Language: ig.Language, Reason: reason})
	}
	if vid.DurationSeconds != nil {
		tv.Duration = *vid.DurationSeconds
	}
	if s.Tracks == nil {
		return tv, nil
	}
	var err error
	if tv.Audio, tv.Subtitles, err = s.Tracks.List(r.Context(), vid.ID); err != nil {
		return nil, err
	}
	tv.Count = len(tv.Audio) + len(tv.Subtitles)
	return tv, nil
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

// trackVideo loads the {id} video if it is in the user's scope (404 otherwise, as JSON for
// script callers).
func (s *Server) trackVideo(w http.ResponseWriter, r *http.Request) (db.Video, bool) {
	id := chi.URLParam(r, "id")
	var vid db.Video
	var err error
	if validID(id) {
		vid, err = s.Videos.GetAny(r.Context(), id)
	}
	if !validID(id) || err != nil || !inScope(s.scope(r), vid.TenantID) || s.Tracks == nil {
		if wantsJSON(r) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": tr(langFrom(r.Context()), "err.not_found")})
		} else {
			s.notFound(w, r)
		}
		return db.Video{}, false
	}
	return vid, true
}

// trackErrorText turns a service error into a message for the user (nil for unexpected ones).
func trackErrorText(r *http.Request, err error) (string, int) {
	l := langFrom(r.Context())
	var ie *tracks.InputError
	switch {
	case errors.As(err, &ie):
		if ie.Line > 0 {
			return tr(l, "tracks.err_line", ie.Line) + ": " + ie.Msg, http.StatusBadRequest
		}
		return tr(l, "tracks.err_"+ie.Field) + ": " + ie.Msg, http.StatusBadRequest
	case errors.Is(err, tracks.ErrLegacyAudio):
		return tr(l, "tracks.legacy"), http.StatusConflict
	case errors.Is(err, tracks.ErrVideoState), errors.Is(err, tracks.ErrUploadState):
		return tr(l, "err.state"), http.StatusConflict
	}
	return "", 0
}

// trackFail answers a failed track action: 404 for unknown tracks, the tracks tab with the
// error for validation problems, 500 otherwise.
func (s *Server) trackFail(w http.ResponseWriter, r *http.Request, vid db.Video, err error) {
	if errors.Is(err, tracks.ErrNotFound) {
		if wantsJSON(r) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": tr(langFrom(r.Context()), "err.not_found")})
		} else {
			s.notFound(w, r)
		}
		return
	}
	msg, status := trackErrorText(r, err)
	if status == 0 {
		s.internal(w, r, err)
		return
	}
	if wantsJSON(r) {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	s.renderVideo(w, r, vid, videoOpts{Tab: "tracks", TrackErr: msg, Status: status})
}

func (s *Server) trackDone(w http.ResponseWriter, r *http.Request, vid db.Video, msg string, payload any) {
	if wantsJSON(r) {
		writeJSON(w, http.StatusOK, payload)
		return
	}
	redirect(w, r, "/admin/videos/"+vid.ID+"?tab=tracks", msg)
}

func formBool(r *http.Request, name string) bool {
	v := r.PostFormValue(name)
	return v == "1" || v == "on" || v == "true"
}

func formOffset(r *http.Request) (int, error) {
	v := strings.TrimSpace(r.PostFormValue("offset_ms"))
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(strings.TrimPrefix(v, "+"))
	if err != nil {
		return 0, &tracks.InputError{Field: "offset_ms", Msg: "must be a whole number of milliseconds"}
	}
	return n, nil
}

// subtitleFile reads the "file" part of a multipart form (≤ 2 MiB).
func subtitleFile(r *http.Request) ([]byte, error) {
	if err := r.ParseMultipartForm(subtitle.MaxFileBytes + (64 << 10)); err != nil { // #nosec G120 -- limitBody caps the request
		return nil, &tracks.InputError{Field: "file", Msg: "choose an SRT or WebVTT file of at most 2 MiB"}
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		return nil, &tracks.InputError{Field: "file", Msg: "choose an SRT or WebVTT file"}
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, subtitle.MaxFileBytes+1))
	if err != nil {
		return nil, &tracks.InputError{Field: "file", Msg: "the file could not be read"}
	}
	return b, nil
}

func (s *Server) addSubtitle(w http.ResponseWriter, r *http.Request) {
	vid, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	data, err := subtitleFile(r)
	if err != nil {
		s.trackFail(w, r, vid, err)
		return
	}
	off, err := formOffset(r)
	if err != nil {
		s.trackFail(w, r, vid, err)
		return
	}
	t, err := s.Tracks.AddSubtitle(r.Context(), vid, tracks.SubtitleInput{Language: r.PostFormValue("language"),
		Label: r.PostFormValue("label"), Default: formBool(r, "default"), Forced: formBool(r, "forced"), OffsetMs: off, Data: data})
	if err != nil {
		s.auditT(r, &vid.TenantID, s.actor(r), "", "track.subtitle_add", "video", vid.ID, map[string]any{"language": r.PostFormValue("language"), "error": errText(err)}, false)
		s.trackFail(w, r, vid, err)
		return
	}
	s.auditT(r, &vid.TenantID, s.actor(r), "", "track.subtitle_add", "video", vid.ID, map[string]any{"track_id": t.ID, "language": t.Language, "label": t.Label, "encoding": t.OriginalEncoding}, true)
	s.trackDone(w, r, vid, "ok.created", tracks.SubtitleJSON(t))
}

func errText(err error) string {
	if s := err.Error(); len(s) < 300 {
		return s
	}
	return err.Error()[:300]
}

func (s *Server) updateSubtitle(w http.ResponseWriter, r *http.Request) {
	vid, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	off, err := formOffset(r)
	if err != nil {
		s.trackFail(w, r, vid, err)
		return
	}
	language, label := r.PostFormValue("language"), r.PostFormValue("label")
	def, forced := formBool(r, "default"), formBool(r, "forced")
	t, err := s.Tracks.UpdateSubtitle(r.Context(), vid, chi.URLParam(r, "sid"), tracks.SubtitlePatch{
		Language: &language, Label: &label, OffsetMs: &off, Default: &def, Forced: &forced})
	if err != nil {
		s.trackFail(w, r, vid, err)
		return
	}
	s.auditT(r, &vid.TenantID, s.actor(r), "", "track.subtitle_update", "video", vid.ID, map[string]any{"track_id": t.ID,
		"language": t.Language, "label": t.Label, "offset_ms": t.OffsetMs, "default": t.IsDefault, "forced": t.IsForced}, true)
	s.trackDone(w, r, vid, "ok.saved", tracks.SubtitleJSON(t))
}

func (s *Server) replaceSubtitle(w http.ResponseWriter, r *http.Request) {
	vid, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	data, err := subtitleFile(r)
	if err != nil {
		s.trackFail(w, r, vid, err)
		return
	}
	t, err := s.Tracks.ReplaceSubtitle(r.Context(), vid, chi.URLParam(r, "sid"), data)
	if err != nil {
		s.trackFail(w, r, vid, err)
		return
	}
	s.auditT(r, &vid.TenantID, s.actor(r), "", "track.subtitle_replace", "video", vid.ID, map[string]any{"track_id": t.ID, "encoding": t.OriginalEncoding}, true)
	s.trackDone(w, r, vid, "ok.saved", tracks.SubtitleJSON(t))
}

func (s *Server) deleteSubtitle(w http.ResponseWriter, r *http.Request) {
	vid, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "sid")
	if err := s.Tracks.DeleteSubtitle(r.Context(), vid, id); err != nil {
		s.trackFail(w, r, vid, err)
		return
	}
	s.auditT(r, &vid.TenantID, s.actor(r), "", "track.subtitle_delete", "video", vid.ID, map[string]any{"track_id": id}, true)
	s.trackDone(w, r, vid, "ok.deleted", map[string]bool{"ok": true})
}

type audioCreateRequest struct {
	Language  string `json:"language"`
	Label     string `json:"label"`
	SizeBytes int64  `json:"size_bytes"`
	Default   bool   `json:"default"`
}

// createAudio registers an extra audio language and returns a tus token scoped to it (called
// by the page script and by the folder upload queue for "name.<lang>.m4a" files).
func (s *Server) createAudio(w http.ResponseWriter, r *http.Request) {
	vid, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	var req audioCreateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": tr(langFrom(r.Context()), "err.invalid")})
		return
	}
	r.Header.Set("Accept", "application/json")
	t, err := s.Tracks.CreateAudioUpload(r.Context(), vid, tracks.AudioInput{Language: req.Language, Label: req.Label, SizeBytes: req.SizeBytes, Default: req.Default})
	if err != nil {
		if errors.Is(err, video.ErrTooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": tr(langFrom(r.Context()), "tracks.err_too_large")})
			return
		}
		s.trackFail(w, r, vid, err)
		return
	}
	tok, _, err := s.Signer.Sign(auth.KindUpload, auth.Claims{VideoID: vid.ID, TenantID: vid.TenantID, TrackID: t.ID}, 24*time.Hour)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.auditT(r, &vid.TenantID, s.actor(r), "", "track.audio_add", "video", vid.ID, map[string]any{"track_id": t.ID, "language": t.Language, "label": t.Label, "size_bytes": req.SizeBytes}, true)
	writeJSON(w, http.StatusCreated, map[string]any{"track": tracks.AudioJSON(t), "token": tok, "endpoint": "/v1/uploads/"})
}

func (s *Server) updateAudio(w http.ResponseWriter, r *http.Request) {
	vid, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	p := tracks.AudioPatch{}
	if r.PostFormValue("language") != "" {
		l := r.PostFormValue("language")
		p.Language = &l
	}
	if r.PostFormValue("label") != "" {
		l := r.PostFormValue("label")
		p.Label = &l
	}
	if formBool(r, "default") {
		d := true
		p.Default = &d
	}
	t, err := s.Tracks.UpdateAudio(r.Context(), vid, chi.URLParam(r, "aid"), p)
	if err != nil {
		s.trackFail(w, r, vid, err)
		return
	}
	s.auditT(r, &vid.TenantID, s.actor(r), "", "track.audio_update", "video", vid.ID, map[string]any{"track_id": t.ID,
		"language": t.Language, "label": t.Label, "default": t.IsDefault}, true)
	s.trackDone(w, r, vid, "ok.saved", tracks.AudioJSON(t))
}

func (s *Server) deleteAudio(w http.ResponseWriter, r *http.Request) {
	vid, ok := s.trackVideo(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "aid")
	if err := s.Tracks.DeleteAudio(r.Context(), vid, id); err != nil {
		s.trackFail(w, r, vid, err)
		return
	}
	s.auditT(r, &vid.TenantID, s.actor(r), "", "track.audio_delete", "video", vid.ID, map[string]any{"track_id": id}, true)
	s.trackDone(w, r, vid, "ok.deleted", map[string]bool{"ok": true})
}

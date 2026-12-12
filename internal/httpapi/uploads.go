package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	"unicode"

	tusd "github.com/tus/tusd/v2/pkg/handler"
	expslog "golang.org/x/exp/slog"

	"media-service/internal/auth"
	"media-service/internal/logx"
	"media-service/internal/tracks"
	"media-service/internal/tusstore"
	"media-service/internal/video"
)

// AdminUploadGrants decides whether an upload token issued by the admin panel to adminID (at
// issued, for tenantID) is still valid: the user may have signed out, been disabled or lost the
// upload permission since (Phase 16).
type AdminUploadGrants interface {
	UploadGrantValid(ctx context.Context, adminID, tenantID string, issued time.Time) (bool, error)
}

// UploadDirProvider gives the directory the resumable-upload store writes into.
type UploadDirProvider interface {
	UploadsDir() (string, error)
}

// newUploadHandler mounts tusd (as a library) for resumable uploads. The upload ID is forced
// to the video ID, so the finished file lands at storage.UploadKey(videoID).
func (s *server) newUploadHandler(dirs UploadDirProvider) (http.Handler, error) {
	dir, err := dirs.UploadsDir()
	if err != nil {
		return nil, err
	}
	composer := tusstore.Composer(dir) // with a locker: see the package doc

	// tusd logs through golang.org/x/exp/slog; keep only warnings and errors from it.
	tusLog := expslog.New(expslog.NewJSONHandler(os.Stdout, &expslog.HandlerOptions{Level: expslog.LevelWarn})).
		With("service", "api", "component", "tusd")
	h, err := tusd.NewHandler(tusd.Config{
		StoreComposer: composer,
		// Relative: tusd builds each upload's Location from the request's own origin (behind the
		// proxy from X-Forwarded-Proto/Host when TRUST_PROXY_HEADERS is set). A fixed
		// PUBLIC_BASE_URL here broke clients on another origin of the same deployment (e.g. the
		// admin panel on https://…:8443 under CSP connect-src 'self').
		BasePath:                  "/v1/uploads/",
		RespectForwardedHeaders:   s.cfg.TrustProxyHeaders,
		MaxSize:                   s.cfg.MaxUploadBytes,
		DisableDownload:           true,
		DisableTermination:        true,
		DisableConcatenation:      true,
		Logger:                    tusLog,
		PreUploadCreateCallback:   s.preUploadCreate,
		PreFinishResponseCallback: s.preFinishResponse,
	})
	if err != nil {
		return nil, err
	}
	// A re-sent PATCH behind the stored offset continues instead of failing with 409 (ADR 0015).
	lg := s.log
	if lg == nil {
		lg = slog.Default()
	}
	h2 := tusstore.ResumeStalePatch(dir, lg.With("component", "tusd"), h)
	return http.StripPrefix("/v1/uploads", s.uploadAuth(h2)), nil
}

// uploadAuth authenticates tus requests with an API key or a per-video upload token and
// ensures the caller owns the upload being touched.
func (s *server) uploadAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions { // CORS preflight, answered by tusd
			next.ServeHTTP(w, r)
			return
		}
		ip := ClientIPFrom(r.Context())
		if blocked, wait := s.authFail.Blocked(ip); blocked {
			tooMany(w, r, "auth_fail", wait)
			return
		}
		unauthorized := func(w http.ResponseWriter, r *http.Request) {
			s.authFail.Allow(ip)
			unauthorized(w, r)
		}
		tok := bearerToken(r)
		var p auth.Principal
		var adminID string
		switch {
		case auth.IsAPIKey(tok):
			var err error
			p, err = s.apiKeys.Authenticate(r.Context(), tok)
			if err != nil {
				if !errors.Is(err, auth.ErrUnauthorized) {
					logx.From(r.Context()).Error("authenticate", "err", err)
					writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
					return
				}
				unauthorized(w, r)
				return
			}
		case auth.IsToken(auth.KindUpload, tok):
			c, err := s.signer.Verify(auth.KindUpload, tok)
			if err != nil {
				unauthorized(w, r)
				return
			}
			p = auth.Principal{TenantID: c.TenantID, VideoID: c.VideoID, TrackID: c.TrackID}
			if c.AdminID != "" {
				ok, err := s.adminGrantValid(r.Context(), c)
				if err != nil {
					logx.From(r.Context()).Error("check admin upload grant", "err", err)
					writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
					return
				}
				if !ok { // a genuine token of a user whose uploads were revoked: not an auth failure
					writeError(w, r, http.StatusUnauthorized, "upload_token_revoked",
						"upload permission was withdrawn (signed out, session expired, account disabled or role changed); sign in again to resume")
					return
				}
				adminID = c.AdminID
			}
		default:
			unauthorized(w, r)
			return
		}

		// Requests on an existing upload: /<id>
		if id := strings.Trim(r.URL.Path, "/"); id != "" {
			if !s.uploadVisible(r, p, id) {
				writeError(w, r, http.StatusNotFound, "not_found", "upload not found")
				return
			}
		}
		ctx := auth.WithPrincipal(r.Context(), p)
		ctx = logx.With(ctx, logx.From(ctx).With("tenant_id", p.TenantID))
		if adminID != "" && r.Method == http.MethodPatch && r.Body != nil {
			// Revocation must stop this body at once, even while it waits for the network.
			rc := http.NewResponseController(w)
			b := s.activity.Track(adminID, r.Body, func() { _ = rc.SetReadDeadline(time.Now()) })
			defer b.Done()
			r.Body = b
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// adminGrantValid checks an admin-issued upload token against its user (fail closed without a
// checker).
func (s *server) adminGrantValid(ctx context.Context, c auth.Claims) (bool, error) {
	if s.adminGrants == nil || c.IssuedAt == 0 {
		return false, nil
	}
	return s.adminGrants.UploadGrantValid(ctx, c.AdminID, c.TenantID, c.IssuedTime())
}

// uploadVisible reports whether upload id (a video, or an audio track of a video) belongs to
// the principal: a track token reaches only its track, a video token only its video, an API
// key any video or track of its tenant.
func (s *server) uploadVisible(r *http.Request, p auth.Principal, id string) bool {
	if !validUUID(id) {
		return false
	}
	switch {
	case p.TrackID != "":
		return id == p.TrackID
	case p.VideoID != "":
		if id != p.VideoID {
			return false
		}
		_, err := s.videos.Get(r.Context(), p.TenantID, id)
		return err == nil
	}
	if _, err := s.videos.Get(r.Context(), p.TenantID, id); err == nil {
		return true
	}
	if s.q == nil {
		return false
	}
	t, err := s.q.GetAudioTrack(r.Context(), id)
	return err == nil && t.TenantID == p.TenantID
}

func tusError(err error) error {
	switch {
	case errors.Is(err, video.ErrNotFound), errors.Is(err, video.ErrDeleted):
		return tusd.NewError("ERR_VIDEO_NOT_FOUND", "video not found", http.StatusNotFound)
	case errors.Is(err, video.ErrTooLarge):
		return tusd.NewError("ERR_TOO_LARGE", err.Error(), http.StatusRequestEntityTooLarge)
	case errors.Is(err, video.ErrQuotaExceeded):
		return tusd.NewError("ERR_QUOTA_EXCEEDED", err.Error(), http.StatusForbidden)
	case errors.Is(err, video.ErrUploadStarted):
		return tusd.NewError("ERR_UPLOAD_STARTED", err.Error(), http.StatusConflict)
	case errors.Is(err, video.ErrInvalidArgument):
		return tusd.NewError("ERR_INVALID_ARGUMENT", err.Error(), http.StatusBadRequest)
	default:
		return tusd.NewError("ERR_INTERNAL", "internal server error", http.StatusInternalServerError)
	}
}

func (s *server) preUploadCreate(hook tusd.HookEvent) (tusd.HTTPResponse, tusd.FileInfoChanges, error) {
	ctx := hook.Context
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_UNAUTHORIZED", "unauthorized", http.StatusUnauthorized)
	}
	if p.TrackID != "" || isTrackUpload(hook.Upload.MetaData) {
		return s.preTrackUploadCreate(hook, p)
	}
	videoID := hook.Upload.MetaData["video_id"]
	if p.VideoID != "" {
		if videoID != "" && videoID != p.VideoID {
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_TOKEN_SCOPE", "upload token is for a different video", http.StatusForbidden)
		}
		videoID = p.VideoID
	}
	if !validUUID(videoID) {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_VIDEO_ID", "Upload-Metadata must contain a valid video_id", http.StatusBadRequest)
	}
	if hook.Upload.SizeIsDeferred || hook.Upload.Size <= 0 {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_LENGTH_REQUIRED", "Upload-Length is required", http.StatusBadRequest)
	}
	if _, err := s.videos.BeginUpload(ctx, p.TenantID, videoID, hook.Upload.Size); err != nil {
		logx.From(ctx).Warn("upload rejected", "video_id", videoID, "size", hook.Upload.Size, "err", err)
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusError(err)
	}
	logx.From(ctx).Info("upload started", "video_id", videoID, "size", hook.Upload.Size)
	meta := tusd.MetaData{"video_id": videoID}
	if fn := sanitizeFilename(hook.Upload.MetaData["filename"]); fn != "" {
		meta["filename"] = fn
	}
	return tusd.HTTPResponse{}, tusd.FileInfoChanges{ID: videoID, MetaData: meta}, nil
}

// preTrackUploadCreate starts the upload of an extra audio language; the tus upload ID is the
// track ID, so the file lands at uploads/<trackID>.
func (s *server) preTrackUploadCreate(hook tusd.HookEvent, p auth.Principal) (tusd.HTTPResponse, tusd.FileInfoChanges, error) {
	ctx := hook.Context
	trackID := hook.Upload.MetaData["track_id"]
	if p.TrackID != "" {
		if trackID != "" && trackID != p.TrackID {
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_TOKEN_SCOPE", "upload token is for a different track", http.StatusForbidden)
		}
		trackID = p.TrackID
	}
	if !validUUID(trackID) || s.tracks == nil {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_TRACK_ID", "Upload-Metadata must contain a valid track_id", http.StatusBadRequest)
	}
	if hook.Upload.SizeIsDeferred || hook.Upload.Size <= 0 {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_LENGTH_REQUIRED", "Upload-Length is required", http.StatusBadRequest)
	}
	t, err := s.tracks.BeginAudioUpload(ctx, p.TenantID, trackID, hook.Upload.Size)
	if err != nil {
		logx.From(ctx).Warn("audio upload rejected", "track_id", trackID, "size", hook.Upload.Size, "err", err)
		var ie *tracks.InputError
		switch {
		case errors.Is(err, tracks.ErrNotFound):
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_TRACK_NOT_FOUND", "track not found", http.StatusNotFound)
		case errors.As(err, &ie):
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_INVALID_ARGUMENT", ie.Error(), http.StatusBadRequest)
		case errors.Is(err, tracks.ErrUploadState), errors.Is(err, tracks.ErrVideoState):
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_UPLOAD_STARTED", err.Error(), http.StatusConflict)
		}
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusError(err)
	}
	if p.VideoID != "" && t.VideoID != p.VideoID {
		return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_TOKEN_SCOPE", "upload token is for a different video", http.StatusForbidden)
	}
	logx.From(ctx).Info("audio upload started", "track_id", trackID, "video_id", t.VideoID, "size", hook.Upload.Size)
	meta := tusd.MetaData{"track_id": trackID, "video_id": t.VideoID}
	if fn := sanitizeFilename(hook.Upload.MetaData["filename"]); fn != "" {
		meta["filename"] = fn
	}
	return tusd.HTTPResponse{}, tusd.FileInfoChanges{ID: trackID, MetaData: meta}, nil
}

func (s *server) preFinishResponse(hook tusd.HookEvent) (tusd.HTTPResponse, error) {
	ctx := hook.Context
	if isTrackUpload(hook.Upload.MetaData) && s.tracks != nil {
		if err := s.tracks.CompleteAudioUpload(ctx, hook.Upload.ID); err != nil {
			logx.From(ctx).Error("complete audio upload", "track_id", hook.Upload.ID, "err", err)
			return tusd.HTTPResponse{}, tusd.NewError("ERR_INTERNAL", "internal server error", http.StatusInternalServerError)
		}
		logx.From(ctx).Info("audio upload finished", "track_id", hook.Upload.ID, "size", hook.Upload.Size)
		return tusd.HTTPResponse{}, nil
	}
	if _, err := s.videos.CompleteUpload(ctx, hook.Upload.ID, hook.Upload.Size); err != nil {
		// The bytes are safely stored; the worker's reconciler will retry the transition.
		logx.From(ctx).Error("complete upload", "video_id", hook.Upload.ID, "err", err)
		return tusd.HTTPResponse{}, tusError(err)
	}
	logx.From(ctx).Info("upload finished", "video_id", hook.Upload.ID, "size", hook.Upload.Size)
	return tusd.HTTPResponse{}, nil
}

// sanitizeFilename keeps a short, printable base name for display purposes only.
func sanitizeFilename(s string) string {
	s = path.Base(strings.ReplaceAll(s, `\`, "/"))
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) && r != '"' {
			return r
		}
		return -1
	}, s)
	if s == "." || s == "/" {
		return ""
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

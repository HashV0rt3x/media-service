package httpapi

import (
	"errors"
	"net/http"
	"os"
	"path"
	"strings"
	"unicode"

	"github.com/tus/tusd/v2/pkg/filestore"
	tusd "github.com/tus/tusd/v2/pkg/handler"
	expslog "golang.org/x/exp/slog"

	"media-service/internal/auth"
	"media-service/internal/logx"
	"media-service/internal/video"
)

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
	composer := tusd.NewStoreComposer()
	filestore.New(dir).UseIn(composer)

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
	return http.StripPrefix("/v1/uploads", s.uploadAuth(h)), nil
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
			p = auth.Principal{TenantID: c.TenantID, VideoID: c.VideoID}
		default:
			unauthorized(w, r)
			return
		}

		// Requests on an existing upload: /<id>
		if id := strings.Trim(r.URL.Path, "/"); id != "" {
			if !validUUID(id) || (p.VideoID != "" && p.VideoID != id) {
				writeError(w, r, http.StatusNotFound, "not_found", "upload not found")
				return
			}
			if _, err := s.videos.Get(r.Context(), p.TenantID, id); err != nil {
				serviceError(w, r, err)
				return
			}
		}
		ctx := auth.WithPrincipal(r.Context(), p)
		ctx = logx.With(ctx, logx.From(ctx).With("tenant_id", p.TenantID))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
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

func (s *server) preFinishResponse(hook tusd.HookEvent) (tusd.HTTPResponse, error) {
	ctx := hook.Context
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

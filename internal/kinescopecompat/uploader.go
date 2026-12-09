package kinescopecompat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/tus/tusd/v2/pkg/filestore"
	tusd "github.com/tus/tusd/v2/pkg/handler"
	expslog "golang.org/x/exp/slog"

	"media-service/internal/db"
	"media-service/internal/kinescopecompat/kstatus"
	"media-service/internal/storage"
	"media-service/internal/tusstore"
	"media-service/internal/video"
)

// The uploader host (contract §11): /v2/init, /v2/upload/<id> (tus HEAD/PATCH or one plain POST,
// no token — the random id in the URL is the permission), /v2/video (raw body, X-Video-URL,
// X-Replace-Video-ID) and /v2/poster. Every path ends in the same video lifecycle as native
// uploads (video.Service.BeginUpload/CompleteUpload → transcode).

const uploadTTL = 24 * time.Hour

type uploader struct {
	*api
	store  *filestore.FileStore
	tus    http.Handler
	base   string // https://<COMPAT_UPLOADER_HOST>
	maxB   int64
	public func(http.Handler) http.Handler
}

// NewUploader returns the handler for COMPAT_UPLOADER_HOST.
func NewUploader(d Deps) (http.Handler, error) {
	a := newAPI(d)
	dir, err := d.Uploads.UploadsDir()
	if err != nil {
		return nil, err
	}
	fs := filestore.New(dir)
	u := &uploader{api: a, store: &fs, base: strings.TrimSuffix(d.UploaderBaseURL, "/"), maxB: d.MaxUploadBytes}
	composer := tusstore.Composer(dir) // same locker as /v1/uploads on this directory
	tusLog := expslog.New(expslog.NewJSONHandler(os.Stdout, &expslog.HandlerOptions{Level: expslog.LevelWarn})).
		With("service", "api", "component", "tusd-compat")
	h, err := tusd.NewHandler(tusd.Config{
		StoreComposer: composer, BasePath: "/v2/upload/", MaxSize: d.MaxUploadBytes,
		DisableDownload: true, DisableTermination: true, DisableConcatenation: true, Logger: tusLog,
		// uploads are created by /v2/init only; a tus POST is never routed here, refuse it anyway
		PreUploadCreateCallback: func(tusd.HookEvent) (tusd.HTTPResponse, tusd.FileInfoChanges, error) {
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_NOT_ALLOWED", "create uploads with /v2/init", http.StatusForbidden)
		},
		PreFinishResponseCallback: u.tusFinished,
	})
	if err != nil {
		return nil, err
	}
	u.tus = tusstore.ResumeStalePatch(dir, slog.Default().With("service", "api", "component", "tusd-compat"), h)
	limit := d.PublicLimit
	u.public = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit != nil {
				if ok, wait := limit.Allow("compat-upload:" + a.clientIP(r.Context())); !ok {
					retryAfter(w, wait)
					writeErr(w, r, &apiError{Status: http.StatusTooManyRequests, Code: codeRateLimited, Message: "rate limit exceeded"})
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}

	r := chi.NewRouter()
	r.NotFound(func(w http.ResponseWriter, r *http.Request) { writeErr(w, r, errNotFound()) })
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, r, &apiError{Status: http.StatusMethodNotAllowed, Code: codeMethod, Message: "method not allowed"})
	})
	r.With(u.public).HandleFunc("/v2/upload/{upload_id}", u.upload)
	r.Group(func(r chi.Router) {
		r.Use(a.authenticate)
		r.Post("/v2/init", u.initUpload)
		r.Post("/v2/video", u.uploadVideo)
		r.Post("/v2/poster", u.posterByURL)
		r.HandleFunc("/additional-material", notSupported("additional materials"))
	})
	return r, nil
}

type uploadedJSON struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Progress  int    `json:"progress"`
	PlayLink  string `json:"play_link"`
}

func (u *uploader) uploadedView(ctx context.Context, v db.Video) (uploadedJSON, error) {
	t, err := u.q.GetTenant(ctx, v.TenantID)
	if err != nil {
		return uploadedJSON{}, err
	}
	f, err := u.loadForest(ctx, t)
	if err != nil {
		return uploadedJSON{}, err
	}
	project, _ := f.place(v.FolderID)
	st := video.State{Status: video.Status(v.Status), Partial: v.Partial}
	return uploadedJSON{ID: v.ID, ProjectID: project, Title: v.Title, Status: kstatus.Of(st, v.FailureReason, t.CompatStrictDone),
		Progress: kstatus.Progress(st, 0, 0), PlayLink: u.playerBase + "/" + v.ID}, nil
}

func uploadErr(err error) error {
	switch {
	case errors.Is(err, video.ErrTooLarge):
		return &apiError{Status: http.StatusRequestEntityTooLarge, Code: codeTooLarge, Message: err.Error()}
	case errors.Is(err, video.ErrQuotaExceeded):
		return &apiError{Status: http.StatusForbidden, Code: 100106, Message: err.Error()}
	case errors.Is(err, video.ErrUploadStarted):
		return errConflict(err.Error())
	}
	return videoErr(err)
}

// target resolves parent_id / X-Parent-ID (a project or a folder) to our folder id.
func (u *uploader) target(r *http.Request, raw string) (db.Tenant, *string, error) {
	t, err := u.tenant(r)
	if err != nil {
		return t, nil, err
	}
	if raw == "" {
		return t, nil, errValidation("parent_id", "required", "parent_id (a project or folder id) is required")
	}
	id, err := parseID("parent_id", raw)
	if err != nil {
		return t, nil, err
	}
	f, err := u.loadForest(r.Context(), t)
	if err != nil {
		return t, nil, err
	}
	if f.hasProject(id) {
		return t, f.projectRootParent(id), nil
	}
	if _, ok := f.byID[id]; ok {
		return t, &id, nil
	}
	return t, nil, &apiError{Status: http.StatusBadRequest, Code: codeFolderNotFound, Message: "folder not found",
		Invalid: []invalidParam{{Name: "parent_id", Reason: "not exists", Message: "parent_id is not a project or folder of this workspace"}}}
}

// newVideo creates the video of a new upload with its descriptive fields.
func (u *uploader) newVideo(r *http.Request, t db.Tenant, folderID *string, title, description, subtitle string) (db.Video, error) {
	if strings.TrimSpace(title) == "" {
		return db.Video{}, errValidation("title", "required", "title is required")
	}
	v, _, err := u.videos.CreateIn(r.Context(), video.CreateParams{TenantID: t.ID, FolderID: folderID, Title: title})
	if err != nil {
		return v, uploadErr(err)
	}
	if description != "" || subtitle != "" {
		p := video.DetailsPatch{}
		if description != "" {
			p.Description = &description
		}
		if subtitle != "" {
			p.Subtitle = &subtitle
		}
		if v, err = u.videos.UpdateDetails(r.Context(), t.ID, v.ID, p); err != nil {
			return v, uploadErr(err)
		}
	}
	return v, nil
}

// startReplace reserves version N+1 of a video for a replacement (contract §11.3).
func (u *uploader) startReplace(ctx context.Context, v db.Video) error {
	if !playable(v) {
		return errConflict("only a ready video can be replaced")
	}
	n, err := u.q.CountUploadedAudio(ctx, v.ID)
	if err != nil {
		return err
	}
	if n > 0 {
		return errConflict("this video has separately uploaded audio languages, which would not match a new file; remove them first")
	}
	_ = u.q.DropStaleReplacement(ctx, v.ID)
	version := v.Version + 1
	if _, err := u.q.StartReplacement(ctx, db.StartReplacementParams{VideoID: v.ID, TenantID: v.TenantID, Version: version}); errors.Is(err, pgx.ErrNoRows) {
		return &apiError{Status: http.StatusConflict, Code: codeEditRunning, Message: "the video is already being replaced"}
	} else if err != nil {
		return err
	}
	// the replacement file is written where the source was (the current renditions keep playing)
	_ = u.api.store.Delete(ctx, storage.UploadKey(v.ID))
	_ = u.api.store.Delete(ctx, storage.UploadKey(v.ID)+".info")
	return nil
}

// session records a compat upload and, when the size is known, creates the tus upload the
// client will PATCH (its tus id is the video id, so the file lands at storage.UploadKey).
func (u *uploader) session(ctx context.Context, v db.Video, size *int64, replace bool, sourceURL *string, filename string) (db.CompatUpload, error) {
	up, err := u.q.CreateCompatUpload(ctx, db.CreateCompatUploadParams{TenantID: v.TenantID, VideoID: v.ID, SizeBytes: size,
		Replace: replace, SourceUrl: sourceURL, ExpiresAt: u.now().Add(uploadTTL)})
	if err != nil || size == nil {
		return up, err
	}
	meta := tusd.MetaData{"video_id": v.ID, "compat_upload": up.ID}
	if filename != "" {
		meta["filename"] = sanitizeName(filename)
	}
	if _, err := u.store.NewUpload(ctx, tusd.FileInfo{ID: v.ID, Size: *size, MetaData: meta}); err != nil {
		return up, err
	}
	return up, nil
}

func sanitizeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, s)
	if len(s) > 255 {
		s = s[:255]
	}
	return s
}

// finish runs when the whole file is stored: a new video continues like a native upload, a
// replacement goes to the replace job.
func (u *uploader) finish(ctx context.Context, up db.CompatUpload, size int64) error {
	if up.CompletedAt != nil {
		return nil
	}
	if up.Replace {
		r, err := u.q.GetReplacement(ctx, up.VideoID)
		if err != nil {
			return errConflict("the replacement was cancelled")
		}
		return pgx.BeginFunc(ctx, u.pool, func(tx pgx.Tx) error {
			q := u.q.WithTx(tx)
			if err := q.SetReplacementStatus(ctx, db.SetReplacementStatusParams{VideoID: up.VideoID, Status: "processing"}); err != nil {
				return err
			}
			if err := q.CompleteCompatUpload(ctx, up.ID); err != nil {
				return err
			}
			return u.jobs.EnqueueReplace(ctx, tx, up.VideoID, r.Version)
		})
	}
	if _, err := u.videos.CompleteUpload(ctx, up.VideoID, size); err != nil {
		return uploadErr(err)
	}
	return u.q.CompleteCompatUpload(ctx, up.ID)
}

func (u *uploader) tusFinished(hook tusd.HookEvent) (tusd.HTTPResponse, error) {
	ctx := hook.Context
	up, err := u.q.GetCompatUpload(ctx, hook.Upload.MetaData["compat_upload"])
	if err == nil {
		err = u.finish(ctx, up, hook.Upload.Size)
	}
	if err != nil {
		return tusd.HTTPResponse{}, tusd.NewError("ERR_FINISH", "upload could not be completed", http.StatusInternalServerError)
	}
	return tusd.HTTPResponse{}, nil
}

// receive writes a request body as the whole file of an upload (plain POST, /v2/video).
func (u *uploader) receive(ctx context.Context, body io.Reader, up db.CompatUpload, size int64) error {
	upl, err := u.store.GetUpload(ctx, up.VideoID)
	if err != nil {
		return err
	}
	info, err := upl.GetInfo(ctx)
	if err != nil {
		return err
	}
	if info.Offset != 0 {
		return errConflict("this upload has already received data; continue it with tus")
	}
	n, err := upl.WriteChunk(ctx, 0, io.LimitReader(body, size))
	if err != nil {
		return err
	}
	var extra [1]byte
	if m, _ := body.Read(extra[:]); m > 0 {
		return &apiError{Status: http.StatusRequestEntityTooLarge, Code: codeTooLarge, Message: "body is larger than the declared filesize"}
	}
	if n != size {
		return errValidation("body", "size", "body is shorter than the declared size ("+strconv.FormatInt(n, 10)+" of "+strconv.FormatInt(size, 10)+" bytes)")
	}
	if err := upl.FinishUpload(ctx); err != nil {
		return err
	}
	return u.finish(ctx, up, size)
}

type initRequest struct {
	Type        *string          `json:"type"`
	ParentID    *string          `json:"parent_id"`
	Title       *string          `json:"title"`
	VideoID     *string          `json:"video_id"`
	Filesize    *int64           `json:"filesize"`
	Filename    *string          `json:"filename"`
	Subtitle    *string          `json:"subtitle"`
	Description *string          `json:"description"`
	ClientIP    *string          `json:"client_ip"` // accepted, ignored (one region)
	Preview     *json.RawMessage `json:"preview"`
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (u *uploader) initUpload(w http.ResponseWriter, r *http.Request) {
	var in initRequest
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	if in.Preview != nil && string(*in.Preview) != "null" {
		writeErr(w, r, errNotSupported("preview clips"))
		return
	}
	if in.Filesize != nil && (*in.Filesize <= 0 || *in.Filesize > u.maxB) {
		writeErr(w, r, &apiError{Status: http.StatusRequestEntityTooLarge, Code: codeTooLarge, Message: "filesize must be between 1 byte and " + strconv.FormatInt(u.maxB, 10)})
		return
	}
	ctx := r.Context()
	var v db.Video
	replace := false
	switch str(in.Type) {
	case "video":
		t, folderID, err := u.target(r, str(in.ParentID))
		if err != nil {
			writeErr(w, r, err)
			return
		}
		if v, err = u.newVideo(r, t, folderID, str(in.Title), str(in.Description), str(in.Subtitle)); err != nil {
			writeErr(w, r, err)
			return
		}
		if in.Filesize != nil {
			if v, err = u.videos.BeginUpload(ctx, t.ID, v.ID, *in.Filesize); err != nil {
				_ = u.videos.Delete(context.WithoutCancel(ctx), t.ID, v.ID)
				writeErr(w, r, uploadErr(err))
				return
			}
		}
	case "replace":
		if in.VideoID == nil {
			writeErr(w, r, errValidation("video_id", "required", "video_id is required for type replace"))
			return
		}
		var err error
		if v, err = u.resolveVideo(ctx, principal(r).TenantID, *in.VideoID); err != nil {
			writeErr(w, r, err)
			return
		}
		if err := u.startReplace(ctx, v); err != nil {
			writeErr(w, r, err)
			return
		}
		replace = true
	case "attachment":
		writeErr(w, r, errNotSupported("attachments (additional materials)"))
		return
	default:
		writeErr(w, r, errValidation("type", "oneof", "type must be video, attachment or replace"))
		return
	}
	up, err := u.session(ctx, v, in.Filesize, replace, nil, str(in.Filename))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, map[string]string{"id": v.ID, "endpoint": u.base + "/v2/upload/" + up.ID})
}

// upload serves the returned endpoint: tus HEAD/PATCH/OPTIONS, or one plain POST of the file.
func (u *uploader) upload(w http.ResponseWriter, r *http.Request) {
	id, err := parseID("upload_id", chi.URLParam(r, "upload_id"))
	if err != nil {
		writeErr(w, r, errNotFound())
		return
	}
	up, err := u.q.GetCompatUpload(r.Context(), id)
	if err != nil || up.CompletedAt != nil || u.now().After(up.ExpiresAt) || up.SourceUrl != nil {
		writeErr(w, r, errNotFound())
		return
	}
	switch r.Method {
	case http.MethodHead, http.MethodPatch, http.MethodOptions:
		if up.SizeBytes == nil && r.Method != http.MethodOptions {
			writeErr(w, r, errValidation("filesize", "required", "resumable upload needs filesize in /v2/init"))
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path, r2.URL.RawPath = "/"+up.VideoID, "" // tusd reads the id from the stripped path
		u.tus.ServeHTTP(w, r2)
	case http.MethodPost:
		size := r.ContentLength
		if up.SizeBytes != nil {
			size = *up.SizeBytes
		} else {
			if size <= 0 {
				writeErr(w, r, errValidation("Content-Length", "required", "Content-Length is required"))
				return
			}
			if _, err := u.videos.BeginUpload(r.Context(), up.TenantID, up.VideoID, size); err != nil {
				writeErr(w, r, uploadErr(err))
				return
			}
			s := size
			up.SizeBytes = &s
			if _, err := u.store.NewUpload(r.Context(), tusd.FileInfo{ID: up.VideoID, Size: size,
				MetaData: tusd.MetaData{"video_id": up.VideoID, "compat_upload": up.ID}}); err != nil {
				writeErr(w, r, err)
				return
			}
		}
		if err := u.receive(r.Context(), r.Body, up, size); err != nil {
			writeErr(w, r, err)
			return
		}
		v, err := u.videos.GetAny(r.Context(), up.VideoID)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		out, err := u.uploadedView(r.Context(), v)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeData(w, out)
	default:
		writeErr(w, r, &apiError{Status: http.StatusMethodNotAllowed, Code: codeMethod, Message: "method not allowed"})
	}
}

// uploadVideo is the single-request upload (contract §11.2).
func (u *uploader) uploadVideo(w http.ResponseWriter, r *http.Request) {
	h := r.Header
	if h.Get("X-Video-Trim") != "" {
		writeErr(w, r, errNotSupported("trimming on upload (X-Video-Trim)"))
		return
	}
	ctx := r.Context()
	title, desc, sourceURL := h.Get("X-Video-Title"), h.Get("X-Video-Description"), h.Get("X-Video-URL")
	if sourceURL != "" {
		if _, err := u.fetch.Validate(sourceURL); err != nil {
			if strings.Contains(err.Error(), "not supported") {
				writeErr(w, r, errNotSupported("YouTube and other page links (X-Video-URL must be a direct file link)"))
				return
			}
			writeErr(w, r, errValidation("X-Video-URL", "url", err.Error()))
			return
		}
	}
	var v db.Video
	replace := h.Get("X-Replace-Video-ID") != ""
	if replace {
		var err error
		if v, err = u.resolveVideo(ctx, principal(r).TenantID, h.Get("X-Replace-Video-ID")); err != nil {
			writeErr(w, r, err)
			return
		}
		if strings.TrimSpace(title) == "" {
			writeErr(w, r, errValidation("X-Video-Title", "required", "X-Video-Title is required"))
			return
		}
		if err := u.startReplace(ctx, v); err != nil {
			writeErr(w, r, err)
			return
		}
		p := video.DetailsPatch{Title: &title} // the title is always replaced, the description only if given
		if desc != "" {
			p.Description = &desc
		}
		if v, err = u.videos.UpdateDetails(ctx, v.TenantID, v.ID, p); err != nil {
			_ = u.q.DeleteReplacement(context.WithoutCancel(ctx), v.ID)
			writeErr(w, r, uploadErr(err))
			return
		}
	} else {
		t, folderID, err := u.target(r, h.Get("X-Parent-ID"))
		if err != nil {
			writeErr(w, r, err)
			return
		}
		if v, err = u.newVideo(r, t, folderID, title, desc, ""); err != nil {
			writeErr(w, r, err)
			return
		}
	}
	if sourceURL != "" {
		err := pgx.BeginFunc(ctx, u.pool, func(tx pgx.Tx) error {
			up, err := u.q.WithTx(tx).CreateCompatUpload(ctx, db.CreateCompatUploadParams{TenantID: v.TenantID, VideoID: v.ID,
				Replace: replace, SourceUrl: &sourceURL, ExpiresAt: u.now().Add(uploadTTL)})
			if err != nil {
				return err
			}
			return u.jobs.EnqueueURLImport(ctx, tx, up.ID)
		})
		if err != nil {
			writeErr(w, r, err)
			return
		}
	} else {
		size := r.ContentLength
		if size <= 0 {
			u.abandon(ctx, v, replace)
			writeErr(w, r, errValidation("Content-Length", "required", "send the file as the body with Content-Length, or X-Video-URL"))
			return
		}
		if size > u.maxB {
			u.abandon(ctx, v, replace)
			writeErr(w, r, &apiError{Status: http.StatusRequestEntityTooLarge, Code: codeTooLarge, Message: "file is larger than allowed"})
			return
		}
		if !replace {
			if _, err := u.videos.BeginUpload(ctx, v.TenantID, v.ID, size); err != nil {
				u.abandon(ctx, v, replace)
				writeErr(w, r, uploadErr(err))
				return
			}
		}
		up, err := u.session(ctx, v, &size, replace, nil, h.Get("X-File-Name"))
		if err == nil {
			err = u.receive(ctx, r.Body, up, size)
		}
		if err != nil {
			u.abandon(ctx, v, replace)
			writeErr(w, r, err)
			return
		}
	}
	v, err := u.videos.GetAny(ctx, v.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out, err := u.uploadedView(ctx, v)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, out)
}

// abandon undoes a single-request upload that failed before the file was complete.
func (u *uploader) abandon(ctx context.Context, v db.Video, replace bool) {
	bg := context.WithoutCancel(ctx)
	if replace {
		_ = u.q.DeleteReplacement(bg, v.ID)
		return
	}
	_ = u.videos.Delete(bg, v.TenantID, v.ID)
}

// posterByURL is /v2/poster: a poster image fetched from X-Poster-URL (documented for live
// events; we accept it for videos).
func (u *uploader) posterByURL(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v, err := u.resolveVideo(ctx, principal(r).TenantID, r.Header.Get("X-Video-ID"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	src := r.Header.Get("X-Poster-URL")
	if _, err := u.fetch.Validate(src); err != nil {
		writeErr(w, r, errValidation("X-Poster-URL", "url", err.Error()))
		return
	}
	var p db.Poster
	err = pgx.BeginFunc(ctx, u.pool, func(tx pgx.Tx) error {
		var err error
		if p, err = u.q.WithTx(tx).CreatePosterFromURL(ctx, db.CreatePosterFromURLParams{TenantID: v.TenantID, VideoID: v.ID, SourceUrl: &src}); err != nil {
			return err
		}
		return u.jobs.EnqueuePoster(ctx, tx, p.ID)
	})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, u.posterView(p))
}

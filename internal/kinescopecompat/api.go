// Package kinescopecompat is the Kinescope-compatible API (docs/kinescope-compat/contract.md):
// separate handlers mounted on their own hosts that translate the documented Kinescope interface
// to our services (internal/video, internal/folder, internal/tracks, internal/webhook). It holds
// no business rules of its own beyond the translation; our security (tenant isolation, scopes,
// signed media URLs, domain rules, rate limits) stays on.
package kinescopecompat

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	docssite "media-service/docs-site"
	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/fetch"
	"media-service/internal/folder"
	"media-service/internal/logx"
	"media-service/internal/playlink"
	"media-service/internal/ratelimit"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/video"
	"media-service/internal/webhook"
)

// Jobs schedules background work inside the caller's transaction (queue.River).
type Jobs interface {
	EnqueuePoster(ctx context.Context, tx pgx.Tx, posterID string) error
	EnqueueURLImport(ctx context.Context, tx pgx.Tx, uploadID string) error
	EnqueueReplace(ctx context.Context, tx pgx.Tx, videoID string, version int32) error
}

// UploadDirProvider gives the directory of the resumable-upload store (storage.LocalFS).
type UploadDirProvider interface {
	UploadsDir() (string, error)
}

// Deps are the services the compatibility layer translates to.
type Deps struct {
	Pool    *pgxpool.Pool
	Videos  *video.Service
	Tracks  *tracks.Service
	Store   storage.Storage
	Links   *auth.SecureLinker
	Sealer  *webhook.Sealer
	Jobs    Jobs
	Tokens  *auth.CompatTokenAuthenticator
	Signer  *auth.Signer      // player host: verifies signed embed tokens
	Fetch   *fetch.Fetcher    // URL validation for X-Video-URL / X-Poster-URL
	Uploads UploadDirProvider // uploader host only

	PlayerBaseURL       string        // https://<COMPAT_PLAYER_HOST> (play/embed links, stable hls_link)
	MediaBaseURL        string        // PUBLIC_BASE_URL: signed /hls/ URLs served by nginx
	LinkTTL             time.Duration // lifetime of signed links in responses
	WebhookAllowPrivate bool
	UploaderBaseURL     string             // https://<COMPAT_UPLOADER_HOST> (upload endpoints)
	MaxUploadBytes      int64              // global cap per file
	PublicLimit         *ratelimit.Limiter // per client IP on token-less upload endpoints

	TokenLimit    *ratelimit.Limiter // requests per token
	AuthFailLimit *ratelimit.Limiter // failed authentications per client IP
	ClientIP      func(context.Context) string
	Now           func() time.Time
	// PageLinks mints the player page's short-lived HLS links and limits their refresh (Phase
	// 18), shared with the main host; nil: one with the defaults.
	PageLinks *playlink.Minter
}

type api struct {
	pool       *pgxpool.Pool
	q          *db.Queries
	videos     *video.Service
	folders    *folder.Service
	tracks     *tracks.Service
	store      storage.Storage
	links      *auth.SecureLinker
	sealer     *webhook.Sealer
	jobs       Jobs
	fetch      *fetch.Fetcher
	tokens     *auth.CompatTokenAuthenticator
	playerBase string
	mediaBase  string
	linkTTL    time.Duration
	allowPriv  bool
	tokenLimit *ratelimit.Limiter
	authFail   *ratelimit.Limiter
	clientIP   func(context.Context) string
	now        func() time.Time
}

func newAPI(d Deps) *api {
	a := &api{pool: d.Pool, q: db.New(d.Pool), videos: d.Videos, folders: folder.New(d.Pool), tracks: d.Tracks,
		store: d.Store, links: d.Links, sealer: d.Sealer, jobs: d.Jobs, fetch: d.Fetch, tokens: d.Tokens,
		playerBase: strings.TrimSuffix(d.PlayerBaseURL, "/"), mediaBase: strings.TrimSuffix(d.MediaBaseURL, "/"),
		linkTTL: d.LinkTTL, allowPriv: d.WebhookAllowPrivate, tokenLimit: d.TokenLimit, authFail: d.AuthFailLimit,
		clientIP: d.ClientIP, now: d.Now}
	if a.linkTTL <= 0 {
		a.linkTTL = 4 * time.Hour
	}
	if a.now == nil {
		a.now = time.Now
	}
	if a.tokenLimit == nil {
		a.tokenLimit = ratelimit.New(20, 40)
	}
	if a.authFail == nil {
		a.authFail = ratelimit.New(0.2, 10)
	}
	if a.fetch == nil {
		a.fetch = fetch.New(false)
	}
	if a.clientIP == nil {
		a.clientIP = func(context.Context) string { return "" }
	}
	return a
}

// NewAPI returns the handler for COMPAT_API_HOST.
func NewAPI(d Deps) http.Handler {
	a := newAPI(d)
	r := chi.NewRouter()
	r.NotFound(func(w http.ResponseWriter, r *http.Request) { writeErr(w, r, errNotFound()) })
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, r, &apiError{Status: http.StatusMethodNotAllowed, Code: codeMethod, Message: "method not allowed"})
	})
	r.Method(http.MethodGet, "/docs", docssite.Handler()) // customer documentation (also on the main host)
	r.Method(http.MethodHead, "/docs", docssite.Handler())
	r.Group(func(r chi.Router) {
		r.Use(a.authenticate)
		r.Get("/v1/projects", a.listProjects)
		r.Post("/v1/projects", a.createProject)
		r.Get("/v1/projects/{project_id}", a.getProject)
		r.Put("/v1/projects/{project_id}", a.updateProject)
		r.Delete("/v1/projects/{project_id}", a.deleteProject)
		r.Get("/v1/projects/{project_id}/folders", a.listFolders)
		r.Post("/v1/projects/{project_id}/folders", a.createFolder)
		r.Get("/v1/projects/{project_id}/folders/{folder_id}", a.getFolder)
		r.Put("/v1/projects/{project_id}/folders/{folder_id}", a.updateFolder)
		r.Delete("/v1/projects/{project_id}/folders/{folder_id}", a.deleteFolder)

		r.Get("/v1/videos", a.listVideos)
		r.Get("/v1/videos/{video_id}", a.getVideo)
		r.Patch("/v1/videos/{video_id}", a.updateVideo)
		r.Delete("/v1/videos/{video_id}", a.deleteVideo)
		r.Put("/v1/videos/{video_id}/move", a.moveVideo)

		r.Get("/v1/videos/{video_id}/subtitles", a.listSubtitles)
		r.Post("/v1/videos/{video_id}/subtitles", a.addSubtitle)
		r.Patch("/v1/videos/{video_id}/subtitles/reorder", a.reorderSubtitles)
		r.Get("/v1/videos/{video_id}/subtitles/{subtitle_id}", a.getSubtitle)
		r.Patch("/v1/videos/{video_id}/subtitles/{subtitle_id}", a.updateSubtitle)
		r.Delete("/v1/videos/{video_id}/subtitles/{subtitle_id}", a.deleteSubtitle)

		r.Get("/v1/videos/{video_id}/posters", a.listPosters)
		r.Post("/v1/videos/{video_id}/posters", a.createPosterByTime)
		r.Get("/v1/videos/{video_id}/posters/{poster_id}", a.getPoster)
		r.Delete("/v1/videos/{video_id}/posters/{poster_id}", a.deletePoster)
		r.Post("/v1/videos/{video_id}/posters/{poster_id}/active", a.setActivePoster)

		r.Get("/v1/privacy-domains", a.listPrivacyDomains)
		r.Post("/v1/privacy-domains", a.createPrivacyDomain)
		r.Put("/v1/privacy-domains/{domain_id}", a.updatePrivacyDomain)
		r.Delete("/v1/privacy-domains/{domain_id}", a.deletePrivacyDomain)

		r.Get("/v1/webhooks", a.listWebhooks)
		r.Post("/v1/webhooks", a.createWebhook)
		r.Put("/v1/webhooks/{webhook_id}", a.updateWebhook)
		r.Delete("/v1/webhooks/{webhook_id}", a.deleteWebhook)

		for _, o := range outOfScopeAPI {
			r.HandleFunc(o.pattern, notSupported(o.feature))
		}
	})
	return r
}

// outOfScopeAPI lists Kinescope API paths we answer with 501 / 501501 (contract §14). The
// contract tests call every `x-out-of-scope` entry of the OpenAPI file against these.
var outOfScopeAPI = []struct{ pattern, feature string }{
	{"/v1/videos/{video_id}/copy", "copy video"},
	{"/v1/videos/{video_id}/cut", "cut video"},
	{"/v1/videos/{video_id}/concat", "concat video"},
	{"/v1/videos/{video_id}/chapters", "chapters"},
	{"/v1/videos/{video_id}/unique-codes", "unique codes"},
	{"/v1/videos/{video_id}/unique-codes/*", "unique codes"},
	{"/v1/videos/{video_id}/annotations", "annotations"},
	{"/v1/videos/{video_id}/annotations/*", "annotations"},
	{"/v1/videos/{video_id}/subtitles/auto", "automatic subtitles"},
	{"/v1/videos/{video_id}/subtitles/{subtitle_id}/copy", "subtitle copy"},
	{"/v1/additional-materials*", "additional materials"},
	{"/v1/players*", "players"},
	{"/v1/access-tokens*", "access tokens API (tokens are issued by the operator)"},
	{"/v1/drm*", "DRM"},
	{"/v1/live*", "live"},
	{"/v2/live*", "live"},
	{"/v1/speak*", "Speak"},
	{"/v1/analytics*", "analytics"},
	{"/v1/billing*", "billing"},
	{"/v1/cdn*", "CDN zones"},
	{"/v1/playlists*", "playlists"},
	{"/v1/tags*", "tags"},
	{"/v1/dictionaries*", "dictionaries"},
}

func notSupported(feature string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { writeErr(w, r, errNotSupported(feature)) }
}

type principalKey struct{}

func principal(r *http.Request) auth.CompatPrincipal {
	p, _ := r.Context().Value(principalKey{}).(auth.CompatPrincipal)
	return p
}

func retryAfter(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(max(wait.Seconds(), 1)))))
}

// authenticate checks the Bearer token (contract §2), its scope for the method, and the token's
// rate limit. Failed attempts are limited per client IP.
func (a *api) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := a.clientIP(r.Context())
		if blocked, wait := a.authFail.Blocked("compat:" + ip); blocked {
			retryAfter(w, wait)
			writeErr(w, r, &apiError{Status: http.StatusTooManyRequests, Code: codeRateLimited, Message: "too many failed authentication attempts"})
			return
		}
		h := r.Header.Get("Authorization")
		if h == "" {
			writeErr(w, r, &apiError{Status: http.StatusBadRequest, Code: codeNoAuthHeader, Message: "authorization header not found"})
			return
		}
		scheme, tok, _ := strings.Cut(h, " ")
		var p auth.CompatPrincipal
		err := auth.ErrUnauthorized
		if strings.EqualFold(scheme, "Bearer") {
			p, err = a.tokens.Authenticate(r.Context(), strings.TrimSpace(tok))
		}
		if errors.Is(err, auth.ErrUnauthorized) {
			a.authFail.Allow("compat:" + ip)
			logx.From(r.Context()).Warn("compat auth failed", "client_ip", ip)
			writeErr(w, r, &apiError{Status: http.StatusUnauthorized, Code: codeUnauthorized, Message: "unauthorized"})
			return
		}
		if err != nil {
			writeErr(w, r, err)
			return
		}
		need := auth.ScopeWrite
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			need = auth.ScopeRead
		case http.MethodDelete:
			need = auth.ScopeDelete
		}
		if !p.Can(need) {
			writeErr(w, r, &apiError{Status: http.StatusForbidden, Code: codeAccessDenied, Message: "access denied",
				Detail: "the token does not have the " + need + " permission"})
			return
		}
		if ok, wait := a.tokenLimit.Allow(p.TokenID); !ok {
			retryAfter(w, wait)
			writeErr(w, r, &apiError{Status: http.StatusTooManyRequests, Code: codeRateLimited, Message: "rate limit exceeded"})
			return
		}
		ctx := context.WithValue(r.Context(), principalKey{}, p)
		ctx = logx.With(ctx, logx.From(ctx).With("tenant_id", p.TenantID, "compat_token_id", p.TokenID))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// tenant loads the caller's tenant (settings decide status mapping and hls_link).
func (a *api) tenant(r *http.Request) (db.Tenant, error) {
	return a.q.GetTenant(r.Context(), principal(r).TenantID)
}

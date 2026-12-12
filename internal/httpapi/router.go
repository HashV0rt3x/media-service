// Package httpapi contains the HTTP handlers, middleware and routing of the API server.
package httpapi

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	docssite "media-service/docs-site"
	"media-service/internal/auth"
	"media-service/internal/config"
	"media-service/internal/db"
	"media-service/internal/playlink"
	"media-service/internal/tracks"
	"media-service/internal/uploadactivity"
	"media-service/internal/video"
	"media-service/internal/webhook"
)

// Deps are the dependencies of the API router.
type Deps struct {
	Config  *config.Config
	Log     *slog.Logger
	DB      Pinger
	Videos  *video.Service
	APIKeys APIKeyAuthenticator
	Signer  *auth.Signer
	Links   *auth.SecureLinker
	Uploads UploadDirProvider
	// Webhooks (optional in tests without webhook routes).
	Pool     *pgxpool.Pool
	Sealer   *webhook.Sealer
	Webhooks *webhook.Publisher
	// Tracks manages audio and subtitle tracks (optional in tests without track routes).
	Tracks *tracks.Service
	// Admin is the /admin UI handler (optional).
	Admin http.Handler
	// AdminGrants checks upload tokens issued by the admin panel (they carry the user's id);
	// without it such tokens are refused. UploadActivity tracks their request bodies (session
	// keepalive, immediate revocation). Both optional.
	AdminGrants    AdminUploadGrants
	UploadActivity *uploadactivity.Registry
	// CompatHosts serves the Kinescope-compatible API on its own host names (Phase 14;
	// optional): host[:port] → handler. Requests to these hosts never reach the routes below.
	CompatHosts map[string]http.Handler
	// PageLinks mints the embed page's short-lived HLS links and limits their refresh (Phase 18).
	// Shared with the admin and the compat player host; nil: one from Config.
	PageLinks *playlink.Minter
}

// NewPageLinks returns the Minter for cfg (HLS_LINK_TTL and the refresh limits).
func NewPageLinks(cfg *config.Config, links *auth.SecureLinker) *playlink.Minter {
	return playlink.New(playlink.Config{Links: links, TTL: cfg.HLSLinkTTL,
		IPRPS: cfg.HLSRefreshRateRPS, IPBurst: cfg.HLSRefreshRateBurst,
		VideoRPS: cfg.HLSRefreshVideoRateRPS, VideoBurst: cfg.HLSRefreshVideoRateBurst})
}

// hostSwitch sends requests for a compat host to its handler. Matching is case-insensitive on
// "host:port" first, then on the host name alone (a port-less key matches any port).
func hostSwitch(hosts map[string]http.Handler) func(http.Handler) http.Handler {
	byHost := map[string]http.Handler{}
	for h, handler := range hosts {
		byHost[strings.ToLower(h)] = handler
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host := strings.ToLower(r.Host)
			h, ok := byHost[host]
			if !ok {
				name, _, _ := strings.Cut(host, ":")
				h, ok = byHost[name]
			}
			if ok {
				h.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type server struct {
	cfg     *config.Config
	log     *slog.Logger
	videos  *video.Service
	apiKeys APIKeyAuthenticator
	signer  *auth.Signer
	links   *auth.SecureLinker
	// pageLinks: the embed page's HLS links and their refresh (Phase 18).
	pageLinks *playlink.Minter

	authFail *limiter

	pool     *pgxpool.Pool
	q        *db.Queries
	sealer   *webhook.Sealer
	webhooks *webhook.Publisher
	tracks   *tracks.Service

	adminGrants AdminUploadGrants
	activity    *uploadactivity.Registry
}

func rateOr(v, def float64) float64 {
	if v > 0 {
		return v
	}
	return def
}

func burstOr(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

// NewRouter builds the API HTTP handler.
func NewRouter(d Deps) (http.Handler, error) {
	r := chi.NewRouter()
	r.Use(requestContext(d.Log, d.Config.TrustProxyHeaders), recoverer, metrics)
	if len(d.CompatHosts) > 0 {
		r.Use(hostSwitch(d.CompatHosts))
	}
	mountOps(r, d.DB)
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, "not_found", "not found")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	})
	if d.Videos == nil { // ops-only router (tests)
		return r, nil
	}

	s := &server{cfg: d.Config, log: d.Log, videos: d.Videos, apiKeys: d.APIKeys, signer: d.Signer, links: d.Links,
		pageLinks: d.PageLinks, pool: d.Pool, sealer: d.Sealer, webhooks: d.Webhooks, tracks: d.Tracks,
		adminGrants: d.AdminGrants, activity: d.UploadActivity,
		authFail: newLimiter(rateOr(d.Config.AuthFailRateRPS, 0.2), burstOr(d.Config.AuthFailRateBurst, 10))}
	if s.pageLinks == nil {
		s.pageLinks = NewPageLinks(d.Config, d.Links)
	}
	apiLimit := newLimiter(rateOr(d.Config.RateLimitRPS, 20), burstOr(d.Config.RateLimitBurst, 40))
	playbackLimit := newLimiter(rateOr(d.Config.PlaybackRateRPS, 50), burstOr(d.Config.PlaybackRateBurst, 200))
	publicLimit := newLimiter(rateOr(d.Config.PublicRateRPS, 20), burstOr(d.Config.PublicRateBurst, 100))
	if d.Pool != nil {
		s.q = db.New(d.Pool)
	}
	uploads, err := s.newUploadHandler(d.Uploads)
	if err != nil {
		return nil, fmt.Errorf("upload handler: %w", err)
	}
	r.With(limitByIP(publicLimit)).Mount("/v1/uploads", uploads)
	r.Handle("/embed/assets/{file}", embedAssets()) // static, cacheable: not limited
	r.Method(http.MethodGet, "/docs", docssite.Handler())
	r.Method(http.MethodHead, "/docs", docssite.Handler())
	if d.Admin != nil {
		r.Mount("/admin", d.Admin)
	}
	r.With(limitByIP(publicLimit)).Get("/embed/{id}", s.embed)
	r.With(limitByIP(publicLimit)).Post("/v1/qoe", s.qoe)
	r.With(limitByIP(publicLimit)).Post("/embed/{id}/refresh", s.embedRefresh)
	r.With(limitByIP(publicLimit)).Post("/embed/{id}/event", s.embedEvent)

	r.Route("/v1", func(r chi.Router) {
		r.Use(requireAPIKey(d.APIKeys, s.authFail))
		// Playback tokens are requested per student page view: own, larger bucket.
		r.With(limitByAPIKey(playbackLimit, "playback")).Post("/videos/{id}/playback-token", s.createPlaybackToken)

		r.Group(func(r chi.Router) {
			r.Use(limitByAPIKey(apiLimit, "api_key"))
			r.Post("/videos", s.createVideo)
			r.Get("/videos", s.listVideos)
			r.Get("/videos/{id}", s.getVideo)
			r.Delete("/videos/{id}", s.deleteVideo)
			if s.tracks != nil {
				r.Get("/videos/{id}/tracks", s.listTracks)
				r.Post("/videos/{id}/subtitles", s.addSubtitle)
				r.Patch("/videos/{id}/subtitles/{sid}", s.patchSubtitle)
				r.Put("/videos/{id}/subtitles/{sid}/file", s.replaceSubtitle)
				r.Delete("/videos/{id}/subtitles/{sid}", s.deleteSubtitle)
				r.Post("/videos/{id}/audio-tracks", s.createAudioTrack)
				r.Patch("/videos/{id}/audio-tracks/{aid}", s.patchAudioTrack)
				r.Delete("/videos/{id}/audio-tracks/{aid}", s.deleteAudioTrack)
			}
			if s.webhooks != nil {
				r.Post("/webhooks", s.createWebhook)
				r.Get("/webhooks", s.listWebhooks)
				r.Delete("/webhooks/{id}", s.deleteWebhook)
				r.Get("/webhooks/{id}/deliveries", s.listDeliveries)
				r.Post("/webhooks/{id}/test", s.testWebhook)
			}
		})
	})
	return r, nil
}

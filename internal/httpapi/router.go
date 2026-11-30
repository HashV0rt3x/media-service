// Package httpapi contains the HTTP handlers, middleware and routing of the API server.
package httpapi

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/auth"
	"media-service/internal/config"
	"media-service/internal/db"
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
	// Admin is the /admin UI handler (optional).
	Admin http.Handler
}

type server struct {
	cfg     *config.Config
	log     *slog.Logger
	videos  *video.Service
	apiKeys APIKeyAuthenticator
	signer  *auth.Signer
	links   *auth.SecureLinker

	authFail *limiter

	pool     *pgxpool.Pool
	q        *db.Queries
	sealer   *webhook.Sealer
	webhooks *webhook.Publisher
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
		pool: d.Pool, sealer: d.Sealer, webhooks: d.Webhooks,
		authFail: newLimiter(rateOr(d.Config.AuthFailRateRPS, 0.2), burstOr(d.Config.AuthFailRateBurst, 10))}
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
	if d.Admin != nil {
		r.Mount("/admin", d.Admin)
	}
	r.With(limitByIP(publicLimit)).Get("/embed/{id}", s.embed)
	r.With(limitByIP(publicLimit)).Post("/v1/qoe", s.qoe)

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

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
}

type server struct {
	cfg     *config.Config
	log     *slog.Logger
	videos  *video.Service
	apiKeys APIKeyAuthenticator
	signer  *auth.Signer
	links   *auth.SecureLinker

	pool     *pgxpool.Pool
	q        *db.Queries
	sealer   *webhook.Sealer
	webhooks *webhook.Publisher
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
		pool: d.Pool, sealer: d.Sealer, webhooks: d.Webhooks}
	if d.Pool != nil {
		s.q = db.New(d.Pool)
	}
	uploads, err := s.newUploadHandler(d.Uploads)
	if err != nil {
		return nil, fmt.Errorf("upload handler: %w", err)
	}
	r.Mount("/v1/uploads", uploads)
	r.Handle("/embed/assets/{file}", embedAssets())
	r.Get("/embed/{id}", s.embed)
	r.Post("/v1/qoe", s.qoe)

	r.Route("/v1", func(r chi.Router) {
		r.Use(requireAPIKey(d.APIKeys))
		r.Post("/videos", s.createVideo)
		r.Get("/videos", s.listVideos)
		r.Get("/videos/{id}", s.getVideo)
		r.Delete("/videos/{id}", s.deleteVideo)
		r.Post("/videos/{id}/playback-token", s.createPlaybackToken)
		if s.webhooks != nil {
			r.Post("/webhooks", s.createWebhook)
			r.Get("/webhooks", s.listWebhooks)
			r.Delete("/webhooks/{id}", s.deleteWebhook)
			r.Get("/webhooks/{id}/deliveries", s.listDeliveries)
			r.Post("/webhooks/{id}/test", s.testWebhook)
		}
	})
	return r, nil
}

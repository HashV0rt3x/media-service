// Package httpapi contains the HTTP handlers, middleware and routing of the API server.
package httpapi

import (
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"media-service/internal/config"
)

// Deps are the dependencies of the API router.
type Deps struct {
	Config *config.Config
	Log    *slog.Logger
	DB     Pinger
}

// NewRouter builds the API HTTP handler.
func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(requestContext(d.Log, d.Config.TrustProxyHeaders), recoverer, metrics)
	mountOps(r, d.DB)
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, "not_found", "not found")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	})
	return r
}

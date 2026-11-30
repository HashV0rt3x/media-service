package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Pinger reports whether a dependency (Postgres) is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// mountOps mounts /healthz, /readyz and /metrics.
func mountOps(r chi.Router, db Pinger) {
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, r, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := db.Ping(ctx); err != nil {
			writeJSON(w, r, http.StatusServiceUnavailable, map[string]string{"status": "unavailable", "postgres": "down"})
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]string{"status": "ok", "postgres": "up"})
	})
	r.Handle("/metrics", promhttp.Handler())
}

// NewOpsHandler returns a handler with only the operational endpoints. Used by the worker.
func NewOpsHandler(log *slog.Logger, db Pinger) http.Handler {
	r := chi.NewRouter()
	r.Use(requestContext(log, false), recoverer, metrics)
	mountOps(r, db)
	return r
}

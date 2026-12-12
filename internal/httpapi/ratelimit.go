package httpapi

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"media-service/internal/auth"
	"media-service/internal/ratelimit"
)

// limiter is the shared token-bucket implementation.
type limiter = ratelimit.Limiter

func newLimiter(rps float64, burst int) *limiter { return ratelimit.New(rps, burst) }

var rateLimited = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "http_rate_limited_total",
	Help: "Requests rejected with 429 by scope (api_key, playback, public, auth_fail, hls_refresh).",
}, []string{"scope"})

func init() {
	prometheus.MustRegister(rateLimited)
	for _, s := range []string{"api_key", "playback", "public", "auth_fail", "hls_refresh"} {
		rateLimited.WithLabelValues(s)
	}
}

func tooMany(w http.ResponseWriter, r *http.Request, scope string, wait time.Duration) {
	rateLimited.WithLabelValues(scope).Inc()
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	writeError(w, r, http.StatusTooManyRequests, "rate_limited", "too many requests, retry later")
}

// limitByAPIKey limits authenticated requests per API key (or tenant for upload tokens).
func limitByAPIKey(l *limiter, scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, _ := auth.PrincipalFrom(r.Context())
			key := p.APIKeyID
			if key == "" {
				key = "tenant:" + p.TenantID
			}
			if ok, wait := l.Allow(key); !ok {
				tooMany(w, r, scope, wait)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// limitByIP limits requests per client IP (public endpoints).
func limitByIP(l *limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ok, wait := l.Allow(ClientIPFrom(r.Context())); !ok {
				tooMany(w, r, "public", wait)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

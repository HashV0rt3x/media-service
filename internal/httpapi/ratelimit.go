package httpapi

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"media-service/internal/auth"
)

// limiter is a set of token buckets keyed by caller (API key, client IP, …). It is per
// process: with N API replicas the effective limit is N× (documented in ADR 0009).
type limiter struct {
	mu        sync.Mutex
	rate      float64 // tokens per second
	burst     float64
	buckets   map[string]*bucket
	now       func() time.Time
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newLimiter(rps float64, burst int) *limiter {
	return &limiter{rate: rps, burst: float64(burst), buckets: map[string]*bucket{}, now: time.Now}
}

// take refills key's bucket and, if consume, spends one token. It reports whether a token
// was available and, if not, how long until one will be.
func (l *limiter) take(key string, consume bool) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastSweep) > time.Minute {
		l.sweep(now)
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = math.Min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens >= 1 {
		if consume {
			b.tokens--
		}
		return true, 0
	}
	wait := time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
	return false, wait
}

// allow spends a token for key.
func (l *limiter) allow(key string) (bool, time.Duration) { return l.take(key, true) }

// blocked reports, without spending, whether key currently has no tokens.
func (l *limiter) blocked(key string) (bool, time.Duration) {
	ok, wait := l.take(key, false)
	return !ok, wait
}

// sweep drops buckets that have been idle long enough to be full again.
func (l *limiter) sweep(now time.Time) {
	full := time.Duration(l.burst/l.rate*float64(time.Second)) + time.Minute
	for k, b := range l.buckets {
		if now.Sub(b.last) > full {
			delete(l.buckets, k)
		}
	}
	l.lastSweep = now
}

var rateLimited = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "http_rate_limited_total",
	Help: "Requests rejected with 429 by scope (api_key, playback, public, auth_fail).",
}, []string{"scope"})

func init() {
	prometheus.MustRegister(rateLimited)
	for _, s := range []string{"api_key", "playback", "public", "auth_fail"} {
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
			if ok, wait := l.allow(key); !ok {
				tooMany(w, r, scope, wait)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// limitByIP limits requests per client IP (public endpoints).
func limitByIP(l *limiter, scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ok, wait := l.allow(ClientIPFrom(r.Context())); !ok {
				tooMany(w, r, scope, wait)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

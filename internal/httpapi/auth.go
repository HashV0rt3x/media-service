package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"media-service/internal/auth"
	"media-service/internal/logx"
)

// APIKeyAuthenticator authenticates tenant API keys.
type APIKeyAuthenticator interface {
	Authenticate(ctx context.Context, key string) (auth.Principal, error)
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const p = "Bearer "
	if len(h) > len(p) && strings.EqualFold(h[:len(p)], p) {
		return strings.TrimSpace(h[len(p):])
	}
	return ""
}

func unauthorized(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="media-service"`)
	writeError(w, r, http.StatusUnauthorized, "unauthorized", "missing or invalid credentials")
}

// requireAPIKey authenticates "Authorization: Bearer <api key>". Clients that keep failing
// authentication are throttled per IP (failLimit) before their credentials are even checked.
func requireAPIKey(a APIKeyAuthenticator, failLimit *limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := ClientIPFrom(r.Context())
			if blocked, wait := failLimit.Blocked(ip); blocked {
				tooMany(w, r, "auth_fail", wait)
				return
			}
			unauthorized := func(w http.ResponseWriter, r *http.Request) {
				failLimit.Allow(ip)
				unauthorized(w, r)
			}
			tok := bearerToken(r)
			if !auth.IsAPIKey(tok) {
				unauthorized(w, r)
				return
			}
			p, err := a.Authenticate(r.Context(), tok)
			if err != nil {
				if !errors.Is(err, auth.ErrUnauthorized) {
					logx.From(r.Context()).Error("authenticate", "err", err)
					writeError(w, r, http.StatusInternalServerError, "internal", "internal server error")
					return
				}
				unauthorized(w, r)
				return
			}
			ctx := auth.WithPrincipal(r.Context(), p)
			ctx = logx.With(ctx, logx.From(ctx).With("tenant_id", p.TenantID))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func principal(r *http.Request) auth.Principal {
	p, _ := auth.PrincipalFrom(r.Context())
	return p
}

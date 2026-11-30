package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"media-service/internal/config"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func testRouter(p Pinger) http.Handler {
	h, err := NewRouter(Deps{
		Config: &config.Config{},
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		DB:     p,
	})
	if err != nil {
		panic(err)
	}
	return h
}

func TestOpsEndpoints(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		db       Pinger
		wantCode int
		wantBody string
	}{
		{"healthz", "/healthz", fakePinger{}, 200, `"ok"`},
		{"readyz up", "/readyz", fakePinger{}, 200, `"up"`},
		{"readyz down", "/readyz", fakePinger{err: errors.New("boom")}, 503, `"down"`},
		{"metrics", "/metrics", fakePinger{}, 200, "go_goroutines"},
		{"not found", "/nope", fakePinger{}, 404, `"not_found"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			testRouter(tt.db).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != tt.wantCode {
				t.Fatalf("code = %d, want %d", rec.Code, tt.wantCode)
			}
			if !strings.Contains(rec.Body.String(), tt.wantBody) {
				t.Fatalf("body %q does not contain %q", rec.Body.String(), tt.wantBody)
			}
			if rec.Header().Get(RequestIDHeader) == "" {
				t.Fatal("missing request id header")
			}
		})
	}
}

func TestRequestIDPropagation(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		wantIn bool
	}{
		{"valid incoming kept", "abcdef12-3456", true},
		{"too short replaced", "abc", false},
		{"bad chars replaced", "abc def<script>", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			req.Header.Set(RequestIDHeader, tt.in)
			rec := httptest.NewRecorder()
			testRouter(fakePinger{}).ServeHTTP(rec, req)
			got := rec.Header().Get(RequestIDHeader)
			if (got == tt.in) != tt.wantIn {
				t.Fatalf("got request id %q (incoming %q), wantIn=%v", got, tt.in, tt.wantIn)
			}
		})
	}
}

func TestRecovererReturns500(t *testing.T) {
	h := requestContext(slog.New(slog.NewTextHandler(io.Discard, nil)), false)(recoverer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "internal") {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
}

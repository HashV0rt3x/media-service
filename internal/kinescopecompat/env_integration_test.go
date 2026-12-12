package kinescopecompat_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/fetch"
	"media-service/internal/kinescopecompat"
	"media-service/internal/kinescopecompat/contracttest"
	"media-service/internal/queue"
	"media-service/internal/ratelimit"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/video"
	"media-service/internal/webhook"
)

const (
	playerBase = "https://player.compat.test"
	mediaBase  = "https://media.compat.test"
)

type env struct {
	t      *testing.T
	pool   *pgxpool.Pool
	q      *db.Queries
	store  storage.Storage
	videos *video.Service
	tracks *tracks.Service
	srv    *httptest.Server
	up     *httptest.Server // uploader host
	player *httptest.Server // player host
	signer *auth.Signer
	deps   kinescopecompat.Deps // of the servers above: start another host with changes
	spec   *contracttest.Spec
	sealer *webhook.Sealer
}

type tenantFix struct {
	db.Tenant
	token    string // read, write, delete
	readOnly string // read
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.New(t)
	store, err := storage.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	jobs, err := queue.NewInsertOnly(pool, log)
	if err != nil {
		t.Fatal(err)
	}
	sealer, _ := webhook.NewSealer(bytes.Repeat([]byte{3}, 32))
	pub := &webhook.Publisher{Queue: jobs, MaxAttempts: 5}
	e := &env{t: t, pool: pool, q: db.New(pool), store: store, sealer: sealer,
		videos: video.NewService(pool, jobs, pub, 1<<30), tracks: tracks.New(pool, store, pub, jobs),
		spec: contracttest.MustLoad(t)}
	var uh http.Handler
	e.up = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { uh.ServeHTTP(w, r) }))
	t.Cleanup(e.up.Close)
	d := kinescopecompat.Deps{
		Pool: pool, Videos: e.videos, Tracks: e.tracks, Store: store, Links: auth.NewSecureLinker(strings.Repeat("s", 32)),
		Sealer: sealer, Jobs: jobs, Tokens: auth.NewCompatTokenAuthenticator(e.q), Fetch: fetch.New(true), Uploads: store,
		Signer:        auth.NewSigner(strings.Repeat("t", 32)),
		PlayerBaseURL: playerBase, MediaBaseURL: mediaBase, UploaderBaseURL: e.up.URL, MaxUploadBytes: 1 << 30,
		LinkTTL: time.Hour, WebhookAllowPrivate: true,
		TokenLimit: ratelimit.New(1000, 1000), AuthFailLimit: ratelimit.New(1000, 1000), PublicLimit: ratelimit.New(1000, 1000),
	}
	e.srv = httptest.NewServer(kinescopecompat.NewAPI(d))
	t.Cleanup(e.srv.Close)
	e.signer, e.deps = d.Signer, d
	e.player = httptest.NewServer(kinescopecompat.NewPlayer(d))
	t.Cleanup(e.player.Close)
	var err2 error
	if uh, err2 = kinescopecompat.NewUploader(d); err2 != nil {
		t.Fatal(err2)
	}
	return e
}

func (e *env) tenant(name string) tenantFix {
	e.t.Helper()
	ctx := context.Background()
	tn, err := e.q.CreateTenant(ctx, db.CreateTenantParams{Name: name, AllowedDomains: []string{"lms." + strings.ToLower(name) + ".uz"},
		MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
	if err != nil {
		e.t.Fatal(err)
	}
	f := tenantFix{Tenant: tn}
	for _, x := range []struct {
		dst    *string
		scopes []string
	}{{&f.token, auth.AllCompatScopes}, {&f.readOnly, []string{auth.ScopeRead}}} {
		tok, hash, _ := auth.NewCompatToken()
		if _, err := e.q.CreateCompatToken(ctx, db.CreateCompatTokenParams{TenantID: tn.ID, TokenHash: hash, Scopes: x.scopes}); err != nil {
			e.t.Fatal(err)
		}
		*x.dst = tok
	}
	return f
}

// readyVideo creates a playable video with 360p and 720p renditions, a poster and a published
// Uzbek subtitle.
func (e *env) readyVideo(tenantID, title string, folderID *string) db.Video {
	e.t.Helper()
	ctx := context.Background()
	v, err := e.videos.Create(ctx, tenantID, title, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE videos SET status = 'ready', duration_seconds = 12.5, width = 1280, height = 720,
		ready_at = now(), audio_layout = 'demuxed', folder_id = $2 WHERE id = $1`, v.ID, folderID); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO renditions (video_id, name, width, height, bitrate_bps, codecs, status, size_bytes)
		VALUES ($1, '360p', 640, 360, 800000, 'avc1.64001e', 'ready', 1000), ($1, '720p', 1280, 720, 2800000, 'avc1.64001f', 'ready', 3000)`, v.ID); err != nil {
		e.t.Fatal(err)
	}
	if err := e.videos.SetPoster(ctx, v.ID); err != nil {
		e.t.Fatal(err)
	}
	if v, err = e.videos.GetAny(ctx, v.ID); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.tracks.AddSubtitle(ctx, v, tracks.SubtitleInput{Language: "uz", Label: "Oʻzbekcha",
		Data: []byte("1\n00:00:01,000 --> 00:00:02,000\nSalom, dunyo\n")}); err != nil {
		e.t.Fatal(err)
	}
	return v
}

// stateVideo creates a video in a given state (no renditions).
func (e *env) stateVideo(tenantID, title, status string, partial bool, reason *string) db.Video {
	e.t.Helper()
	ctx := context.Background()
	v, err := e.videos.Create(ctx, tenantID, title, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE videos SET status = $2, partial = $3, failure_reason = $4 WHERE id = $1`, v.ID, status, partial, reason); err != nil {
		e.t.Fatal(err)
	}
	v, _ = e.videos.GetAny(ctx, v.ID)
	return v
}

// noRedirect returns 3xx responses as they are (redirects are part of the contract).
var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type resp struct {
	contracttest.Response
	req *http.Request
}

func (r resp) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Body, &m); err != nil {
		t.Fatalf("decode %s: %v", r.Body, err)
	}
	return m
}

func (r resp) data(t *testing.T) map[string]any {
	t.Helper()
	d, ok := r.json(t)["data"].(map[string]any)
	if !ok {
		t.Fatalf("no data object in %s", r.Body)
	}
	return d
}

func (r resp) list(t *testing.T) []any {
	t.Helper()
	d, ok := r.json(t)["data"].([]any)
	if !ok {
		t.Fatalf("no data array in %s", r.Body)
	}
	return d
}

func (r resp) errCode(t *testing.T) int {
	t.Helper()
	e, ok := r.json(t)["error"].(map[string]any)
	if !ok {
		t.Fatalf("no error object in %s", r.Body)
	}
	return int(e["code"].(float64))
}

// callURL is call against an absolute URL with extra headers.
func (e *env) callURL(method, url, token string, body []byte, hdr map[string]string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, _ := http.NewRequestWithContext(context.Background(), method, url, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := noRedirect.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	r, err := contracttest.FromHTTP(res)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp{Response: r, req: req}
}

// call sends a request; body is JSON-encoded unless it is []byte (sent as is with ct).
func (e *env) call(method, path, token string, body any, ct ...string) resp {
	e.t.Helper()
	var rd io.Reader
	contentType := "application/json"
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
		if len(ct) > 0 {
			contentType = ct[0]
		}
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequestWithContext(context.Background(), method, e.srv.URL+path, rd)
	if rd != nil {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := noRedirect.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	r, err := contracttest.FromHTTP(res)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp{Response: r, req: req}
}

// check validates a response against the contract and its status.
func (e *env) check(opID string, params map[string]string, r resp, want int) {
	e.t.Helper()
	if r.Status != want {
		e.t.Errorf("%s %s: status %d, want %d; body %s", r.req.Method, r.req.URL.Path, r.Status, want, r.Body)
	}
	if err := e.spec.ValidateResponse(context.Background(), opID, r.req, params, r.Response); err != nil {
		e.t.Errorf("contract: %v", err)
	}
}

func subtitleForm(lang, desc, content string) ([]byte, string) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	_ = w.WriteField("language", lang)
	_ = w.WriteField("description", desc)
	fw, _ := w.CreateFormFile("file", "sub.srt")
	_, _ = fw.Write([]byte(content))
	_ = w.Close()
	return b.Bytes(), w.FormDataContentType()
}

package httpapi_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/auth"
	"media-service/internal/config"
	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/httpapi"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/tusclient"
	"media-service/internal/video"
	"media-service/internal/webhook"
)

type env struct {
	srv   *httptest.Server
	pool  *pgxpool.Pool
	q     *db.Queries
	store *storage.LocalFS
}

// newEnv starts the API on a fresh test database; opts adjust its Deps before the router is built.
func newEnv(t *testing.T, opts ...func(*httpapi.Deps)) *env {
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
	e := &env{pool: pool, q: db.New(pool), store: store}
	// The server URL is needed in config before the handler exists.
	var h http.Handler
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(e.srv.Close)
	base, _ := url.Parse(e.srv.URL)
	cfg := &config.Config{
		PublicBaseURL:  base,
		MaxUploadBytes: 1 << 30,
		UploadTokenTTL: time.Hour,
		PlaybackTTL:    time.Hour,
		PlaybackMaxTTL: 2 * time.Hour,
		TokenSecret:    strings.Repeat("t", 32),
	}
	sealer, _ := webhook.NewSealer(bytes.Repeat([]byte{3}, 32))
	pub := &webhook.Publisher{Queue: jobs, MaxAttempts: 5}
	deps := httpapi.Deps{
		Config:   cfg,
		Log:      log,
		DB:       pool,
		Videos:   video.NewService(pool, jobs, pub, cfg.MaxUploadBytes),
		APIKeys:  auth.NewAPIKeyAuthenticator(e.q),
		Signer:   auth.NewSigner(cfg.TokenSecret),
		Links:    auth.NewSecureLinker(strings.Repeat("s", 32)),
		Uploads:  store,
		Pool:     pool,
		Sealer:   sealer,
		Webhooks: pub,
		Tracks:   tracks.New(pool, store, pub, jobs),
	}
	for _, o := range opts {
		o(&deps)
	}
	h, err = httpapi.NewRouter(deps)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) tenantWithKey(t *testing.T, maxUpload int64) (db.Tenant, string) {
	t.Helper()
	ctx := context.Background()
	tn, err := e.q.CreateTenant(ctx, db.CreateTenantParams{
		Name: "tenant", AllowedDomains: []string{"myrobo.uz"}, MaxUploadBytes: maxUpload,
		MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40,
	})
	if err != nil {
		t.Fatal(err)
	}
	key, prefix, hash, _ := auth.NewAPIKey()
	if _, err := e.q.CreateAPIKey(ctx, db.CreateAPIKeyParams{TenantID: tn.ID, Name: "test", Prefix: prefix, KeyHash: hash}); err != nil {
		t.Fatal(err)
	}
	return tn, key
}

func (e *env) call(t *testing.T, method, path, key string, body any) (*http.Response, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, r)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

type createResp struct {
	Video struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"video"`
	Upload struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	} `json:"upload"`
}

func TestAuthFailures(t *testing.T) {
	e := newEnv(t)
	_, key := e.tenantWithKey(t, 1<<30)
	revokedKey, prefix, hash, _ := auth.NewAPIKey()
	tn, _ := e.tenantWithKey(t, 1<<30)
	row, _ := e.q.CreateAPIKey(context.Background(), db.CreateAPIKeyParams{TenantID: tn.ID, Prefix: prefix, KeyHash: hash})
	_, _ = e.q.RevokeAPIKey(context.Background(), row.ID)

	tests := []struct {
		name string
		key  string
		want int
	}{
		{"no key", "", 401},
		{"garbage", "nope", 401},
		{"well-formed unknown key", "msk_0123456789ab_" + strings.Repeat("A", 43), 401},
		{"tampered key", key[:len(key)-1] + "B", 401},
		{"revoked key", revokedKey, 401},
		{"upload token is not an API key", "mut.e30.AAAA", 401},
		{"valid key", key, 200},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := e.call(t, http.MethodGet, "/v1/videos", tt.key, nil)
			if resp.StatusCode != tt.want {
				t.Fatalf("status %d, want %d: %s", resp.StatusCode, tt.want, body)
			}
			if tt.want == 401 && resp.Header.Get("WWW-Authenticate") == "" {
				t.Fatal("missing WWW-Authenticate")
			}
		})
	}
	// tus endpoint too
	resp, _ := e.call(t, http.MethodPost, "/v1/uploads/", "", nil)
	if resp.StatusCode != 401 {
		t.Fatalf("tus without auth: %d", resp.StatusCode)
	}
}

func TestUploadInterruptResume(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	_, key := e.tenantWithKey(t, 1<<30)
	_, otherKey := e.tenantWithKey(t, 1<<30)

	data := make([]byte, 8<<20)
	_, _ = rand.Read(data)

	resp, body := e.call(t, http.MethodPost, "/v1/videos", key, map[string]any{"title": "lesson", "size_bytes": len(data)})
	if resp.StatusCode != 201 {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var cr createResp
	_ = json.Unmarshal(body, &cr)
	if cr.Video.Status != "created" || !strings.HasPrefix(cr.Upload.Token, "mut.") {
		t.Fatalf("create response: %s", body)
	}

	// Create the upload with the upload token (browser flow).
	tc := &tusclient.Client{Auth: cr.Upload.Token}
	loc, err := tc.Create(ctx, cr.Upload.URL, int64(len(data)), map[string]string{"video_id": cr.Video.ID, "filename": "../../etc/x.mp4"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(loc, "/v1/uploads/"+cr.Video.ID) {
		t.Fatalf("upload id must equal video id, got %s", loc)
	}
	// A second creation for the same video is rejected.
	if _, err := tc.Create(ctx, cr.Upload.URL, int64(len(data)), nil); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("second create: %v", err)
	}

	// Send ~half of the data, then drop the connection mid-request.
	pr, pw := io.Pipe()
	pctx, cancel := context.WithCancel(ctx)
	go func() {
		_, _ = pw.Write(data[:4<<20])
		time.Sleep(300 * time.Millisecond)
		cancel()
		_ = pw.CloseWithError(io.ErrUnexpectedEOF)
	}()
	if _, err := tc.Patch(pctx, loc, 0, pr, int64(len(data))); err == nil {
		t.Fatal("expected interrupted PATCH to fail")
	}
	time.Sleep(200 * time.Millisecond)
	off, length, err := tc.Offset(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	if off <= 0 || off >= int64(len(data)) || length != int64(len(data)) {
		t.Fatalf("after interruption: offset %d length %d", off, length)
	}
	v, _ := e.q.GetVideo(ctx, cr.Video.ID)
	if v.Status != "uploading" {
		t.Fatalf("status mid-upload = %s", v.Status)
	}

	// Another tenant can neither see nor touch the upload; the upload token can't touch others.
	other := &tusclient.Client{Auth: otherKey}
	if _, _, err := other.Offset(ctx, loc); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("other tenant HEAD: %v", err)
	}
	if resp, _ := e.call(t, http.MethodGet, "/v1/videos/"+cr.Video.ID, otherKey, nil); resp.StatusCode != 404 {
		t.Fatalf("other tenant GET: %d", resp.StatusCode)
	}

	// Resume with the API key and finish.
	apiClient := &tusclient.Client{Auth: key}
	if err := apiClient.Resume(ctx, loc, bytes.NewReader(data), int64(len(data)), 3<<20, nil); err != nil {
		t.Fatal(err)
	}
	resp, body = e.call(t, http.MethodGet, "/v1/videos/"+cr.Video.ID, key, nil)
	var got struct {
		Status          string `json:"status"`
		SourceSizeBytes int64  `json:"source_size_bytes"`
	}
	_ = json.Unmarshal(body, &got)
	if resp.StatusCode != 200 || got.Status != "uploaded" || got.SourceSizeBytes != int64(len(data)) {
		t.Fatalf("after upload: %d %s", resp.StatusCode, body)
	}
	// Bytes on disk are identical and addressable through storage.
	rc, err := e.store.Open(ctx, storage.UploadKey(cr.Video.ID))
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(stored, data) {
		t.Fatal("stored bytes differ")
	}
	// Transcode job enqueued in the same transaction.
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind='transcode' AND args->>'video_id'=$1`, cr.Video.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("transcode jobs = %d", n)
	}
}

func TestUploadLimitsAndTokenScope(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	_, key := e.tenantWithKey(t, 1000)

	if resp, body := e.call(t, http.MethodPost, "/v1/videos", key, map[string]any{"size_bytes": 1001}); resp.StatusCode != 413 {
		t.Fatalf("too large declared: %d %s", resp.StatusCode, body)
	}
	if resp, _ := e.call(t, http.MethodPost, "/v1/videos", key, map[string]any{"bogus": 1}); resp.StatusCode != 400 {
		t.Fatalf("unknown field: %d", resp.StatusCode)
	}

	_, b1 := e.call(t, http.MethodPost, "/v1/videos", key, map[string]any{"title": "a"})
	_, b2 := e.call(t, http.MethodPost, "/v1/videos", key, map[string]any{"title": "b"})
	var a, b createResp
	_ = json.Unmarshal(b1, &a)
	_ = json.Unmarshal(b2, &b)

	tc := &tusclient.Client{Auth: a.Upload.Token}
	// Token for video A cannot create an upload for video B.
	if _, err := tc.Create(ctx, a.Upload.URL, 10, map[string]string{"video_id": b.Video.ID}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("cross-video create: %v", err)
	}
	// Actual size over the tenant limit is rejected at creation.
	if _, err := tc.Create(ctx, a.Upload.URL, 1001, nil); err == nil || !strings.Contains(err.Error(), "413") {
		t.Fatalf("oversize create: %v", err)
	}
	loc, err := (&tusclient.Client{Auth: b.Upload.Token}).Create(ctx, b.Upload.URL, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Token for A cannot read B's upload.
	if _, _, err := tc.Offset(ctx, loc); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("cross-video HEAD: %v", err)
	}

	// List + delete.
	resp, body := e.call(t, http.MethodGet, "/v1/videos?limit=1", key, nil)
	var list struct {
		Data       []json.RawMessage `json:"data"`
		NextCursor string            `json:"next_cursor"`
	}
	_ = json.Unmarshal(body, &list)
	if resp.StatusCode != 200 || len(list.Data) != 1 || list.NextCursor == "" {
		t.Fatalf("list: %d %s", resp.StatusCode, body)
	}
	if resp, _ := e.call(t, http.MethodDelete, "/v1/videos/"+a.Video.ID, key, nil); resp.StatusCode != 204 {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if resp, _ := e.call(t, http.MethodGet, "/v1/videos/"+a.Video.ID, key, nil); resp.StatusCode != 404 {
		t.Fatalf("get after delete: %d", resp.StatusCode)
	}
	if resp, _ := e.call(t, http.MethodGet, "/v1/videos/not-a-uuid", key, nil); resp.StatusCode != 404 {
		t.Fatalf("bad id: %d", resp.StatusCode)
	}
}

// The tus Location follows the origin the client used (several origins can serve one
// deployment, e.g. http and https listeners); forwarded headers count only when the proxy is
// trusted (TRUST_PROXY_HEADERS, off here).
func TestUploadLocationFollowsRequestOrigin(t *testing.T) {
	e := newEnv(t)
	_, key := e.tenantWithKey(t, 1<<30)
	resp, body := e.call(t, http.MethodPost, "/v1/videos", key, map[string]any{"title": "x", "size_bytes": 10})
	if resp.StatusCode != 201 {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var cr createResp
	_ = json.Unmarshal(body, &cr)
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/v1/uploads/", nil)
	req.Host = "media.example:8443"
	req.Header.Set("Tus-Resumable", "1.0.0")
	req.Header.Set("Upload-Length", "10")
	req.Header.Set("Upload-Metadata", "video_id "+base64.StdEncoding.EncodeToString([]byte(cr.Video.ID)))
	req.Header.Set("Authorization", "Bearer "+cr.Upload.Token)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "evil.example")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Body.Close()
	if want := "http://media.example:8443/v1/uploads/" + cr.Video.ID; r.StatusCode != http.StatusCreated || r.Header.Get("Location") != want {
		t.Fatalf("Location = %q (%d), want %q", r.Header.Get("Location"), r.StatusCode, want)
	}
}

// An upload token issued by the admin panel (it names a user) is refused when no checker for
// such tokens is configured: fail closed, with a code the upload widget can explain.
func TestAdminUploadTokenWithoutChecker(t *testing.T) {
	e := newEnv(t)
	tn, _ := e.tenantWithKey(t, 1<<30)
	vid := "00000000-0000-4000-8000-000000000001"
	tok, _, err := auth.NewSigner(strings.Repeat("t", 32)).Sign(auth.KindUpload,
		auth.Claims{VideoID: vid, TenantID: tn.ID, AdminID: "00000000-0000-4000-8000-000000000002", IssuedAt: time.Now().UnixMilli()}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	resp, body := e.call(t, http.MethodPatch, "/v1/uploads/"+vid, tok, nil)
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), "upload_token_revoked") {
		t.Fatalf("PATCH = %d %s, want 401 upload_token_revoked", resp.StatusCode, body)
	}
}

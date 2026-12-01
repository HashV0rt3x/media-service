package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"media-service/internal/admin"
	"media-service/internal/auth"
	"media-service/internal/config"
	"media-service/internal/db"
	"media-service/internal/tenant"
	"media-service/internal/tusclient"
)

// demoEnv reads a setting with a default.
func demoEnv(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

// cmdDemoInit sets up a ready-to-try environment. It is idempotent: every step looks for
// what a previous run created and reuses it.
//
//  1. first admin from ADMIN_EMAIL / ADMIN_PASSWORD
//  2. demo tenant DEMO_TENANT_NAME allowed to embed on DEMO_DOMAINS
//  3. an API key for it (kept in DEMO_STATE_DIR, because a key can only be shown once)
//  4. DEMO_VIDEO_FILE uploaded through the public API (create + resumable tus) and transcoded
//  5. prints admin URL, API key and a fresh embed URL
func cmdDemoInit(ctx context.Context, _ []string) error {
	cfg, err := config.Load(config.RoleCLI)
	if err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	q := db.New(pool)

	public := strings.TrimRight(demoEnv("PUBLIC_BASE_URL", "http://localhost:8000"), "/")
	apiBase := strings.TrimRight(demoEnv("INTERNAL_API_URL", "http://api:8080"), "/")
	stateDir := demoEnv("DEMO_STATE_DIR", "/state")
	tenantName := demoEnv("DEMO_TENANT_NAME", "Demo")
	videoFile := demoEnv("DEMO_VIDEO_FILE", "/testdata/sample_1080p.mp4")
	videoTitle := "Demo: " + filepath.Base(videoFile)
	timeout, err := time.ParseDuration(demoEnv("DEMO_WAIT_TIMEOUT", "10m"))
	if err != nil {
		return fmt.Errorf("DEMO_WAIT_TIMEOUT: %w", err)
	}
	logf := func(format string, a ...any) { fmt.Printf("[init] "+format+"\n", a...) }

	// 1. admin
	email := strings.ToLower(demoEnv("ADMIN_EMAIL", ""))
	if email == "" || os.Getenv("ADMIN_PASSWORD") == "" {
		return errors.New("ADMIN_EMAIL and ADMIN_PASSWORD must be set (see .env)")
	}
	if _, err := q.GetAdminByEmail(ctx, email); errors.Is(err, pgx.ErrNoRows) {
		pw := os.Getenv("ADMIN_PASSWORD")
		if err := admin.CheckPolicy(pw); err != nil {
			return fmt.Errorf("ADMIN_PASSWORD: %w", err)
		}
		h, err := admin.HashPassword(pw)
		if err != nil {
			return err
		}
		if _, err := q.CreateAdmin(ctx, db.CreateAdminParams{Email: email, Name: "Admin", PasswordHash: &h, Role: admin.RolePlatformAdmin}); err != nil {
			return fmt.Errorf("create admin: %w", err)
		}
		logf("admin %s created", email)
	} else if err != nil {
		return err
	} else {
		logf("admin %s exists (password unchanged)", email)
	}

	// 2. tenant
	domains, err := tenant.NormalizeDomains(strings.Split(demoEnv("DEMO_DOMAINS", "localhost,localhost:8000,localhost:8443"), ","))
	if err != nil {
		return err
	}
	ts, err := q.ListTenants(ctx)
	if err != nil {
		return err
	}
	var t *db.Tenant
	for i := range ts {
		if ts[i].Name == tenantName {
			t = &ts[i]
		}
	}
	if t == nil {
		nt, err := q.CreateTenant(ctx, db.CreateTenantParams{Name: tenantName, AllowedDomains: domains,
			MaxUploadBytes: 5 << 30, MaxDurationSeconds: 4 * 3600, StorageQuotaBytes: 100 << 30})
		if err != nil {
			return fmt.Errorf("create tenant: %w", err)
		}
		t = &nt
		logf("tenant %q created (embed domains: %s)", tenantName, strings.Join(domains, ", "))
	} else {
		logf("tenant %q exists", tenantName)
	}

	// 3. API key (reuse the stored one while it still authenticates)
	keyFile := filepath.Join(stateDir, "demo-api-key")
	var key string
	if b, err := os.ReadFile(keyFile); err == nil { // #nosec G304 -- fixed state path
		k := strings.TrimSpace(string(b))
		if p, err := auth.NewAPIKeyAuthenticator(q).Authenticate(ctx, k); err == nil && p.TenantID == t.ID {
			key = k
			logf("API key reused from %s", keyFile)
		}
	}
	if key == "" {
		k, prefix, hash, err := auth.NewAPIKey()
		if err != nil {
			return err
		}
		if _, err := q.CreateAPIKey(ctx, db.CreateAPIKeyParams{TenantID: t.ID, Name: "demo-init", Prefix: prefix, KeyHash: hash}); err != nil {
			return err
		}
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(keyFile, []byte(k+"\n"), 0o600); err != nil {
			return err
		}
		key = k
		logf("API key created")
	}

	api := &apiClient{base: apiBase, key: key, hc: &http.Client{Timeout: 60 * time.Second}}

	// 4. demo video
	vid, err := api.findVideo(ctx, videoTitle)
	if err != nil {
		return err
	}
	if vid == "" {
		if vid, err = api.upload(ctx, videoFile, videoTitle); err != nil {
			return err
		}
		logf("uploaded %s as video %s", filepath.Base(videoFile), vid)
	} else {
		logf("demo video %s exists", vid)
	}
	deadline := time.Now().Add(timeout)
	for {
		v, err := api.video(ctx, vid)
		if err != nil {
			return err
		}
		if v.Status == "ready" && !v.Partial {
			break
		}
		if v.Status == "failed" {
			return fmt.Errorf("demo video failed: %s", v.FailureReason)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("demo video still %s after %s", v.Status, timeout)
		}
		state := v.Status
		if v.Partial {
			state += ", partial: higher renditions still encoding"
		}
		logf("waiting for transcoding (status %s)…", state)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}

	// 5. fresh playback URLs
	var pb struct {
		EmbedURL  string    `json:"embed_url"`
		HLSURL    string    `json:"hls_url"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := api.json(ctx, http.MethodPost, "/v1/videos/"+vid+"/playback-token", map[string]any{"viewer_id": "demo-viewer", "ttl_seconds": 86400}, &pb); err != nil {
		return err
	}
	fmt.Printf(`
==================================================================
 media-service is ready
------------------------------------------------------------------
 Admin UI     %s/admin   (or %s/admin — any browser incl. Safari)
 Admin login  %s / password = ADMIN_PASSWORD in .env
 API base     %s/v1
 API key      %s   (demo tenant %q; stored in the init-state volume)
 Demo video   %s
 Embed URL    %s
 HLS URL      %s
 (links expire %s — run "make demo" for fresh ones)
==================================================================
`, public, demoEnv("PUBLIC_HTTPS_URL", "https://localhost:8443"), email, public, key, tenantName, vid, pb.EmbedURL, pb.HLSURL, pb.ExpiresAt.Format(time.RFC3339))
	return nil
}

type apiClient struct {
	base, key string
	hc        *http.Client
}

func (c *apiClient) json(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, b)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

type demoVideo struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	Partial       bool   `json:"partial"`
	FailureReason string `json:"failure_reason"`
}

func (c *apiClient) video(ctx context.Context, id string) (demoVideo, error) {
	var v demoVideo
	err := c.json(ctx, http.MethodGet, "/v1/videos/"+id, nil, &v)
	return v, err
}

// findVideo returns the newest non-failed video with the given title.
func (c *apiClient) findVideo(ctx context.Context, title string) (string, error) {
	cursor := ""
	for {
		var page struct {
			Data       []demoVideo `json:"data"`
			NextCursor string      `json:"next_cursor"`
		}
		path := "/v1/videos?limit=100"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		if err := c.json(ctx, http.MethodGet, path, nil, &page); err != nil {
			return "", err
		}
		for _, v := range page.Data {
			if v.Title == title && v.Status != "failed" {
				return v.ID, nil
			}
		}
		if page.NextCursor == "" {
			return "", nil
		}
		cursor = page.NextCursor
	}
}

func (c *apiClient) upload(ctx context.Context, path, title string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- operator-configured demo file
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	var created struct {
		Video  demoVideo `json:"video"`
		Upload struct {
			Token string `json:"token"`
		} `json:"upload"`
	}
	if err := c.json(ctx, http.MethodPost, "/v1/videos", map[string]any{"title": title, "size_bytes": st.Size()}, &created); err != nil {
		return "", err
	}
	tc := &tusclient.Client{HTTP: c.hc, Auth: created.Upload.Token}
	loc, err := tc.Create(ctx, c.base+"/v1/uploads/", st.Size(), map[string]string{"video_id": created.Video.ID, "filename": filepath.Base(path)})
	if err != nil {
		return "", err
	}
	// tus answers with the public URL; inside the compose network use the internal API address.
	u, err := url.Parse(loc)
	if err != nil {
		return "", err
	}
	internal := c.base + u.Path
	if err := tc.Resume(ctx, internal, f, st.Size(), 32<<20, nil); err != nil {
		return "", err
	}
	return created.Video.ID, nil
}

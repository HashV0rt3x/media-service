// Package config loads service configuration from environment variables.
// There are no config files: secrets must never live in the repository.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Role selects which settings are mandatory.
type Role int

const (
	RoleAPI Role = iota
	RoleWorker
	RoleCLI
)

// Config is the full service configuration. Not every field is used by every binary.
type Config struct {
	// Common
	DatabaseURL string
	LogFormat   string // "json" (default) or "text"
	LogLevel    string // debug|info|warn|error
	MediaRoot   string // root directory of the localfs storage

	// API
	HTTPAddr      string
	PublicBaseURL *url.URL // externally visible base URL, e.g. https://media.example.com
	// TrustProxyHeaders makes the API use X-Forwarded-For for the client IP
	// (only enable behind a trusted reverse proxy such as our nginx).
	TrustProxyHeaders bool

	// Secrets
	SecureLinkSecret string // shared with nginx secure_link
	TokenSecret      string // HMAC key for embed/upload tokens
	WebhookKey       []byte // 32-byte key encrypting webhook secrets at rest

	// Uploads
	MaxUploadBytes int64 // global hard cap per file
	UploadChunkMB  int   // tus chunk size the admin upload pages use (MiB)
	UploadTokenTTL time.Duration
	PlaybackTTL    time.Duration // default playback token lifetime
	PlaybackMaxTTL time.Duration
	// HLSLinkTTL is the lifetime of one HLS link of a page that runs our player (embed, compat
	// player, admin previews); the player gets a fresh one before it expires (Phase 18).
	HLSLinkTTL        time.Duration
	UploadCompleteTTL time.Duration

	// Rate limiting (requests per second and burst), per process.
	RateLimitRPS      float64 // per API key, /v1/*
	RateLimitBurst    int
	PlaybackRateRPS   float64 // per API key, playback-token
	PlaybackRateBurst int
	PublicRateRPS     float64 // per client IP: embed, QoE, uploads
	PublicRateBurst   int
	AuthFailRateRPS   float64 // per client IP: failed authentications
	AuthFailRateBurst int
	// HLS link refresh of player pages (Phase 18): per client IP and per video.
	HLSRefreshRateRPS        float64
	HLSRefreshRateBurst      int
	HLSRefreshVideoRateRPS   float64
	HLSRefreshVideoRateBurst int

	// Admin UI (/admin)
	AdminEnabled         bool
	AdminSessionIdle     time.Duration
	AdminSessionMax      time.Duration
	AdminRequire2FA      bool
	AdminLockoutFailures int
	AdminLockoutDuration time.Duration
	GrafanaURL           string
	// Brand shown by the admin panel (Phase 19): the name, and optional SVG/PNG/WebP files for the
	// logo and the favicon (embedded defaults otherwise; checked when the panel starts).
	BrandName     string
	BrandLogoFile string
	BrandIconFile string
	// TOTPIssuer names the accounts in authenticator apps. It is separate from BrandName on purpose:
	// a rename must not change what existing users see in their apps.
	TOTPIssuer string

	// Worker
	MetricsAddr      string // worker health/metrics listener
	WorkDir          string // scratch dir for ffmpeg output
	TranscodeWorkers int
	WebhookWorkers   int
	// Per-job transcode timeout = clamp(Min + duration × Factor × renditions, Min, Max).
	TranscodeTimeoutMin    time.Duration
	TranscodeTimeoutMax    time.Duration
	TranscodeTimeoutFactor float64
	// RescueStuckJobsAfter must exceed TranscodeTimeoutMax, otherwise River would rescue
	// (and re-run) jobs that are still legitimately running.
	RescueStuckJobsAfter time.Duration
	FFmpegThreads        int
	FFmpegPreset         string
	WebhookAllowPrivate  bool // allow webhook targets on private/loopback networks (dev only)
	WebhookTimeout       time.Duration
	WebhookMaxAttempts   int
	WebhookRetryBase     time.Duration

	// Kinescope-compatible API (Phase 14, docs/kinescope-compat). Each is a host name (optionally
	// with :port) the API answers on; empty disables that part. URLs use PUBLIC_BASE_URL's scheme.
	CompatAPIHost          string
	CompatUploaderHost     string
	CompatPlayerHost       string
	CompatPlayerScriptHost string // defaults to CompatPlayerHost
}

// CompatURL returns scheme://host for a compat host ("" when host is empty).
func (c *Config) CompatURL(host string) string {
	if host == "" || c.PublicBaseURL == nil {
		return ""
	}
	return c.PublicBaseURL.Scheme + "://" + host
}

// Load reads the environment and validates the settings required for role.
func Load(role Role) (*Config, error) {
	return load(role, os.Getenv)
}

func load(role Role, getenv func(string) string) (*Config, error) {
	return loadWith(role, getenv, os.ReadFile)
}

// secretKeys may be given as files (Docker/Swarm secrets): NAME_FILE=/run/secrets/name.
var secretKeys = map[string]bool{
	"DATABASE_URL": true, "SECURE_LINK_SECRET": true, "TOKEN_SECRET": true, "WEBHOOK_ENCRYPTION_KEY": true,
}

func loadWith(role Role, getenv func(string) string, readFile func(string) ([]byte, error)) (*Config, error) {
	e := &envReader{get: getenv, readFile: readFile}
	c := &Config{
		DatabaseURL: e.str("DATABASE_URL", ""),
		LogFormat:   e.str("LOG_FORMAT", "json"),
		LogLevel:    e.str("LOG_LEVEL", "info"),
		MediaRoot:   e.str("MEDIA_ROOT", "/data/media"),

		HTTPAddr:          e.str("HTTP_ADDR", ":8080"),
		TrustProxyHeaders: e.boolean("TRUST_PROXY_HEADERS", false),

		SecureLinkSecret: e.str("SECURE_LINK_SECRET", ""),
		TokenSecret:      e.str("TOKEN_SECRET", ""),

		MaxUploadBytes:    e.int64("MAX_UPLOAD_BYTES", 5<<30), // 5 GiB
		UploadChunkMB:     e.integer("UPLOAD_CHUNK_MB", 32),
		UploadTokenTTL:    e.duration("UPLOAD_TOKEN_TTL", 24*time.Hour),
		PlaybackTTL:       e.duration("PLAYBACK_TOKEN_TTL", 4*time.Hour),
		PlaybackMaxTTL:    e.duration("PLAYBACK_TOKEN_MAX_TTL", 24*time.Hour),
		HLSLinkTTL:        e.duration("HLS_LINK_TTL", 10*time.Minute),
		UploadCompleteTTL: e.duration("UPLOAD_INCOMPLETE_TTL", 7*24*time.Hour),

		RateLimitRPS:      e.float("RATE_LIMIT_RPS", 20),
		RateLimitBurst:    e.integer("RATE_LIMIT_BURST", 40),
		PlaybackRateRPS:   e.float("PLAYBACK_RATE_LIMIT_RPS", 50),
		PlaybackRateBurst: e.integer("PLAYBACK_RATE_LIMIT_BURST", 200),
		PublicRateRPS:     e.float("PUBLIC_RATE_LIMIT_RPS", 20),
		PublicRateBurst:   e.integer("PUBLIC_RATE_LIMIT_BURST", 100),
		AuthFailRateRPS:   e.float("AUTH_FAIL_RATE_LIMIT_RPS", 0.2),
		AuthFailRateBurst: e.integer("AUTH_FAIL_RATE_LIMIT_BURST", 10),
		// A viewer refreshes about every 8 minutes: these leave room for a school behind one
		// address and a thousand viewers of one video.
		HLSRefreshRateRPS:        e.float("HLS_REFRESH_RATE_LIMIT_RPS", 5),
		HLSRefreshRateBurst:      e.integer("HLS_REFRESH_RATE_LIMIT_BURST", 100),
		HLSRefreshVideoRateRPS:   e.float("HLS_REFRESH_VIDEO_RATE_LIMIT_RPS", 20),
		HLSRefreshVideoRateBurst: e.integer("HLS_REFRESH_VIDEO_RATE_LIMIT_BURST", 600),

		AdminEnabled:         e.boolean("ADMIN_ENABLED", true),
		AdminSessionIdle:     e.duration("ADMIN_SESSION_IDLE", 30*time.Minute),
		AdminSessionMax:      e.duration("ADMIN_SESSION_MAX", 12*time.Hour),
		AdminRequire2FA:      e.boolean("ADMIN_REQUIRE_2FA", false),
		AdminLockoutFailures: e.integer("ADMIN_LOCKOUT_FAILURES", 5),
		AdminLockoutDuration: e.duration("ADMIN_LOCKOUT_DURATION", 15*time.Minute),
		GrafanaURL:           e.str("GRAFANA_URL", ""),
		BrandName:            e.str("BRAND_NAME", "Oqim"),
		BrandLogoFile:        e.str("BRAND_LOGO_FILE", ""),
		BrandIconFile:        e.str("BRAND_ICON_FILE", ""),
		TOTPIssuer:           e.str("TOTP_ISSUER", "media-service"),

		MetricsAddr:            e.str("METRICS_ADDR", ":9090"),
		WorkDir:                e.str("WORK_DIR", os.TempDir()),
		TranscodeWorkers:       e.integer("TRANSCODE_WORKERS", 1),
		WebhookWorkers:         e.integer("WEBHOOK_WORKERS", 10),
		TranscodeTimeoutMin:    e.duration("TRANSCODE_TIMEOUT_MIN", 10*time.Minute),
		TranscodeTimeoutMax:    e.duration("TRANSCODE_TIMEOUT_MAX", e.duration("TRANSCODE_TIMEOUT", 6*time.Hour)),
		TranscodeTimeoutFactor: e.float("TRANSCODE_TIMEOUT_FACTOR", 3),
		RescueStuckJobsAfter:   e.duration("RESCUE_STUCK_JOBS_AFTER", 0),
		FFmpegThreads:          e.integer("FFMPEG_THREADS", 0),
		FFmpegPreset:           e.str("FFMPEG_PRESET", "veryfast"),
		WebhookAllowPrivate:    e.boolean("WEBHOOK_ALLOW_PRIVATE", false),
		WebhookTimeout:         e.duration("WEBHOOK_TIMEOUT", 10*time.Second),
		WebhookMaxAttempts:     e.integer("WEBHOOK_MAX_ATTEMPTS", 15),
		WebhookRetryBase:       e.duration("WEBHOOK_RETRY_BASE", 30*time.Second),
	}
	c.CompatAPIHost = strings.ToLower(e.str("COMPAT_API_HOST", ""))
	c.CompatUploaderHost = strings.ToLower(e.str("COMPAT_UPLOADER_HOST", ""))
	c.CompatPlayerHost = strings.ToLower(e.str("COMPAT_PLAYER_HOST", ""))
	c.CompatPlayerScriptHost = strings.ToLower(e.str("COMPAT_PLAYER_SCRIPT_HOST", c.CompatPlayerHost))
	for name, h := range map[string]string{"COMPAT_API_HOST": c.CompatAPIHost, "COMPAT_UPLOADER_HOST": c.CompatUploaderHost,
		"COMPAT_PLAYER_HOST": c.CompatPlayerHost, "COMPAT_PLAYER_SCRIPT_HOST": c.CompatPlayerScriptHost} {
		if h != "" && !validHostPort(h) {
			e.errs = append(e.errs, fmt.Errorf("%s: want a host name with an optional :port, got %q", name, h))
		}
	}
	if c.CompatAPIHost != "" && c.CompatPlayerHost == "" {
		e.errs = append(e.errs, errors.New("COMPAT_PLAYER_HOST is required with COMPAT_API_HOST (play and embed links)"))
	}
	if raw := e.str("PUBLIC_BASE_URL", "http://localhost:8080"); raw != "" {
		u, err := url.Parse(strings.TrimRight(raw, "/"))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			e.errs = append(e.errs, fmt.Errorf("PUBLIC_BASE_URL: must be an absolute http(s) URL"))
		} else {
			c.PublicBaseURL = u
		}
	}
	if raw := e.str("WEBHOOK_ENCRYPTION_KEY", ""); raw != "" {
		k, err := decodeKey(raw)
		if err != nil {
			e.errs = append(e.errs, fmt.Errorf("WEBHOOK_ENCRYPTION_KEY: %w", err))
		}
		c.WebhookKey = k
	}
	if c.RescueStuckJobsAfter == 0 {
		c.RescueStuckJobsAfter = c.TranscodeTimeoutMax + 15*time.Minute
	}
	if c.TranscodeTimeoutMin <= 0 || c.TranscodeTimeoutMax < c.TranscodeTimeoutMin || c.TranscodeTimeoutFactor <= 0 {
		e.errs = append(e.errs, errors.New("TRANSCODE_TIMEOUT_MIN must be > 0, TRANSCODE_TIMEOUT_MAX >= MIN and TRANSCODE_TIMEOUT_FACTOR > 0"))
	}
	if c.RescueStuckJobsAfter <= c.TranscodeTimeoutMax {
		e.errs = append(e.errs, fmt.Errorf("RESCUE_STUCK_JOBS_AFTER (%s) must be greater than TRANSCODE_TIMEOUT_MAX (%s)",
			c.RescueStuckJobsAfter, c.TranscodeTimeoutMax))
	}

	if c.DatabaseURL == "" {
		e.errs = append(e.errs, errors.New("DATABASE_URL is required"))
	}
	switch c.LogFormat {
	case "json", "text":
	default:
		e.errs = append(e.errs, fmt.Errorf("LOG_FORMAT: want json or text, got %q", c.LogFormat))
	}
	if role == RoleAPI || role == RoleWorker {
		requireLinkSecret(e, c.SecureLinkSecret)
		requireSecret(e, "TOKEN_SECRET", c.TokenSecret)
		if c.WebhookKey == nil {
			e.errs = append(e.errs, errors.New("WEBHOOK_ENCRYPTION_KEY is required"))
		}
	}
	if c.MaxUploadBytes <= 0 {
		e.errs = append(e.errs, errors.New("MAX_UPLOAD_BYTES must be positive"))
	}
	// Each chunk is one PATCH: small chunks lose little on a broken connection, large ones
	// make fewer requests. Proxies in front must accept a body of this size (ADR 0015).
	if c.UploadChunkMB < 5 || c.UploadChunkMB > 256 {
		e.errs = append(e.errs, fmt.Errorf("UPLOAD_CHUNK_MB: want 5..256, got %d", c.UploadChunkMB))
	}
	if c.PlaybackTTL <= 0 || c.PlaybackMaxTTL < c.PlaybackTTL {
		e.errs = append(e.errs, errors.New("PLAYBACK_TOKEN_TTL must be positive and <= PLAYBACK_TOKEN_MAX_TTL"))
	}
	// The player refreshes ahead of expiry (a quarter of the lifetime, at most 2 min): below 30 s
	// it would mostly be refreshing; above an hour a copied link lives too long.
	if c.HLSLinkTTL < 30*time.Second || c.HLSLinkTTL > time.Hour {
		e.errs = append(e.errs, fmt.Errorf("HLS_LINK_TTL: want 30s..1h, got %s", c.HLSLinkTTL))
	}
	if c.TranscodeWorkers < 1 || c.WebhookWorkers < 1 {
		e.errs = append(e.errs, errors.New("TRANSCODE_WORKERS and WEBHOOK_WORKERS must be >= 1"))
	}
	if c.AdminSessionIdle <= 0 || c.AdminSessionIdle > 24*time.Hour || c.AdminSessionMax < c.AdminSessionIdle ||
		c.AdminLockoutFailures < 1 || c.AdminLockoutDuration <= 0 {
		e.errs = append(e.errs, errors.New("ADMIN_SESSION_IDLE (0-24h], ADMIN_SESSION_MAX >= idle, ADMIN_LOCKOUT_* > 0 required"))
	}
	if err := checkLabel(c.BrandName, 40, ""); err != nil {
		e.errs = append(e.errs, fmt.Errorf("BRAND_NAME: %w", err))
	}
	// The issuer is the label prefix of otpauth://totp/<issuer>:<account>.
	if err := checkLabel(c.TOTPIssuer, 64, ":"); err != nil {
		e.errs = append(e.errs, fmt.Errorf("TOTP_ISSUER: %w", err))
	}
	if c.WebhookMaxAttempts < 1 || c.WebhookRetryBase <= 0 || c.WebhookTimeout <= 0 {
		e.errs = append(e.errs, errors.New("WEBHOOK_MAX_ATTEMPTS >= 1, WEBHOOK_RETRY_BASE > 0 and WEBHOOK_TIMEOUT > 0 required"))
	}
	for _, rl := range []struct {
		name  string
		rps   float64
		burst int
	}{{"RATE_LIMIT", c.RateLimitRPS, c.RateLimitBurst}, {"PLAYBACK_RATE_LIMIT", c.PlaybackRateRPS, c.PlaybackRateBurst},
		{"PUBLIC_RATE_LIMIT", c.PublicRateRPS, c.PublicRateBurst}, {"AUTH_FAIL_RATE_LIMIT", c.AuthFailRateRPS, c.AuthFailRateBurst},
		{"HLS_REFRESH_RATE_LIMIT", c.HLSRefreshRateRPS, c.HLSRefreshRateBurst},
		{"HLS_REFRESH_VIDEO_RATE_LIMIT", c.HLSRefreshVideoRateRPS, c.HLSRefreshVideoRateBurst}} {
		if rl.rps <= 0 || rl.burst < 1 {
			e.errs = append(e.errs, fmt.Errorf("%s_RPS must be > 0 and %s_BURST >= 1", rl.name, rl.name))
		}
	}
	if len(e.errs) > 0 {
		return nil, fmt.Errorf("config: %w", errors.Join(e.errs...))
	}
	return c, nil
}

// MinSecretLen is the minimum accepted length of shared secrets.
const MinSecretLen = 32

func requireSecret(e *envReader, name, v string) {
	if len(v) < MinSecretLen {
		e.errs = append(e.errs, fmt.Errorf("%s is required and must be at least %d characters", name, MinSecretLen))
	}
}

// SECURE_LINK_SECRET keys MD5 in nginx's secure_link_md5 (ADR 0018), so it must hold at least 32
// random bytes: 64 characters of hex (openssl rand -hex 32), 43 of another encoding such as
// base64. It is pasted into a quoted nginx string, where " $ \ change the meaning, and nginx
// keeps white space this loader trims. deploy/nginx/05-secret-from-file.envsh has the same rule.
const (
	minLinkSecretHex   = 64
	minLinkSecretOther = 43
)

func requireLinkSecret(e *envReader, v string) {
	need := minLinkSecretOther
	if strings.Trim(v, "0123456789abcdefABCDEF") == "" {
		need = minLinkSecretHex
	}
	switch {
	case len(v) < need:
		e.errs = append(e.errs, fmt.Errorf("SECURE_LINK_SECRET is required and must hold at least 32 random bytes: "+
			"%d characters in this encoding, got %d (generate with: openssl rand -hex 32)", need, len(v)))
	case strings.ContainsAny(v, "\"$\\ \t\r\n\v\f"):
		e.errs = append(e.errs, errors.New(`SECURE_LINK_SECRET must not contain quotes, $, \ or white space`))
	}
}

type envReader struct {
	get      func(string) string
	readFile func(string) ([]byte, error)
	errs     []error
}

// checkLabel validates a short display name: valid UTF-8, at most max characters, no control
// characters and none of the forbidden ones.
func checkLabel(s string, max int, forbidden string) error {
	if !utf8.ValidString(s) {
		return errors.New("not valid UTF-8")
	}
	if n := utf8.RuneCountInString(s); n > max {
		return fmt.Errorf("at most %d characters, got %d", max, n)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return errors.New("control characters are not allowed")
		}
		if strings.ContainsRune(forbidden, r) {
			return fmt.Errorf("%q is not allowed", r)
		}
	}
	return nil
}

func (e *envReader) str(key, def string) string {
	if secretKeys[key] {
		if path := strings.TrimSpace(e.get(key + "_FILE")); path != "" {
			if e.get(key) != "" {
				e.errs = append(e.errs, fmt.Errorf("set either %s or %s_FILE, not both", key, key))
				return def
			}
			b, err := e.readFile(path)
			if err != nil {
				e.errs = append(e.errs, fmt.Errorf("%s_FILE: %w", key, err))
				return def
			}
			return strings.TrimSpace(string(b))
		}
	}
	if v := strings.TrimSpace(e.get(key)); v != "" {
		return v
	}
	return def
}

func (e *envReader) integer(key string, def int) int {
	v := e.get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return n
}

func (e *envReader) int64(key string, def int64) int64 {
	v := e.get(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return n
}

func (e *envReader) float(key string, def float64) float64 {
	v := e.get(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return n
}

func (e *envReader) boolean(key string, def bool) bool {
	v := e.get(key)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return b
}

func (e *envReader) duration(key string, def time.Duration) time.Duration {
	v := e.get(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%s: %w", key, err))
		return def
	}
	return d
}

// validHostPort accepts "name", "name:port" (DNS-like names, no scheme or path).
func validHostPort(h string) bool {
	host, port, hasPort := strings.Cut(h, ":")
	if hasPort {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

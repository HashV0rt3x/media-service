package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func validEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":           "postgres://u:p@localhost/db",
		"SECURE_LINK_SECRET":     strings.Repeat("5e", 32),
		"TOKEN_SECRET":           strings.Repeat("t", 32),
		"WEBHOOK_ENCRYPTION_KEY": strings.Repeat("ab", 32),
	}
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		role    Role
		mutate  func(map[string]string)
		wantErr string
		check   func(*testing.T, *Config)
	}{
		{
			name: "defaults",
			role: RoleAPI,
			check: func(t *testing.T, c *Config) {
				if c.HTTPAddr != ":8080" || c.LogFormat != "json" || c.PlaybackTTL != 4*time.Hour || c.UploadChunkMB != 32 {
					t.Fatalf("unexpected defaults: %+v", c)
				}
				if c.TranscodeTimeoutMax != 6*time.Hour || c.RescueStuckJobsAfter != c.TranscodeTimeoutMax+15*time.Minute {
					t.Fatalf("rescue default not derived from max timeout: %v %v", c.TranscodeTimeoutMax, c.RescueStuckJobsAfter)
				}
				if len(c.WebhookKey) != 32 {
					t.Fatalf("webhook key len %d", len(c.WebhookKey))
				}
			},
		},
		{name: "missing db", role: RoleCLI, mutate: func(m map[string]string) { delete(m, "DATABASE_URL") }, wantErr: "DATABASE_URL"},
		{name: "short secret", role: RoleAPI, mutate: func(m map[string]string) { m["TOKEN_SECRET"] = "short" }, wantErr: "TOKEN_SECRET"},
		// SECURE_LINK_SECRET: 32 random bytes, 64 hex characters or 43 base64 (ADR 0018).
		{name: "link secret 64 hex", role: RoleAPI, mutate: func(m map[string]string) { m["SECURE_LINK_SECRET"] = strings.Repeat("aF", 32) }},
		{name: "link secret 63 hex", role: RoleAPI, mutate: func(m map[string]string) { m["SECURE_LINK_SECRET"] = strings.Repeat("a", 63) },
			wantErr: "SECURE_LINK_SECRET is required and must hold at least 32 random bytes: 64 characters"},
		{name: "link secret 48 hex (24 bytes)", role: RoleWorker, mutate: func(m map[string]string) { m["SECURE_LINK_SECRET"] = strings.Repeat("ab", 24) },
			wantErr: "SECURE_LINK_SECRET"},
		{name: "link secret base64", role: RoleAPI, mutate: func(m map[string]string) {
			m["SECURE_LINK_SECRET"] = strings.Repeat("Ab+/", 10) + "Ab="
		}},
		{name: "link secret 43 other", role: RoleAPI, mutate: func(m map[string]string) { m["SECURE_LINK_SECRET"] = "g" + strings.Repeat("0", 42) }},
		{name: "link secret 42 other", role: RoleAPI, mutate: func(m map[string]string) { m["SECURE_LINK_SECRET"] = "g" + strings.Repeat("0", 41) },
			wantErr: "43 characters in this encoding, got 42"},
		{name: "link secret with quote", role: RoleAPI, mutate: func(m map[string]string) { m["SECURE_LINK_SECRET"] = strings.Repeat("a", 64) + `"` },
			wantErr: "must not contain"},
		{name: "link secret with dollar", role: RoleAPI, mutate: func(m map[string]string) { m["SECURE_LINK_SECRET"] = "$" + strings.Repeat("a", 64) },
			wantErr: "must not contain"},
		{name: "link secret with inner space", role: RoleAPI, mutate: func(m map[string]string) {
			m["SECURE_LINK_SECRET"] = strings.Repeat("a", 32) + " " + strings.Repeat("b", 32)
		}, wantErr: "must not contain"},
		{name: "cli does not need the link secret", role: RoleCLI, mutate: func(m map[string]string) { m["SECURE_LINK_SECRET"] = "short" }},
		{name: "cli does not need secrets", role: RoleCLI, mutate: func(m map[string]string) { delete(m, "TOKEN_SECRET"); delete(m, "WEBHOOK_ENCRYPTION_KEY") }},
		{name: "bad key", role: RoleWorker, mutate: func(m map[string]string) { m["WEBHOOK_ENCRYPTION_KEY"] = "nope" }, wantErr: "WEBHOOK_ENCRYPTION_KEY"},
		{name: "base64 key", role: RoleWorker, mutate: func(m map[string]string) {
			m["WEBHOOK_ENCRYPTION_KEY"] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		}},
		{name: "bad duration", role: RoleAPI, mutate: func(m map[string]string) { m["PLAYBACK_TOKEN_TTL"] = "soon" }, wantErr: "PLAYBACK_TOKEN_TTL"},
		{name: "hls link ttl default", role: RoleAPI, check: func(t *testing.T, c *Config) {
			if c.HLSLinkTTL != 10*time.Minute || c.HLSRefreshRateRPS != 5 || c.HLSRefreshVideoRateBurst != 600 {
				t.Fatalf("hls link defaults: %v %v %v", c.HLSLinkTTL, c.HLSRefreshRateRPS, c.HLSRefreshVideoRateBurst)
			}
		}},
		{name: "hls link ttl 40s", role: RoleAPI, mutate: func(m map[string]string) { m["HLS_LINK_TTL"] = "40s" }},
		{name: "hls link ttl too short", role: RoleAPI, mutate: func(m map[string]string) { m["HLS_LINK_TTL"] = "10s" }, wantErr: "HLS_LINK_TTL"},
		{name: "hls link ttl too long", role: RoleAPI, mutate: func(m map[string]string) { m["HLS_LINK_TTL"] = "2h" }, wantErr: "HLS_LINK_TTL"},
		{name: "hls refresh limit", role: RoleAPI, mutate: func(m map[string]string) { m["HLS_REFRESH_VIDEO_RATE_LIMIT_RPS"] = "0" },
			wantErr: "HLS_REFRESH_VIDEO_RATE_LIMIT"},
		{name: "ttl above max", role: RoleAPI, mutate: func(m map[string]string) { m["PLAYBACK_TOKEN_TTL"] = "48h" }, wantErr: "PLAYBACK_TOKEN_TTL"},
		{name: "bad base url", role: RoleAPI, mutate: func(m map[string]string) { m["PUBLIC_BASE_URL"] = "ftp://x" }, wantErr: "PUBLIC_BASE_URL"},
		{name: "rescue not above max timeout", role: RoleWorker, mutate: func(m map[string]string) {
			m["TRANSCODE_TIMEOUT_MAX"] = "1h"
			m["RESCUE_STUCK_JOBS_AFTER"] = "1h"
		}, wantErr: "RESCUE_STUCK_JOBS_AFTER"},
		{name: "legacy TRANSCODE_TIMEOUT alias", role: RoleWorker, mutate: func(m map[string]string) { m["TRANSCODE_TIMEOUT"] = "2h" },
			check: func(t *testing.T, c *Config) {
				if c.TranscodeTimeoutMax != 2*time.Hour || c.RescueStuckJobsAfter != 2*time.Hour+15*time.Minute {
					t.Fatalf("alias: %v %v", c.TranscodeTimeoutMax, c.RescueStuckJobsAfter)
				}
			}},
		{name: "min above max", role: RoleWorker, mutate: func(m map[string]string) {
			m["TRANSCODE_TIMEOUT_MIN"] = "3h"
			m["TRANSCODE_TIMEOUT_MAX"] = "1h"
		}, wantErr: "TRANSCODE_TIMEOUT_MIN"},
		{name: "chunk too small", role: RoleAPI, mutate: func(m map[string]string) { m["UPLOAD_CHUNK_MB"] = "1" }, wantErr: "UPLOAD_CHUNK_MB"},
		{name: "chunk too large", role: RoleAPI, mutate: func(m map[string]string) { m["UPLOAD_CHUNK_MB"] = "1024" }, wantErr: "UPLOAD_CHUNK_MB"},
		{name: "chunk 64", role: RoleAPI, mutate: func(m map[string]string) { m["UPLOAD_CHUNK_MB"] = "64" },
			check: func(t *testing.T, c *Config) {
				if c.UploadChunkMB != 64 {
					t.Fatalf("chunk %d", c.UploadChunkMB)
				}
			}},
		{name: "bad log format", role: RoleAPI, mutate: func(m map[string]string) { m["LOG_FORMAT"] = "xml" }, wantErr: "LOG_FORMAT"},
		// Brand (Phase 19): the TOTP issuer does not follow the brand name.
		{name: "brand defaults", role: RoleAPI, check: func(t *testing.T, c *Config) {
			if c.BrandName != "Oqim" || c.BrandLogoFile != "" || c.BrandIconFile != "" || c.TOTPIssuer != "media-service" {
				t.Fatalf("brand defaults: %q %q %q %q", c.BrandName, c.BrandLogoFile, c.BrandIconFile, c.TOTPIssuer)
			}
		}},
		{name: "brand name does not change the issuer", role: RoleAPI, mutate: func(m map[string]string) {
			m["BRAND_NAME"] = " Oʻquv Markazi "
			m["BRAND_LOGO_FILE"] = "/etc/brand/logo.svg"
		}, check: func(t *testing.T, c *Config) {
			if c.BrandName != "Oʻquv Markazi" || c.BrandLogoFile != "/etc/brand/logo.svg" || c.TOTPIssuer != "media-service" {
				t.Fatalf("got %q %q %q", c.BrandName, c.BrandLogoFile, c.TOTPIssuer)
			}
		}},
		{name: "issuer set", role: RoleAPI, mutate: func(m map[string]string) { m["TOTP_ISSUER"] = "Acme Media" },
			check: func(t *testing.T, c *Config) {
				if c.TOTPIssuer != "Acme Media" || c.BrandName != "Oqim" {
					t.Fatalf("got %q %q", c.TOTPIssuer, c.BrandName)
				}
			}},
		{name: "brand name too long", role: RoleAPI, mutate: func(m map[string]string) { m["BRAND_NAME"] = strings.Repeat("ʻ", 41) },
			wantErr: "BRAND_NAME: at most 40 characters, got 41"},
		{name: "brand name control character", role: RoleAPI, mutate: func(m map[string]string) { m["BRAND_NAME"] = "Oqim\u0007" },
			wantErr: "BRAND_NAME: control characters"},
		{name: "brand name not utf-8", role: RoleAPI, mutate: func(m map[string]string) { m["BRAND_NAME"] = "Oq\xffim" }, wantErr: "BRAND_NAME: not valid UTF-8"},
		{name: "issuer with colon", role: RoleAPI, mutate: func(m map[string]string) { m["TOTP_ISSUER"] = "media:service" },
			wantErr: "TOTP_ISSUER: ':' is not allowed"},
		{name: "issuer too long", role: RoleAPI, mutate: func(m map[string]string) { m["TOTP_ISSUER"] = strings.Repeat("x", 65) },
			wantErr: "TOTP_ISSUER: at most 64 characters"},
		{
			name:   "trailing slash trimmed",
			role:   RoleAPI,
			mutate: func(m map[string]string) { m["PUBLIC_BASE_URL"] = "https://media.example.com/" },
			check: func(t *testing.T, c *Config) {
				if got := c.PublicBaseURL.String(); got != "https://media.example.com" {
					t.Fatalf("got %q", got)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnv()
			if tt.mutate != nil {
				tt.mutate(env)
			}
			c, err := load(tt.role, func(k string) string { return env[k] })
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("want error containing %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.check != nil {
				tt.check(t, c)
			}
		})
	}
}

func TestSecretFiles(t *testing.T) {
	files := map[string]string{
		"/run/secrets/token": strings.Repeat("f", 40) + "\n",
		"/run/secrets/dburl": "postgres://a:b@db/media\n",
	}
	read := func(p string) ([]byte, error) {
		if v, ok := files[p]; ok {
			return []byte(v), nil
		}
		return nil, errors.New("no such file")
	}
	tests := []struct {
		name    string
		mutate  func(map[string]string)
		wantErr string
		check   func(*testing.T, *Config)
	}{
		{name: "from file", mutate: func(m map[string]string) {
			delete(m, "TOKEN_SECRET")
			delete(m, "DATABASE_URL")
			m["TOKEN_SECRET_FILE"] = "/run/secrets/token"
			m["DATABASE_URL_FILE"] = "/run/secrets/dburl"
		}, check: func(t *testing.T, c *Config) {
			if c.TokenSecret != strings.Repeat("f", 40) || c.DatabaseURL != "postgres://a:b@db/media" {
				t.Fatalf("got %q %q", c.TokenSecret, c.DatabaseURL)
			}
		}},
		{name: "both set", mutate: func(m map[string]string) { m["TOKEN_SECRET_FILE"] = "/run/secrets/token" }, wantErr: "not both"},
		{name: "missing file", mutate: func(m map[string]string) {
			delete(m, "TOKEN_SECRET")
			m["TOKEN_SECRET_FILE"] = "/nope"
		}, wantErr: "TOKEN_SECRET_FILE"},
		{name: "non-secret keys ignore _FILE", mutate: func(m map[string]string) { m["LOG_FORMAT_FILE"] = "/run/secrets/token" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnv()
			tt.mutate(env)
			c, err := loadWith(RoleAPI, func(k string) string { return env[k] }, read)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("want %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tt.check != nil {
				tt.check(t, c)
			}
		})
	}
}

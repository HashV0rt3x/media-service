package config

import (
	"strings"
	"testing"
	"time"
)

func validEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL":           "postgres://u:p@localhost/db",
		"SECURE_LINK_SECRET":     strings.Repeat("s", 32),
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
				if c.HTTPAddr != ":8080" || c.LogFormat != "json" || c.PlaybackTTL != 4*time.Hour {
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
		{name: "cli does not need secrets", role: RoleCLI, mutate: func(m map[string]string) { delete(m, "TOKEN_SECRET"); delete(m, "WEBHOOK_ENCRYPTION_KEY") }},
		{name: "bad key", role: RoleWorker, mutate: func(m map[string]string) { m["WEBHOOK_ENCRYPTION_KEY"] = "nope" }, wantErr: "WEBHOOK_ENCRYPTION_KEY"},
		{name: "base64 key", role: RoleWorker, mutate: func(m map[string]string) {
			m["WEBHOOK_ENCRYPTION_KEY"] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
		}},
		{name: "bad duration", role: RoleAPI, mutate: func(m map[string]string) { m["PLAYBACK_TOKEN_TTL"] = "soon" }, wantErr: "PLAYBACK_TOKEN_TTL"},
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
		{name: "bad log format", role: RoleAPI, mutate: func(m map[string]string) { m["LOG_FORMAT"] = "xml" }, wantErr: "LOG_FORMAT"},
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

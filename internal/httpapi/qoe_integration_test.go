package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"media-service/internal/auth"
	"media-service/internal/metrics"
)

func TestQoEBeacons(t *testing.T) {
	metrics.RegisterQoE()
	e := newEnv(t)
	signer := auth.NewSigner(strings.Repeat("t", 32))
	tok := func(age time.Duration) string {
		s, _, _ := signer.WithClock(func() time.Time { return time.Now().Add(-age) }).
			Sign(auth.KindEmbed, auth.Claims{VideoID: "v", TenantID: "tenant-q", ViewerID: "s1"}, time.Hour)
		return s
	}
	post := func(body []byte) int {
		resp, err := http.Post(e.srv.URL+"/v1/qoe", "text/plain;charset=UTF-8", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	beacon := func(token string) []byte {
		b, _ := json.Marshal(map[string]any{"token": token, "startup_ms": 900, "watch_s": 30, "rebuffer_s": 0.2, "bytes": 5e5, "height": 360})
		return b
	}
	tests := []struct {
		name string
		body []byte
		want int
	}{
		{"valid", beacon(tok(0)), 204},
		{"expired 30 min ago (grace)", beacon(tok(90 * time.Minute)), 204},
		{"expired 2 h ago", beacon(tok(3 * time.Hour)), 401},
		{"upload token", beacon(strings.Replace(tok(0), "met.", "mut.", 1)), 401},
		{"garbage", []byte("not json"), 400},
		{"too large", bytes.Repeat([]byte("a"), 5000), 413},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := post(tt.body); got != tt.want {
				t.Fatalf("status %d, want %d", got, tt.want)
			}
		})
	}
	// The beacons show up in /metrics.
	resp, err := http.Get(e.srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(resp.Body)
	for _, want := range []string{
		`media_qoe_watch_seconds_total{device="desktop",height="360",tenant="tenant-q"} 60`,
		`media_qoe_sessions_total{device="desktop",tenant="tenant-q"} 2`,
		`media_qoe_beacons_rejected_total{reason="bad_token"} 2`,
	} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("metrics missing %q", want)
		}
	}
}

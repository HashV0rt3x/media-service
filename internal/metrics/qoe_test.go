package metrics

import (
	"math"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func f(v float64) *float64 { return &v }

func TestRecordBeacon(t *testing.T) {
	RegisterQoE()
	RegisterQoE() // idempotent
	RecordBeacon("t1", "desktop", Beacon{StartupMS: f(1500), WatchS: 30, RebufferS: 0.3, RebufferCount: 1, Bytes: 1e6, Height: 720,
		Errors: []BeaconError{{Type: "networkError"}, {Type: "<script>", Fatal: true}}})
	RecordBeacon("t1", "desktop", Beacon{WatchS: 1e9, RebufferS: -5, Bytes: math.Inf(1), Height: 1080}) // clamped

	tests := []struct {
		name string
		got  float64
		want float64
	}{
		{"sessions", testutil.ToFloat64(qoeSessions.WithLabelValues("t1", "desktop")), 1},
		{"watch 720", testutil.ToFloat64(qoeWatch.WithLabelValues("t1", "desktop", "720")), 30},
		{"watch 1080 clamped", testutil.ToFloat64(qoeWatch.WithLabelValues("t1", "desktop", "1080")), maxWatchPerBeacon},
		{"rebuffer (negative ignored)", testutil.ToFloat64(qoeRebuffer.WithLabelValues("t1", "desktop")), 0.3},
		{"rebuffer events", testutil.ToFloat64(qoeRebufferEvents.WithLabelValues("t1", "desktop")), 1},
		{"bytes (inf ignored)", testutil.ToFloat64(qoeBytes.WithLabelValues("t1")), 1e6},
		{"known error type", testutil.ToFloat64(qoeErrors.WithLabelValues("t1", "networkError", "false")), 1},
		{"unknown error type normalised", testutil.ToFloat64(qoeErrors.WithLabelValues("t1", "otherError", "true")), 1},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %v, want %v", tt.name, tt.got, tt.want)
		}
	}
	if n := testutil.CollectAndCount(qoeStartup); n != 1 {
		t.Errorf("startup series %d", n)
	}
}

func TestDeviceClassAndHeight(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)":      "mobile",
		"Mozilla/5.0 (Linux; Android 15; Pixel 7) Mobile Safari":      "mobile",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/140 Safari": "desktop",
		"": "desktop",
	} {
		if got := DeviceClass(ua); got != want {
			t.Errorf("DeviceClass(%q) = %s", ua, got)
		}
	}
	for h, want := range map[int]string{0: "unknown", 360: "360", 640: "720", 720: "720", 1080: "1080", 1920: "other", 270: "360"} {
		if got := heightLabel(h); got != want {
			t.Errorf("heightLabel(%d) = %s, want %s", h, got, want)
		}
	}
}

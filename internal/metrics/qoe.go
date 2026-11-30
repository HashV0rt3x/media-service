package metrics

import (
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
)

var (
	qoeSessions = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "media_qoe_sessions_total", Help: "Playback sessions that reported a startup time.",
	}, []string{"tenant", "device"})
	qoeStartup = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "media_qoe_startup_seconds",
		Help:    "Time from play request to first frame.",
		Buckets: []float64{0.25, 0.5, 0.75, 1, 1.5, 2, 3, 5, 8, 13, 20},
	}, []string{"tenant", "device"})
	qoeWatch = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "media_qoe_watch_seconds_total", Help: "Seconds of video actually played.",
	}, []string{"tenant", "device", "height"})
	qoeRebuffer = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "media_qoe_rebuffer_seconds_total", Help: "Seconds spent stalled after playback started.",
	}, []string{"tenant", "device"})
	qoeRebufferEvents = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "media_qoe_rebuffer_events_total", Help: "Number of stalls after playback started.",
	}, []string{"tenant", "device"})
	qoeErrors = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "media_qoe_errors_total", Help: "Player errors by type and fatality.",
	}, []string{"tenant", "type", "fatal"})
	qoeBytes = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "media_qoe_bytes_total", Help: "Media bytes downloaded by players (segments + init).",
	}, []string{"tenant"})
	qoeRejected = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "media_qoe_beacons_rejected_total", Help: "QoE beacons rejected by reason.",
	}, []string{"reason"})
)

var qoeOnce sync.Once

// RegisterQoE registers the player QoE metrics (API process). Safe to call more than once.
func RegisterQoE() {
	qoeOnce.Do(func() {
		prometheus.MustRegister(qoeSessions, qoeStartup, qoeWatch, qoeRebuffer, qoeRebufferEvents, qoeErrors, qoeBytes, qoeRejected)
	})
}

// Beacon is one QoE report from the player. Counters are deltas since the previous beacon.
type Beacon struct {
	Token         string        `json:"token"`
	StartupMS     *float64      `json:"startup_ms,omitempty"`
	WatchS        float64       `json:"watch_s"`
	RebufferS     float64       `json:"rebuffer_s"`
	RebufferCount int           `json:"rebuffer_count"`
	Bytes         float64       `json:"bytes"`
	Height        int           `json:"height"`
	Errors        []BeaconError `json:"errors"`
	Final         bool          `json:"final"`
}

// BeaconError is one player error.
type BeaconError struct {
	Type  string `json:"type"`
	Fatal bool   `json:"fatal"`
}

// Limits per beacon (beacons are sent every 30 s; generous margins for background tabs).
const (
	maxWatchPerBeacon  = 600.0
	maxBytesPerBeacon  = 2e9
	maxStartup         = 120.0
	maxErrorsPerBeacon = 20
)

// clamp limits v to [0, hi]; NaN and ±Inf become 0.
func clamp(v, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Max(0, math.Min(hi, v))
}

// DeviceClass maps a User-Agent to "mobile" or "desktop".
func DeviceClass(ua string) string {
	for _, m := range []string{"Mobi", "Android", "iPhone", "iPad", "iPod"} {
		if strings.Contains(ua, m) {
			return "mobile"
		}
	}
	return "desktop"
}

func heightLabel(h int) string {
	switch {
	case h <= 0:
		return "unknown"
	case h <= 400:
		return "360"
	case h <= 800:
		return "720"
	case h <= 1200:
		return "1080"
	default:
		return "other"
	}
}

var errorTypes = map[string]bool{"networkError": true, "mediaError": true, "muxError": true, "keySystemError": true, "otherError": true, "videoElement": true}

// RecordBeacon applies a validated beacon to the metrics.
func RecordBeacon(tenant, device string, b Beacon) {
	if b.StartupMS != nil {
		qoeSessions.WithLabelValues(tenant, device).Inc()
		qoeStartup.WithLabelValues(tenant, device).Observe(clamp(*b.StartupMS/1000, maxStartup))
	}
	if w := clamp(b.WatchS, maxWatchPerBeacon); w > 0 {
		qoeWatch.WithLabelValues(tenant, device, heightLabel(b.Height)).Add(w)
	}
	if r := clamp(b.RebufferS, maxWatchPerBeacon); r > 0 {
		qoeRebuffer.WithLabelValues(tenant, device).Add(r)
	}
	if n := clamp(float64(b.RebufferCount), 1000); n > 0 {
		qoeRebufferEvents.WithLabelValues(tenant, device).Add(n)
	}
	if by := clamp(b.Bytes, maxBytesPerBeacon); by > 0 {
		qoeBytes.WithLabelValues(tenant).Add(by)
	}
	for i, e := range b.Errors {
		if i >= maxErrorsPerBeacon {
			break
		}
		t := e.Type
		if !errorTypes[t] {
			t = "otherError"
		}
		qoeErrors.WithLabelValues(tenant, t, strconv.FormatBool(e.Fatal)).Inc()
	}
}

// Rejected counts a rejected beacon.
func Rejected(reason string) { qoeRejected.WithLabelValues(reason).Inc() }

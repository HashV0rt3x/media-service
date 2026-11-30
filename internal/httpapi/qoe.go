package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"media-service/internal/auth"
	qoemetrics "media-service/internal/metrics"
)

// qoeGrace: beacons sent shortly after the embed token expired (end of a long session) are
// still accepted.
const qoeGrace = time.Hour

// qoe receives player QoE beacons (navigator.sendBeacon, text/plain JSON), authenticated by the
// embed token the page was opened with.
func (s *server) qoe(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		qoemetrics.Rejected("too_large")
		writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "beacon too large")
		return
	}
	var b qoemetrics.Beacon
	if err := json.Unmarshal(body, &b); err != nil {
		qoemetrics.Rejected("bad_json")
		writeError(w, r, http.StatusBadRequest, "invalid_body", "invalid beacon")
		return
	}
	claims, err := s.signer.Verify(auth.KindEmbed, b.Token)
	if err != nil {
		claims, err = s.signer.WithClock(func() time.Time { return time.Now().Add(-qoeGrace) }).Verify(auth.KindEmbed, b.Token)
	}
	if err != nil {
		qoemetrics.Rejected("bad_token")
		writeError(w, r, http.StatusUnauthorized, "unauthorized", "invalid token")
		return
	}
	qoemetrics.RecordBeacon(claims.TenantID, qoemetrics.DeviceClass(r.UserAgent()), b)
	w.WriteHeader(http.StatusNoContent)
}

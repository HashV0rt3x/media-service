package httpapi_test

import (
	"net/http"
	"testing"
)

func TestRateLimits(t *testing.T) {
	e := newEnv(t) // defaults: api key 20 rps burst 40; auth failures 0.2 rps burst 10
	_, key := e.tenantWithKey(t, 1<<30)

	codes := map[int]int{}
	for i := 0; i < 60; i++ {
		resp, _ := e.call(t, http.MethodGet, "/v1/videos", key, nil)
		codes[resp.StatusCode]++
		if resp.StatusCode == 429 && resp.Header.Get("Retry-After") == "" {
			t.Fatal("429 without Retry-After")
		}
	}
	if codes[200] < 40 || codes[429] == 0 {
		t.Fatalf("api key limit not applied: %v", codes)
	}

	// Failed authentication: after the burst, this IP is throttled even before key checks.
	e2 := newEnv(t)
	var last int
	for i := 0; i < 12; i++ {
		resp, _ := e2.call(t, http.MethodGet, "/v1/videos", "msk_0123456789ab_"+"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", nil)
		last = resp.StatusCode
	}
	if last != 429 {
		t.Fatalf("auth failures not throttled, last status %d", last)
	}
}

package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestWebhookEndpoints(t *testing.T) {
	e := newEnv(t)
	_, key := e.tenantWithKey(t, 1<<30)
	_, otherKey := e.tenantWithKey(t, 1<<30)

	bad := []struct {
		name string
		body any
		want int
	}{
		{"http not allowed", map[string]any{"url": "http://myrobo.uz/hook"}, 400},
		{"private ip", map[string]any{"url": "https://10.0.0.1/hook"}, 400},
		{"metadata ip", map[string]any{"url": "https://169.254.169.254/"}, 400},
		{"unknown event", map[string]any{"url": "https://myrobo.uz/hook", "events": []string{"video.exploded"}}, 400},
		{"missing url", map[string]any{}, 400},
	}
	for _, b := range bad {
		t.Run(b.name, func(t *testing.T) {
			if resp, body := e.call(t, http.MethodPost, "/v1/webhooks", key, b.body); resp.StatusCode != b.want {
				t.Fatalf("%d %s", resp.StatusCode, body)
			}
		})
	}

	resp, body := e.call(t, http.MethodPost, "/v1/webhooks", key, map[string]any{"url": "https://myrobo.uz/media/hook", "events": []string{"video.ready", "video.failed"}})
	if resp.StatusCode != 201 {
		t.Fatalf("create: %d %s", resp.StatusCode, body)
	}
	var created struct {
		ID     string   `json:"id"`
		Secret string   `json:"secret"`
		Events []string `json:"events"`
	}
	_ = json.Unmarshal(body, &created)
	if !strings.HasPrefix(created.Secret, "whsec_") || len(created.Events) != 2 {
		t.Fatalf("created %s", body)
	}
	// Secret is stored encrypted, never returned again.
	var enc []byte
	_ = e.pool.QueryRow(context.Background(), "SELECT secret_enc FROM webhook_endpoints WHERE id=$1", created.ID).Scan(&enc)
	if strings.Contains(string(enc), created.Secret) {
		t.Fatal("secret stored in plaintext")
	}
	_, body = e.call(t, http.MethodGet, "/v1/webhooks", key, nil)
	if strings.Contains(string(body), "whsec_") || !strings.Contains(string(body), created.ID) {
		t.Fatalf("list: %s", body)
	}
	if resp, _ := e.call(t, http.MethodGet, "/v1/webhooks/"+created.ID+"/deliveries", otherKey, nil); resp.StatusCode != 404 {
		t.Fatalf("other tenant sees deliveries: %d", resp.StatusCode)
	}

	// Test event creates a delivery row + job.
	resp, body = e.call(t, http.MethodPost, "/v1/webhooks/"+created.ID+"/test", key, nil)
	if resp.StatusCode != 202 {
		t.Fatalf("test: %d %s", resp.StatusCode, body)
	}
	_, body = e.call(t, http.MethodGet, "/v1/webhooks/"+created.ID+"/deliveries", key, nil)
	if !strings.Contains(string(body), `"event_type":"webhook.test"`) || !strings.Contains(string(body), `"status":"pending"`) {
		t.Fatalf("deliveries: %s", body)
	}
	var jobs int
	_ = e.pool.QueryRow(context.Background(), "SELECT count(*) FROM river_job WHERE kind='webhook_delivery'").Scan(&jobs)
	if jobs != 1 {
		t.Fatalf("webhook jobs %d", jobs)
	}

	// Deleting a video emits video.deleted only to subscribed endpoints (this one isn't).
	id := e.readyVideo(t, mustTenant(t, e, key))
	if r, _ := e.call(t, http.MethodDelete, "/v1/videos/"+id, key, nil); r.StatusCode != 204 {
		t.Fatal("delete video")
	}
	_ = e.pool.QueryRow(context.Background(), "SELECT count(*) FROM webhook_deliveries WHERE event_type='video.deleted'").Scan(&jobs)
	if jobs != 0 {
		t.Fatalf("unsubscribed endpoint got %d deleted events", jobs)
	}

	if r, _ := e.call(t, http.MethodDelete, "/v1/webhooks/"+created.ID, otherKey, nil); r.StatusCode != 404 {
		t.Fatal("other tenant deleted endpoint")
	}
	if r, _ := e.call(t, http.MethodDelete, "/v1/webhooks/"+created.ID, key, nil); r.StatusCode != 204 {
		t.Fatal("delete endpoint")
	}
}

// mustTenant resolves the tenant id behind an API key.
func mustTenant(t *testing.T, e *env, key string) string {
	t.Helper()
	var id string
	prefix := key[4:16]
	if err := e.pool.QueryRow(context.Background(), "SELECT tenant_id FROM api_keys WHERE prefix=$1", prefix).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

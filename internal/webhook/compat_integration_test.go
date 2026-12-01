package webhook_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/queue"
	"media-service/internal/video"
	"media-service/internal/webhook"
)

type recordingQueue struct {
	mu  sync.Mutex
	ids []string
}

func (r *recordingQueue) EnqueueWebhook(_ context.Context, _ pgx.Tx, id string, _ int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, id)
	return nil
}

// TestCompatStatusWebhook: media.update.status is sent to Kinescope-format endpoints on every
// change of the mapped status (contract §13), in both compat_strict_done modes (decision D2),
// never to native endpoints, and native events never reach compat endpoints.
func TestCompatStatusWebhook(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	q := db.New(pool)
	sealer, _ := webhook.NewSealer(bytes.Repeat([]byte{1}, 32))
	pub := &webhook.Publisher{Queue: &recordingQueue{}, MaxAttempts: 5}
	videos := video.NewService(pool, nil, pub, 1<<40)

	tn, _ := q.CreateTenant(ctx, db.CreateTenantParams{Name: "t", AllowedDomains: []string{}, MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
	sec, _ := sealer.Seal("whsec_x", tn.ID)
	pw, _ := sealer.SealBasicPassword("kinescope-pass", tn.ID)
	compat, err := q.CreateCompatWebhook(ctx, db.CreateCompatWebhookParams{TenantID: tn.ID, Url: "https://lms.example/h", SecretEnc: sec,
		Events: []string{webhook.CompatStatusEvent}, Name: "lms", BasicLogin: "kinescope", BasicPasswordEnc: pw})
	if err != nil {
		t.Fatal(err)
	}
	native, _ := q.CreateWebhookEndpoint(ctx, db.CreateWebhookEndpointParams{TenantID: tn.ID, Url: "https://lms.example/native",
		SecretEnc: sec, Events: webhook.EventTypes})

	statuses := func(ep string) []string {
		ds, _ := q.ListWebhookDeliveries(ctx, db.ListWebhookDeliveriesParams{EndpointID: ep, TenantID: tn.ID, Lim: 100})
		var out []string
		for i := len(ds) - 1; i >= 0; i-- { // oldest first
			var p webhook.CompatStatusPayload
			if err := json.Unmarshal(ds[i].Payload, &p); err != nil || p.Event != webhook.CompatStatusEvent {
				t.Fatalf("compat payload %s: %v", ds[i].Payload, err)
			}
			out = append(out, p.Data.Status)
		}
		return out
	}
	run := func(strict bool) []string {
		if _, err := q.SetTenantCompat(ctx, db.SetTenantCompatParams{ID: tn.ID, CompatStrictDone: strict}); err != nil {
			t.Fatal(err)
		}
		before := len(statuses(compat.ID))
		v, _ := videos.Create(ctx, tn.ID, "lesson", nil)
		steps := []func() error{
			func() error { _, err := videos.BeginUpload(ctx, tn.ID, v.ID, 10); return err },
			func() error { _, err := videos.CompleteUpload(ctx, v.ID, 10); return err },
			func() error { _, err := videos.StartProcessing(ctx, v.ID); return err },
			func() error { _, err := videos.Publish(ctx, v.ID, true); return err },
		}
		for _, s := range steps {
			if err := s(); err != nil {
				t.Fatal(err)
			}
		}
		afterPartial := statuses(compat.ID)[before:]
		if _, err := videos.Publish(ctx, v.ID, false); err != nil {
			t.Fatal(err)
		}
		all := statuses(compat.ID)[before:]
		if strict {
			if len(afterPartial) != 3 {
				t.Errorf("strict: 'done' sent before every quality was ready: %v", afterPartial)
			}
		} else if len(afterPartial) != 4 {
			t.Errorf("fast publish: 'done' not sent at the first playable quality: %v", afterPartial)
		}
		return all
	}
	want := []string{"uploading", "pre-processing", "processing", "done"}
	for _, strict := range []bool{false, true} {
		got := run(strict)
		if len(got) != len(want) {
			t.Fatalf("strict=%v: %v, want %v", strict, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("strict=%v: %v, want %v", strict, got, want)
			}
		}
	}
	// failure carries the reason
	v, _ := videos.Create(ctx, tn.ID, "broken", nil)
	if _, err := videos.Fail(ctx, v.ID, "ffprobe: no video stream"); err != nil {
		t.Fatal(err)
	}
	ds, _ := q.ListWebhookDeliveries(ctx, db.ListWebhookDeliveriesParams{EndpointID: compat.ID, TenantID: tn.ID, Lim: 1})
	var p webhook.CompatStatusPayload
	_ = json.Unmarshal(ds[0].Payload, &p)
	if p.Data.ID != v.ID || p.Data.Status != "error" || p.Data.Message != "ffprobe: no video stream" {
		t.Fatalf("error payload: %s", ds[0].Payload)
	}
	// the native endpoint got only native envelopes
	nds, _ := q.ListWebhookDeliveries(ctx, db.ListWebhookDeliveriesParams{EndpointID: native.ID, TenantID: tn.ID, Lim: 100})
	if len(nds) == 0 {
		t.Fatal("native endpoint got nothing")
	}
	for _, d := range nds {
		if d.EventType == webhook.CompatStatusEvent || d.EventType == video.EventStatusChanged {
			t.Fatalf("native endpoint got %s", d.EventType)
		}
	}
	for _, d := range ds {
		if d.EventType != webhook.CompatStatusEvent {
			t.Fatalf("compat endpoint got %s", d.EventType)
		}
	}
}

// TestCompatDeliveryBasicAuth: a compat delivery carries HTTP Basic auth with the sealed password
// plus our signature headers, and the body is the Kinescope payload (same JSON; jsonb storage
// normalises key order and spacing, as for native webhooks).
func TestCompatDeliveryBasicAuth(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	q := db.New(pool)
	sealer, _ := webhook.NewSealer(bytes.Repeat([]byte{1}, 32))
	var got struct {
		user, pass, sig, event string
		ok                     bool
		body                   []byte
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.user, got.pass, got.ok = r.BasicAuth()
		got.sig, got.event = r.Header.Get(webhook.HeaderSignature), r.Header.Get(webhook.HeaderEvent)
		got.body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	tn, _ := q.CreateTenant(ctx, db.CreateTenantParams{Name: "t", AllowedDomains: []string{}, MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
	secret := "whsec_test-secret"
	sec, _ := sealer.Seal(secret, tn.ID)
	pw, _ := sealer.SealBasicPassword("kinescope-pass", tn.ID)
	ep, _ := q.CreateCompatWebhook(ctx, db.CreateCompatWebhookParams{TenantID: tn.ID, Url: srv.URL + "/h", SecretEnc: sec,
		Events: []string{webhook.CompatStatusEvent}, Name: "lms", BasicLogin: "kinescope", BasicPasswordEnc: pw})
	payload := []byte(`{"event":"media.update.status","data":{"id":"0b9f6e0e-8c1a-4d55-9e1d-2a7c3f6b8d10","status":"done"}}`)
	d, err := q.CreateWebhookDelivery(ctx, db.CreateWebhookDeliveryParams{EndpointID: ep.ID, TenantID: tn.ID,
		EventID: "1b9f6e0e-8c1a-4d55-9e1d-2a7c3f6b8d10", EventType: webhook.CompatStatusEvent, Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	s := &webhook.Sender{Q: q, Sealer: sealer, Client: webhook.NewHTTPClient(2*time.Second, true), RetryBase: time.Second,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	job := &river.Job[queue.WebhookArgs]{JobRow: &rivertype.JobRow{ID: 1, Kind: "webhook_delivery", Attempt: 1, MaxAttempts: 5},
		Args: queue.WebhookArgs{DeliveryID: d.ID}}
	if err := s.Work(ctx, job); err != nil {
		t.Fatal(err)
	}
	if !got.ok || got.user != "kinescope" || got.pass != "kinescope-pass" {
		t.Fatalf("basic auth: %q %q %v", got.user, got.pass, got.ok)
	}
	var sent, want any
	_ = json.Unmarshal(got.body, &sent)
	_ = json.Unmarshal(payload, &want)
	sb, _ := json.Marshal(sent)
	wb, _ := json.Marshal(want)
	if !bytes.Equal(sb, wb) || got.event != webhook.CompatStatusEvent || got.sig == "" {
		t.Fatalf("body/headers: %s %q %q", got.body, got.event, got.sig)
	}
	// the stored delivery never contains the password
	stored, _ := q.GetWebhookDelivery(ctx, d.ID)
	if bytes.Contains(stored.Payload, []byte("kinescope-pass")) || stored.Status != webhook.StatusSucceeded {
		t.Fatalf("stored delivery: %+v", stored)
	}
}

package webhook_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"media-service/internal/db"
	"media-service/internal/dbtest"
	"media-service/internal/queue"
	"media-service/internal/video"
	"media-service/internal/webhook"
)

// receiver verifies signatures like a tenant would.
type receiver struct {
	mu       sync.Mutex
	secret   string
	verified []webhook.Envelope
	rejected int
}

func (rc *receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if err := webhook.Verify(rc.secret, r.Header.Get(webhook.HeaderSignature), r.Header.Get(webhook.HeaderTimestamp), body, time.Now(), 5*time.Minute); err != nil {
		rc.rejected++
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	var env webhook.Envelope
	_ = json.Unmarshal(body, &env)
	if r.Header.Get(webhook.HeaderEventID) != env.ID || r.Header.Get(webhook.HeaderEvent) != env.Type {
		rc.rejected++
		http.Error(w, "header mismatch", http.StatusBadRequest)
		return
	}
	rc.verified = append(rc.verified, env)
	w.WriteHeader(http.StatusNoContent)
}

func TestDeliveryWhenReceiverComesBackLater(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.New(t)
	q := db.New(pool)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sealer, _ := webhook.NewSealer(bytes.Repeat([]byte{1}, 32))

	rq := &queue.River{}
	pub := &webhook.Publisher{Queue: rq, MaxAttempts: 10}
	videos := video.NewService(pool, nil, pub, 1<<40)
	workers := river.NewWorkers()
	river.AddWorker(workers, &webhook.Sender{Q: q, Sealer: sealer, Client: webhook.NewHTTPClient(2*time.Second, true),
		RetryBase: 300 * time.Millisecond, Log: log})
	rc, err := queue.NewWorker(pool, log, workers, queue.WorkerConfig{TranscodeWorkers: 1, WebhookWorkers: 2, JobTimeout: time.Minute, RescueStuckJobsAfter: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	rq.Client = rc.Client

	tn, _ := q.CreateTenant(ctx, db.CreateTenantParams{Name: "t", AllowedDomains: []string{}, MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
	// Reserve a port, then close it: the receiver is "down".
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close()
	secret, _ := webhook.NewSecret()
	sealed, _ := sealer.Seal(secret, tn.ID)
	ep, err := q.CreateWebhookEndpoint(ctx, db.CreateWebhookEndpointParams{TenantID: tn.ID, Url: "http://" + addr + "/hook", SecretEnc: sealed, Events: webhook.EventTypes})
	if err != nil {
		t.Fatal(err)
	}
	// An endpoint of another tenant and one not subscribed must not receive anything.
	other, _ := q.CreateTenant(ctx, db.CreateTenantParams{Name: "o", AllowedDomains: []string{}, MaxUploadBytes: 1 << 30, MaxDurationSeconds: 3600, StorageQuotaBytes: 1 << 40})
	osealed, _ := sealer.Seal(secret, other.ID)
	_, _ = q.CreateWebhookEndpoint(ctx, db.CreateWebhookEndpointParams{TenantID: other.ID, Url: "http://" + addr + "/hook", SecretEnc: osealed, Events: webhook.EventTypes})
	_, _ = q.CreateWebhookEndpoint(ctx, db.CreateWebhookEndpointParams{TenantID: tn.ID, Url: "http://" + addr + "/other", SecretEnc: sealed, Events: []string{video.EventDeleted}})

	// Trigger video.failed through the service (event + job in the same transaction).
	v, _ := videos.Create(ctx, tn.ID, "lesson", nil)
	if _, err := videos.Fail(ctx, v.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := rc.Client.Start(sctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Client.StopAndCancel(context.Background()) }()

	delivery := func() db.WebhookDelivery {
		ds, _ := q.ListWebhookDeliveries(ctx, db.ListWebhookDeliveriesParams{EndpointID: ep.ID, TenantID: tn.ID, Lim: 10})
		if len(ds) != 1 {
			t.Fatalf("deliveries %d", len(ds))
		}
		return ds[0]
	}
	// Wait until at least two attempts failed while the receiver is down.
	deadline := time.Now().Add(20 * time.Second)
	for delivery().Attempts < 2 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	d := delivery()
	if d.Attempts < 2 || d.Status != webhook.StatusPending || d.LastError == nil {
		t.Fatalf("while down: %+v", d)
	}
	t.Logf("receiver down: attempts=%d last_error=%q", d.Attempts, *d.LastError)

	// Receiver comes up on the same address.
	rcv := &receiver{secret: secret}
	ln2, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: rcv, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln2) }()
	defer func() { _ = srv.Close() }()

	deadline = time.Now().Add(30 * time.Second)
	for delivery().Status != webhook.StatusSucceeded && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	d = delivery()
	if d.Status != webhook.StatusSucceeded || d.DeliveredAt == nil || *d.LastStatusCode != 204 {
		t.Fatalf("not delivered: %+v", d)
	}
	rcv.mu.Lock()
	defer rcv.mu.Unlock()
	if len(rcv.verified) != 1 || rcv.rejected != 0 {
		t.Fatalf("verified %d rejected %d", len(rcv.verified), rcv.rejected)
	}
	env := rcv.verified[0]
	data, _ := json.Marshal(env.Data)
	if env.Type != video.EventFailed || env.TenantID != tn.ID || !bytes.Contains(data, []byte(`"failure_reason":"boom"`)) {
		t.Fatalf("envelope %+v %s", env, data)
	}
	t.Logf("delivered after %d attempts", d.Attempts)
}

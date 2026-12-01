package webhook

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
	"media-service/internal/video"
)

// Event types a tenant can subscribe to.
var EventTypes = []string{video.EventReady, video.EventPartialReady, video.EventFailed, video.EventDeleted, video.EventTracksUpdated}

// EventTest is sent by POST /v1/webhooks/{id}/test.
const EventTest = "webhook.test"

// Enqueuer inserts the delivery job inside the caller's transaction.
type Enqueuer interface {
	EnqueueWebhook(ctx context.Context, tx pgx.Tx, deliveryID string, maxAttempts int) error
}

// VideoPayload is the video representation sent in events.
type VideoPayload struct {
	ID              string     `json:"id"`
	Title           string     `json:"title"`
	Status          string     `json:"status"`
	Partial         bool       `json:"partial"`
	FailureReason   *string    `json:"failure_reason,omitempty"`
	DurationSeconds *float64   `json:"duration_seconds,omitempty"`
	Width           *int32     `json:"width,omitempty"`
	Height          *int32     `json:"height,omitempty"`
	HasPoster       bool       `json:"has_poster"`
	ReadyAt         *time.Time `json:"ready_at,omitempty"`
	DeletedAt       *time.Time `json:"deleted_at,omitempty"`
}

// Envelope is the JSON body of every webhook.
type Envelope struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	CreatedAt time.Time `json:"created_at"`
	TenantID  string    `json:"tenant_id"`
	Data      any       `json:"data"`
}

// Publisher implements video.Events: for each subscribed endpoint it stores a delivery row
// and enqueues a delivery job in the transaction that caused the event.
type Publisher struct {
	Queue       Enqueuer
	MaxAttempts int
	Now         func() time.Time
}

var _ video.Events = (*Publisher)(nil)

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func (p *Publisher) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func payloadFor(v db.Video) map[string]any {
	return map[string]any{"video": VideoPayload{
		ID: v.ID, Title: v.Title, Status: v.Status, Partial: v.Partial, FailureReason: v.FailureReason,
		DurationSeconds: v.DurationSeconds, Width: v.Width, Height: v.Height, HasPoster: v.HasPoster,
		ReadyAt: v.ReadyAt, DeletedAt: v.DeletedAt,
	}}
}

// Publish implements video.Events.
func (p *Publisher) Publish(ctx context.Context, tx pgx.Tx, tenantID string, ev video.Event) error {
	q := db.New(tx)
	eps, err := q.ListEndpointsForEvent(ctx, db.ListEndpointsForEventParams{TenantID: tenantID, EventType: ev.Type})
	if err != nil {
		return fmt.Errorf("list endpoints: %w", err)
	}
	if len(eps) == 0 {
		return nil
	}
	data := payloadFor(ev.Video)
	for k, v := range ev.Data {
		if k != "video" {
			data[k] = v
		}
	}
	env := Envelope{ID: newUUID(), Type: ev.Type, CreatedAt: p.now().UTC(), TenantID: tenantID, Data: data}
	return p.deliver(ctx, tx, eps, env)
}

// PublishTest sends a webhook.test event to one endpoint.
func (p *Publisher) PublishTest(ctx context.Context, tx pgx.Tx, ep db.WebhookEndpoint) (string, error) {
	env := Envelope{ID: newUUID(), Type: EventTest, CreatedAt: p.now().UTC(), TenantID: ep.TenantID,
		Data: map[string]any{"message": "test event from media-service"}}
	ids, err := p.insert(ctx, tx, []db.WebhookEndpoint{ep}, env)
	if err != nil {
		return "", err
	}
	return ids[0], nil
}

func (p *Publisher) deliver(ctx context.Context, tx pgx.Tx, eps []db.WebhookEndpoint, env Envelope) error {
	_, err := p.insert(ctx, tx, eps, env)
	return err
}

func (p *Publisher) insert(ctx context.Context, tx pgx.Tx, eps []db.WebhookEndpoint, env Envelope) ([]string, error) {
	body, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("marshal event: %w", err)
	}
	q := db.New(tx)
	ids := make([]string, 0, len(eps))
	for _, ep := range eps {
		d, err := q.CreateWebhookDelivery(ctx, db.CreateWebhookDeliveryParams{
			EndpointID: ep.ID, TenantID: ep.TenantID, EventID: env.ID, EventType: env.Type, Payload: body,
		})
		if err != nil {
			return nil, fmt.Errorf("create delivery: %w", err)
		}
		if err := p.Queue.EnqueueWebhook(ctx, tx, d.ID, p.MaxAttempts); err != nil {
			return nil, err
		}
		ids = append(ids, d.ID)
	}
	return ids, nil
}

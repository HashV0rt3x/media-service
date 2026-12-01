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
	"media-service/internal/kinescopecompat/kstatus"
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
	if ev.Type == video.EventStatusChanged {
		return p.publishCompatStatus(ctx, tx, tenantID, ev)
	}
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
	return p.insertBody(ctx, tx, eps, env.ID, env.Type, body)
}

// insertBody stores one delivery per endpoint with body as the exact payload and enqueues it in tx.
func (p *Publisher) insertBody(ctx context.Context, tx pgx.Tx, eps []db.WebhookEndpoint, eventID, eventType string, body []byte) ([]string, error) {
	q := db.New(tx)
	ids := make([]string, 0, len(eps))
	for _, ep := range eps {
		d, err := q.CreateWebhookDelivery(ctx, db.CreateWebhookDeliveryParams{
			EndpointID: ep.ID, TenantID: ep.TenantID, EventID: eventID, EventType: eventType, Payload: body,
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

// CompatStatusEvent is the Kinescope-format status webhook (contract §13).
const CompatStatusEvent = "media.update.status"

// CompatStatusPayload is its JSON body: {"event": ..., "data": {"id", "status", "message"?}}.
type CompatStatusPayload struct {
	Event string           `json:"event"`
	Data  CompatStatusData `json:"data"`
}

// CompatStatusData is the "data" object of CompatStatusPayload.
type CompatStatusData struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

// publishCompatStatus sends media.update.status to the tenant's Kinescope-format endpoints when
// the mapped status changes (with the tenant's compat_strict_done setting, a ready-partial →
// ready transition is processing → done; without it, nothing changes and nothing is sent).
func (p *Publisher) publishCompatStatus(ctx context.Context, tx pgx.Tx, tenantID string, ev video.Event) error {
	q := db.New(tx)
	eps, err := q.ListCompatEndpointsForEvent(ctx, db.ListCompatEndpointsForEventParams{TenantID: tenantID, EventType: CompatStatusEvent})
	if err != nil {
		return fmt.Errorf("list compat endpoints: %w", err)
	}
	if len(eps) == 0 {
		return nil
	}
	t, err := q.GetTenant(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("tenant: %w", err)
	}
	v := ev.Video
	now := kstatus.Of(video.State{Status: video.Status(v.Status), Partial: v.Partial}, v.FailureReason, t.CompatStrictDone)
	body := CompatStatusPayload{Event: CompatStatusEvent, Data: CompatStatusData{ID: v.ID, Status: now}}
	if forced, ok := ev.Data[video.DataCompatStatus].(string); ok {
		// a replacement finished or failed: the video itself stays ready (contract §11.3)
		body.Data.Status = forced
		body.Data.Message, _ = ev.Data[video.DataCompatMessage].(string)
	} else {
		if prev, ok := ev.Data["previous"].(video.State); ok && kstatus.Of(prev, nil, t.CompatStrictDone) == now {
			return nil
		}
		if (now == kstatus.Error || now == kstatus.Aborted) && v.FailureReason != nil {
			body.Data.Message = *v.FailureReason
		}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}
	_, err = p.insertBody(ctx, tx, eps, newUUID(), CompatStatusEvent, b)
	return err
}

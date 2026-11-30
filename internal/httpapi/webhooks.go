package httpapi

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
	"media-service/internal/logx"
	"media-service/internal/webhook"
)

// maxEndpointsPerTenant bounds fan-out per event.
const maxEndpointsPerTenant = 10

type webhookJSON struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Events    []string  `json:"events"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	Secret    string    `json:"secret,omitempty"` // only in the creation response
}

func toWebhookJSON(e db.WebhookEndpoint) webhookJSON {
	return webhookJSON{ID: e.ID, URL: e.Url, Events: e.Events, Enabled: e.Enabled, CreatedAt: e.CreatedAt}
}

type createWebhookRequest struct {
	URL    string   `json:"url"`
	Events []string `json:"events"`
}

func (s *server) createWebhook(w http.ResponseWriter, r *http.Request) {
	var req createWebhookRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	u, err := webhook.ValidateURL(req.URL, s.cfg.WebhookAllowPrivate)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_url", err.Error())
		return
	}
	events := req.Events
	if len(events) == 0 {
		events = webhook.EventTypes
	}
	for _, e := range events {
		if !slices.Contains(webhook.EventTypes, e) {
			writeError(w, r, http.StatusBadRequest, "invalid_event", "unknown event type "+strconv.Quote(e))
			return
		}
	}
	p := principal(r)
	existing, err := s.q.ListWebhookEndpoints(r.Context(), p.TenantID)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	if len(existing) >= maxEndpointsPerTenant {
		writeError(w, r, http.StatusConflict, "limit_reached", "at most 10 webhook endpoints per tenant")
		return
	}
	secret, err := webhook.NewSecret()
	if err != nil {
		serviceError(w, r, err)
		return
	}
	sealed, err := s.sealer.Seal(secret, p.TenantID)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	ep, err := s.q.CreateWebhookEndpoint(r.Context(), db.CreateWebhookEndpointParams{
		TenantID: p.TenantID, Url: u.String(), SecretEnc: sealed, Events: slices.Compact(slices.Sorted(slices.Values(events))),
	})
	if err != nil {
		serviceError(w, r, err)
		return
	}
	logx.From(r.Context()).Info("webhook endpoint created", "endpoint_id", ep.ID, "host", u.Host)
	out := toWebhookJSON(ep)
	out.Secret = secret
	writeJSON(w, r, http.StatusCreated, out)
}

func (s *server) listWebhooks(w http.ResponseWriter, r *http.Request) {
	eps, err := s.q.ListWebhookEndpoints(r.Context(), principal(r).TenantID)
	if err != nil {
		serviceError(w, r, err)
		return
	}
	out := make([]webhookJSON, 0, len(eps))
	for _, e := range eps {
		out = append(out, toWebhookJSON(e))
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"data": out})
}

func (s *server) tenantEndpoint(w http.ResponseWriter, r *http.Request) (db.WebhookEndpoint, bool) {
	id := chi.URLParam(r, "id")
	if !validUUID(id) {
		writeError(w, r, http.StatusNotFound, "not_found", "webhook not found")
		return db.WebhookEndpoint{}, false
	}
	ep, err := s.q.GetTenantWebhookEndpoint(r.Context(), db.GetTenantWebhookEndpointParams{ID: id, TenantID: principal(r).TenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, http.StatusNotFound, "not_found", "webhook not found")
		return db.WebhookEndpoint{}, false
	}
	if err != nil {
		serviceError(w, r, err)
		return db.WebhookEndpoint{}, false
	}
	return ep, true
}

func (s *server) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	ep, ok := s.tenantEndpoint(w, r)
	if !ok {
		return
	}
	if _, err := s.q.DeleteWebhookEndpoint(r.Context(), db.DeleteWebhookEndpointParams{ID: ep.ID, TenantID: ep.TenantID}); err != nil {
		serviceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type deliveryJSON struct {
	ID             string     `json:"id"`
	EventID        string     `json:"event_id"`
	EventType      string     `json:"event_type"`
	Status         string     `json:"status"`
	Attempts       int32      `json:"attempts"`
	LastStatusCode *int32     `json:"last_status_code,omitempty"`
	LastError      *string    `json:"last_error,omitempty"`
	LastAttemptAt  *time.Time `json:"last_attempt_at,omitempty"`
	DeliveredAt    *time.Time `json:"delivered_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

func (s *server) listDeliveries(w http.ResponseWriter, r *http.Request) {
	ep, ok := s.tenantEndpoint(w, r)
	if !ok {
		return
	}
	ds, err := s.q.ListWebhookDeliveries(r.Context(), db.ListWebhookDeliveriesParams{EndpointID: ep.ID, TenantID: ep.TenantID, Lim: 100})
	if err != nil {
		serviceError(w, r, err)
		return
	}
	out := make([]deliveryJSON, 0, len(ds))
	for _, d := range ds {
		out = append(out, deliveryJSON{ID: d.ID, EventID: d.EventID, EventType: d.EventType, Status: d.Status, Attempts: d.Attempts,
			LastStatusCode: d.LastStatusCode, LastError: d.LastError, LastAttemptAt: d.LastAttemptAt, DeliveredAt: d.DeliveredAt, CreatedAt: d.CreatedAt})
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"data": out})
}

func (s *server) testWebhook(w http.ResponseWriter, r *http.Request) {
	ep, ok := s.tenantEndpoint(w, r)
	if !ok {
		return
	}
	var id string
	err := db.InTx(r.Context(), s.pool, func(tx pgx.Tx) error {
		var err error
		id, err = s.webhooks.PublishTest(r.Context(), tx, ep)
		return err
	})
	if err != nil {
		serviceError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusAccepted, map[string]string{"delivery_id": id})
}

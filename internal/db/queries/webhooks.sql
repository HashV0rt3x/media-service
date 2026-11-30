-- name: CreateWebhookEndpoint :one
INSERT INTO webhook_endpoints (tenant_id, url, secret_enc, events)
VALUES (@tenant_id, @url, @secret_enc, @events)
RETURNING *;

-- name: ListWebhookEndpoints :many
SELECT * FROM webhook_endpoints WHERE tenant_id = @tenant_id ORDER BY created_at;

-- name: GetWebhookEndpoint :one
SELECT * FROM webhook_endpoints WHERE id = @id;

-- name: GetTenantWebhookEndpoint :one
SELECT * FROM webhook_endpoints WHERE id = @id AND tenant_id = @tenant_id;

-- name: DeleteWebhookEndpoint :execrows
DELETE FROM webhook_endpoints WHERE id = @id AND tenant_id = @tenant_id;

-- name: ListEndpointsForEvent :many
SELECT * FROM webhook_endpoints
WHERE tenant_id = @tenant_id AND enabled AND @event_type::text = ANY (events);

-- name: CreateWebhookDelivery :one
INSERT INTO webhook_deliveries (endpoint_id, tenant_id, event_id, event_type, payload)
VALUES (@endpoint_id, @tenant_id, @event_id, @event_type, @payload)
RETURNING *;

-- name: GetWebhookDelivery :one
SELECT * FROM webhook_deliveries WHERE id = @id;

-- name: RecordDeliveryAttempt :one
UPDATE webhook_deliveries
SET attempts = attempts + 1,
    status = @status,
    last_status_code = sqlc.narg(last_status_code),
    last_error = sqlc.narg(last_error),
    last_attempt_at = now(),
    delivered_at = CASE WHEN @status::text = 'succeeded' THEN now() ELSE delivered_at END
WHERE id = @id
RETURNING *;

-- name: ListWebhookDeliveries :many
SELECT * FROM webhook_deliveries
WHERE endpoint_id = @endpoint_id AND tenant_id = @tenant_id
ORDER BY created_at DESC
LIMIT @lim;

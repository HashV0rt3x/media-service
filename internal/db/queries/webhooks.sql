-- name: CreateWebhookEndpoint :one
INSERT INTO webhook_endpoints (tenant_id, url, secret_enc, events)
VALUES (@tenant_id, @url, @secret_enc, @events)
RETURNING *;

-- name: ListWebhookEndpoints :many
SELECT * FROM webhook_endpoints WHERE tenant_id = @tenant_id AND format = 'native' ORDER BY created_at;

-- name: GetWebhookEndpoint :one
SELECT * FROM webhook_endpoints WHERE id = @id;

-- name: GetTenantWebhookEndpoint :one
SELECT * FROM webhook_endpoints WHERE id = @id AND tenant_id = @tenant_id AND format = 'native';

-- name: DeleteWebhookEndpoint :execrows
DELETE FROM webhook_endpoints WHERE id = @id AND tenant_id = @tenant_id AND format = 'native';

-- name: ListEndpointsForEvent :many
-- Native-format endpoints only; Kinescope-format ones get their own payloads (ListCompatEndpointsForEvent).
SELECT * FROM webhook_endpoints
WHERE tenant_id = @tenant_id AND enabled AND format = 'native' AND @event_type::text = ANY (events);

-- name: ListCompatEndpointsForEvent :many
SELECT * FROM webhook_endpoints
WHERE tenant_id = @tenant_id AND enabled AND format = 'compat' AND @event_type::text = ANY (events);

-- name: CreateCompatWebhook :one
INSERT INTO webhook_endpoints (tenant_id, url, secret_enc, events, format, name, basic_login, basic_password_enc)
VALUES (@tenant_id, @url, @secret_enc, @events, 'compat', @name, @basic_login, sqlc.narg(basic_password_enc))
RETURNING *;

-- name: UpdateCompatWebhook :one
UPDATE webhook_endpoints
SET url = @url, events = @events, name = @name, basic_login = @basic_login,
    basic_password_enc = sqlc.narg(basic_password_enc), updated_at = now()
WHERE id = @id AND tenant_id = @tenant_id AND format = 'compat'
RETURNING *;

-- name: GetCompatWebhook :one
SELECT * FROM webhook_endpoints WHERE id = @id AND tenant_id = @tenant_id AND format = 'compat';

-- name: ListCompatWebhooks :many
SELECT *, count(*) OVER ()::bigint AS total FROM webhook_endpoints
WHERE tenant_id = @tenant_id AND format = 'compat'
ORDER BY name, created_at, id
LIMIT @lim OFFSET @off;

-- name: DeleteCompatWebhook :execrows
DELETE FROM webhook_endpoints WHERE id = @id AND tenant_id = @tenant_id AND format = 'compat';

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

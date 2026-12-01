-- name: CreateAdmin :one
INSERT INTO admins (email, name, password_hash) VALUES (@email, @name, @password_hash) RETURNING *;

-- name: GetAdminByEmail :one
SELECT * FROM admins WHERE email = @email;

-- name: GetAdmin :one
SELECT * FROM admins WHERE id = @id;

-- name: ListAdmins :many
SELECT * FROM admins ORDER BY created_at;

-- name: RecordAdminLoginFailure :one
-- Increments the failure counter; locks the account for @lock_for once @max_failures is reached.
UPDATE admins
SET failed_logins = failed_logins + 1,
    locked_until = CASE WHEN failed_logins + 1 >= @max_failures::int
                        THEN now() + make_interval(secs => @lock_seconds::float8) ELSE locked_until END,
    updated_at = now()
WHERE id = @id
RETURNING *;

-- name: RecordAdminLoginSuccess :exec
UPDATE admins SET failed_logins = 0, locked_until = NULL, last_login_at = now(), updated_at = now() WHERE id = @id;

-- name: UnlockAdmin :execrows
UPDATE admins SET failed_logins = 0, locked_until = NULL, updated_at = now() WHERE email = @email;

-- name: SetAdminPassword :exec
UPDATE admins SET password_hash = @password_hash, updated_at = now() WHERE id = @id;

-- name: SetAdminTOTP :exec
UPDATE admins SET totp_secret_enc = sqlc.narg(totp_secret_enc), totp_enabled = @totp_enabled, totp_last_step = 0, updated_at = now()
WHERE id = @id;

-- name: UseAdminTOTPStep :execrows
-- Accepts a TOTP time step only once (replay protection).
UPDATE admins SET totp_last_step = @step, updated_at = now() WHERE id = @id AND totp_last_step < @step;

-- name: ResetAdminTOTPByEmail :execrows
UPDATE admins SET totp_secret_enc = NULL, totp_enabled = false, totp_last_step = 0, updated_at = now() WHERE email = @email;

-- name: CreateAdminSession :one
INSERT INTO admin_sessions (id, admin_id, csrf_token, mfa_pending, ip, user_agent, expires_at)
VALUES (@id, @admin_id, @csrf_token, @mfa_pending, @ip, @user_agent, @expires_at)
RETURNING *;

-- name: GetAdminSession :one
SELECT * FROM admin_sessions WHERE id = @id;

-- name: TouchAdminSession :exec
UPDATE admin_sessions SET last_seen_at = now() WHERE id = @id;

-- name: CompleteAdminSessionMFA :exec
UPDATE admin_sessions SET mfa_pending = false, last_seen_at = now() WHERE id = @id;

-- name: DeleteAdminSession :exec
DELETE FROM admin_sessions WHERE id = @id;

-- name: DeleteAdminSessionsForAdmin :exec
DELETE FROM admin_sessions WHERE admin_id = @admin_id;

-- name: DeleteExpiredAdminSessions :execrows
DELETE FROM admin_sessions WHERE expires_at < now() OR last_seen_at < @idle_before;

-- name: InsertAudit :exec
INSERT INTO admin_audit_log (admin_id, admin_email, action, target_type, target_id, details, success, ip)
VALUES (sqlc.narg(admin_id), @admin_email, @action, @target_type, @target_id, @details, @success, @ip);

-- name: ListAudit :many
SELECT * FROM admin_audit_log
WHERE (sqlc.narg(admin_email)::text IS NULL OR admin_email = sqlc.narg(admin_email))
  AND (sqlc.narg(action)::text IS NULL OR action = sqlc.narg(action))
  AND (sqlc.narg(since)::timestamptz IS NULL OR created_at >= sqlc.narg(since))
  AND (sqlc.narg(until)::timestamptz IS NULL OR created_at < sqlc.narg(until))
  AND (sqlc.narg(before_id)::bigint IS NULL OR id < sqlc.narg(before_id))
ORDER BY id DESC
LIMIT @lim;

-- name: ListAuditActions :many
SELECT DISTINCT action FROM admin_audit_log ORDER BY action;

-- name: AdminVideoStatusCounts :many
SELECT status, partial, count(*)::bigint AS n FROM videos WHERE deleted_at IS NULL GROUP BY 1, 2 ORDER BY 1, 2;

-- name: AdminRecentFailures :many
SELECT v.id, v.title, v.failure_reason, v.updated_at, t.name AS tenant_name
FROM videos v JOIN tenants t ON t.id = v.tenant_id
WHERE v.status = 'failed' AND v.updated_at >= @since
ORDER BY v.updated_at DESC
LIMIT 20;

-- name: AdminCountFailuresSince :one
SELECT count(*)::bigint FROM videos WHERE status = 'failed' AND updated_at >= @since;

-- name: AdminStorageTotals :one
SELECT
  (SELECT COALESCE(sum(source_size_bytes), 0) FROM videos WHERE deleted_at IS NULL AND source_purged_at IS NULL)::bigint AS source_bytes,
  (SELECT COALESCE(sum(r.size_bytes), 0) FROM renditions r JOIN videos v ON v.id = r.video_id
     WHERE v.deleted_at IS NULL AND r.status = 'ready')::bigint AS hls_bytes;

-- name: AdminTenantStats :many
SELECT t.*,
  (SELECT count(*) FROM videos v WHERE v.tenant_id = t.id AND v.deleted_at IS NULL)::bigint AS video_count,
  (SELECT COALESCE(sum(COALESCE(v.source_size_bytes, v.upload_size_bytes, 0)), 0) FROM videos v
     WHERE v.tenant_id = t.id AND v.deleted_at IS NULL AND v.status <> 'failed')::bigint AS used_bytes,
  (SELECT count(*) FROM api_keys k WHERE k.tenant_id = t.id AND k.revoked_at IS NULL)::bigint AS active_keys
FROM tenants t
ORDER BY t.name;

-- name: AdminSearchVideos :many
SELECT v.*, t.name AS tenant_name FROM videos v JOIN tenants t ON t.id = v.tenant_id
WHERE (sqlc.narg(tenant_id)::uuid IS NULL OR v.tenant_id = sqlc.narg(tenant_id))
  AND (sqlc.narg(status)::text IS NULL OR v.status = sqlc.narg(status))
  AND (sqlc.narg(since)::timestamptz IS NULL OR v.created_at >= sqlc.narg(since))
  AND (sqlc.narg(until)::timestamptz IS NULL OR v.created_at < sqlc.narg(until))
  AND (sqlc.narg(q)::text IS NULL OR v.title ILIKE '%' || sqlc.narg(q) || '%' OR v.id::text LIKE sqlc.narg(q) || '%')
  AND (@include_deleted::bool OR v.deleted_at IS NULL)
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (v.created_at, v.id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY v.created_at DESC, v.id DESC
LIMIT @lim;

-- name: AdminListAPIKeys :many
SELECT k.*, t.name AS tenant_name FROM api_keys k JOIN tenants t ON t.id = k.tenant_id
WHERE (sqlc.narg(tenant_id)::uuid IS NULL OR k.tenant_id = sqlc.narg(tenant_id))
ORDER BY k.revoked_at IS NOT NULL, k.created_at DESC;

-- name: AdminGetAPIKey :one
SELECT * FROM api_keys WHERE id = @id;

-- name: AdminListWebhookEndpoints :many
SELECT e.*, t.name AS tenant_name,
  (SELECT count(*) FROM webhook_deliveries d WHERE d.endpoint_id = e.id AND d.status = 'failed')::bigint AS failed_count,
  (SELECT count(*) FROM webhook_deliveries d WHERE d.endpoint_id = e.id AND d.status = 'pending')::bigint AS pending_count
FROM webhook_endpoints e JOIN tenants t ON t.id = e.tenant_id
WHERE (sqlc.narg(tenant_id)::uuid IS NULL OR e.tenant_id = sqlc.narg(tenant_id))
ORDER BY t.name, e.created_at;

-- name: AdminListDeliveries :many
SELECT * FROM webhook_deliveries WHERE endpoint_id = @endpoint_id ORDER BY created_at DESC LIMIT @lim;

-- name: CopyWebhookDelivery :one
-- Resend: a new delivery row with the same event (same event id, so receivers can dedupe).
INSERT INTO webhook_deliveries (endpoint_id, tenant_id, event_id, event_type, payload)
SELECT src.endpoint_id, src.tenant_id, src.event_id, src.event_type, src.payload
FROM webhook_deliveries AS src WHERE src.id = @source_id
RETURNING *;

-- name: UpdateTenantName :exec
UPDATE tenants SET name = @name, updated_at = now() WHERE id = @id;

-- name: SetAdminTheme :exec
UPDATE admins SET theme = @theme, updated_at = now() WHERE id = @id;

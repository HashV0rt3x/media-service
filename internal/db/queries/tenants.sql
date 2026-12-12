-- name: CreateTenant :one
INSERT INTO tenants (name, allowed_domains, max_upload_bytes, max_duration_seconds, storage_quota_bytes)
VALUES (@name, @allowed_domains, @max_upload_bytes, @max_duration_seconds, @storage_quota_bytes)
RETURNING *;

-- name: GetTenant :one
SELECT * FROM tenants WHERE id = @id;

-- name: ListTenants :many
SELECT * FROM tenants ORDER BY created_at;

-- name: UpdateTenantDomains :one
UPDATE tenants SET allowed_domains = @allowed_domains, updated_at = now() WHERE id = @id RETURNING *;

-- name: UpdateTenantLimits :one
UPDATE tenants
SET max_upload_bytes = @max_upload_bytes, max_duration_seconds = @max_duration_seconds,
    storage_quota_bytes = @storage_quota_bytes, updated_at = now()
WHERE id = @id RETURNING *;

-- name: TenantStorageUsed :one
-- Bytes counted against the quota: every live, non-failed video (declared size until the upload finishes).
SELECT COALESCE(SUM(COALESCE(source_size_bytes, upload_size_bytes, 0)), 0)::bigint AS used
FROM videos
WHERE tenant_id = @tenant_id AND deleted_at IS NULL AND status <> 'failed';

-- name: GetTenantForUpdate :one
SELECT * FROM tenants WHERE id = @id FOR UPDATE;

-- name: SetTenantBurnin :one
UPDATE tenants
SET burnin_logo_key = sqlc.narg(burnin_logo_key), burnin_position = @burnin_position,
    burnin_opacity = @burnin_opacity, burnin_scale = @burnin_scale, updated_at = now()
WHERE id = @id RETURNING *;

-- name: SetTenantHLSOriginLock :one
-- Phase 18: returns the value before the change, for the audit entry.
WITH old AS (SELECT o.id, o.hls_origin_lock FROM tenants o WHERE o.id = @id FOR UPDATE)
UPDATE tenants t SET hls_origin_lock = @hls_origin_lock, updated_at = now()
FROM old WHERE t.id = old.id
RETURNING old.hls_origin_lock AS previous;

-- name: TenantHLSOriginLock :one
SELECT hls_origin_lock FROM tenants WHERE id = @id;

-- name: LockedTenantIDs :many
-- Phase 18: tenants with the HLS origin lock on (usually none or a few).
SELECT id FROM tenants WHERE hls_origin_lock ORDER BY id;

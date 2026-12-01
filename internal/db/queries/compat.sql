-- Phase 14: data used by the Kinescope-compatible API (internal/kinescopecompat).

-- name: CreateCompatToken :one
INSERT INTO compat_tokens (tenant_id, name, token_hash, scopes, created_by)
VALUES (@tenant_id, @name, @token_hash, @scopes, @created_by)
RETURNING *;

-- name: GetCompatTokenByHash :one
-- Lookup by SHA-256 of the presented token (the token itself is never stored).
SELECT t.*, tn.name AS tenant_name FROM compat_tokens t JOIN tenants tn ON tn.id = t.tenant_id
WHERE t.token_hash = @token_hash;

-- name: TouchCompatToken :exec
UPDATE compat_tokens SET last_used_at = now()
WHERE id = @id AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');

-- name: GetCompatToken :one
SELECT * FROM compat_tokens WHERE id = @id;

-- name: ListCompatTokens :many
SELECT t.*, tn.name AS tenant_name FROM compat_tokens t JOIN tenants tn ON tn.id = t.tenant_id
WHERE sqlc.narg(tenant_id)::uuid IS NULL OR t.tenant_id = sqlc.narg(tenant_id)
ORDER BY t.revoked_at IS NOT NULL, t.created_at DESC;

-- name: RevokeCompatToken :execrows
UPDATE compat_tokens SET revoked_at = now() WHERE id = @id AND revoked_at IS NULL;

-- name: SetTenantCompat :one
UPDATE tenants SET compat_strict_done = @compat_strict_done, compat_stable_hls_link = @compat_stable_hls_link,
    updated_at = now()
WHERE id = @id RETURNING *;

-- name: AddVideoAlias :one
-- Fails with a unique violation when public_id is already any video's id or alias (all tenants).
INSERT INTO video_public_ids (public_id, tenant_id, video_id, kind, source)
VALUES (@public_id, @tenant_id, @video_id, 'alias', @source)
RETURNING *;

-- name: ResolveVideoPublicID :one
SELECT * FROM video_public_ids WHERE public_id = @public_id;

-- name: ListVideoAliases :many
SELECT * FROM video_public_ids WHERE video_id = @video_id AND kind = 'alias' ORDER BY created_at, public_id;

-- name: InsertAutoPoster :exec
-- The worker's poster at videos/<id>/poster.jpg; becomes active unless another poster already is.
INSERT INTO posters (tenant_id, video_id, source, status, active)
SELECT v.tenant_id, v.id, 'auto', 'done', NOT EXISTS (SELECT 1 FROM posters p WHERE p.video_id = v.id AND p.active)
FROM videos v
WHERE v.id = @video_id
  AND NOT EXISTS (SELECT 1 FROM posters p WHERE p.video_id = v.id AND p.source = 'auto');

-- name: CreateVideo :one
-- id: NULL = a new random id; a given id is used as is (importer, Phase 14).
INSERT INTO videos (id, tenant_id, title, upload_size_bytes, folder_id)
VALUES (COALESCE(sqlc.narg(id)::uuid, gen_random_uuid()), @tenant_id, @title, sqlc.narg(upload_size_bytes), sqlc.narg(folder_id))
RETURNING *;

-- name: GetVideo :one
SELECT * FROM videos WHERE id = @id;

-- name: GetVideoForUpdate :one
SELECT * FROM videos WHERE id = @id FOR UPDATE;

-- name: GetTenantVideo :one
SELECT * FROM videos WHERE id = @id AND tenant_id = @tenant_id AND deleted_at IS NULL;

-- name: ListTenantVideos :many
-- Keyset pagination, newest first. Pass the last row's (created_at, id) as the cursor.
SELECT * FROM videos
WHERE tenant_id = @tenant_id AND deleted_at IS NULL
  AND (sqlc.narg(cursor_created_at)::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg(cursor_created_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: UpdateVideoStatus :one
UPDATE videos
SET status = @status,
    partial = @partial,
    failure_reason = sqlc.narg(failure_reason),
    ready_at = CASE WHEN @status::text = 'ready' AND ready_at IS NULL THEN now() ELSE ready_at END,
    updated_at = now()
WHERE id = @id
RETURNING *;

-- name: SetVideoSourceSize :exec
UPDATE videos SET source_size_bytes = @source_size_bytes, updated_at = now() WHERE id = @id;

-- name: SetVideoSourceInfo :exec
UPDATE videos
SET duration_seconds = @duration_seconds, width = @width, height = @height,
    source_metadata = @source_metadata, updated_at = now()
WHERE id = @id;

-- name: SetVideoPoster :exec
UPDATE videos SET has_poster = true, updated_at = now() WHERE id = @id;

-- name: SoftDeleteVideo :one
UPDATE videos SET deleted_at = now(), updated_at = now()
WHERE id = @id AND tenant_id = @tenant_id AND deleted_at IS NULL
RETURNING *;

-- name: ListStaleUploads :many
-- Videos whose upload never finished within the allowed window.
SELECT * FROM videos
WHERE status IN ('created', 'uploading') AND deleted_at IS NULL AND created_at < @older_than
ORDER BY created_at
LIMIT 100;

-- name: SetVideoUploadSize :exec
UPDATE videos SET upload_size_bytes = @upload_size_bytes, updated_at = now() WHERE id = @id;

-- name: ListStuckUploads :many
-- Uploads still marked uploading although nothing happened for a while (finish hook may have failed).
SELECT * FROM videos
WHERE status = 'uploading' AND deleted_at IS NULL AND updated_at < @older_than
ORDER BY updated_at
LIMIT 100;

-- name: ListFailedUnpurged :many
SELECT * FROM videos
WHERE status = 'failed' AND source_purged_at IS NULL AND updated_at < @older_than
ORDER BY updated_at
LIMIT 100;

-- name: MarkSourcePurged :exec
UPDATE videos SET source_purged_at = now() WHERE id = @id;

-- name: MoveVideo :one
-- Phase 14 (compat "move"): the composite FK keeps the folder in the video's tenant.
UPDATE videos SET folder_id = sqlc.narg(folder_id), updated_at = now()
WHERE id = @id AND tenant_id = @tenant_id AND deleted_at IS NULL
RETURNING *;

-- name: UpdateVideoDetails :one
-- Phase 14: partial update of descriptive fields; NULL arguments keep the current value.
UPDATE videos SET
    title           = COALESCE(sqlc.narg(title), title),
    description     = COALESCE(sqlc.narg(description), description),
    subtitle        = COALESCE(sqlc.narg(subtitle), subtitle),
    tags            = COALESCE(sqlc.narg(tags)::text[], tags),
    privacy_type    = CASE WHEN @set_privacy::bool THEN sqlc.narg(privacy_type) ELSE privacy_type END,
    privacy_domains = COALESCE(sqlc.narg(privacy_domains)::text[], privacy_domains),
    updated_at      = now()
WHERE id = @id AND tenant_id = @tenant_id AND deleted_at IS NULL
RETURNING *;

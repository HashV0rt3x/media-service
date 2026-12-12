-- name: SetVideoSprites :execrows
-- Only for the version the sprites were made from: a replacement that finished meanwhile wins.
UPDATE videos SET sprite_version = @version, sprite_count = @count
WHERE id = @id AND version = @version AND deleted_at IS NULL;

-- name: VideosMissingSprites :many
-- Backfill: ready videos without sprites of their current version, in id order after a cursor
-- (re-running continues where an interrupted run stopped: done videos no longer match).
SELECT id, version FROM videos
WHERE status = 'ready' AND NOT partial AND deleted_at IS NULL
  AND (sprite_version IS NULL OR sprite_version <> version)
  AND id > @after::uuid
  AND (sqlc.narg(tenant_id)::uuid IS NULL OR tenant_id = sqlc.narg(tenant_id)::uuid)
ORDER BY id
LIMIT @lim;

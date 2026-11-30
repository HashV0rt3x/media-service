-- name: UpsertRendition :one
INSERT INTO renditions (video_id, name, width, height, bitrate_bps, codecs, status)
VALUES (@video_id, @name, @width, @height, @bitrate_bps, @codecs, @status)
ON CONFLICT (video_id, name) DO UPDATE
SET width = EXCLUDED.width, height = EXCLUDED.height, bitrate_bps = EXCLUDED.bitrate_bps,
    codecs = EXCLUDED.codecs, status = EXCLUDED.status, error = NULL, updated_at = now()
RETURNING *;

-- name: SetRenditionStatus :exec
UPDATE renditions
SET status = @status, size_bytes = sqlc.narg(size_bytes), error = sqlc.narg(error), updated_at = now()
WHERE video_id = @video_id AND name = @name;

-- name: ListRenditions :many
SELECT * FROM renditions WHERE video_id = @video_id ORDER BY height, width;

-- name: FinishRendition :exec
UPDATE renditions
SET status = 'ready', bitrate_bps = @bitrate_bps, codecs = @codecs, size_bytes = @size_bytes,
    error = NULL, updated_at = now()
WHERE video_id = @video_id AND name = @name;

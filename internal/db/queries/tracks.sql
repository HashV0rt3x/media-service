-- name: ListAudioTracks :many
-- Source streams in file order first, then uploaded languages in the order they were added.
SELECT * FROM audio_tracks WHERE video_id = $1 ORDER BY (source = 'upload'), stream_index, position, created_at, id;

-- name: GetAudioTrack :one
SELECT * FROM audio_tracks WHERE id = $1;

-- name: GetAudioTrackForUpdate :one
SELECT * FROM audio_tracks WHERE id = $1 FOR UPDATE;

-- name: CreateAudioTrack :one
INSERT INTO audio_tracks (tenant_id, video_id, language, label, source, stream_index, is_default, status,
                          upload_size_bytes, position)
VALUES (@tenant_id, @video_id, @language, @label, @source, sqlc.narg('stream_index'), @is_default, @status,
        sqlc.narg('upload_size_bytes'),
        COALESCE((SELECT max(position) + 1 FROM audio_tracks WHERE video_id = @video_id), 0))
RETURNING *;

-- name: UpdateAudioTrackMeta :one
UPDATE audio_tracks SET language = @language, label = @label, updated_at = now() WHERE id = @id RETURNING *;

-- name: SetAudioTrackStatus :exec
UPDATE audio_tracks SET status = @status, error = sqlc.narg('error'), updated_at = now() WHERE id = @id;

-- name: FinishAudioTrack :one
UPDATE audio_tracks
SET status = 'ready', error = NULL, dir = @dir, codecs = @codecs, bitrate_bps = @bitrate_bps,
    channels = @channels, size_bytes = @size_bytes, duration_seconds = @duration_seconds, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: ClearDefaultAudioTrack :exec
UPDATE audio_tracks SET is_default = false, updated_at = now() WHERE video_id = $1 AND is_default;

-- name: SetDefaultAudioTrack :exec
UPDATE audio_tracks SET is_default = true, updated_at = now() WHERE id = $1;

-- name: DeleteAudioTrack :exec
DELETE FROM audio_tracks WHERE id = $1;

-- name: ListSubtitleTracks :many
-- Player/menu order: position (set by the compat "reorder"), then the order they were added.
SELECT * FROM subtitle_tracks WHERE video_id = $1 ORDER BY position, created_at, id;

-- name: SetSubtitlePosition :execrows
UPDATE subtitle_tracks SET position = @position, updated_at = now() WHERE id = @id AND video_id = @video_id;

-- name: GetSubtitleTrack :one
SELECT * FROM subtitle_tracks WHERE id = $1;

-- name: CreateSubtitleTrack :one
INSERT INTO subtitle_tracks (tenant_id, video_id, language, label, source, stream_index, is_default, is_forced,
                             offset_ms, vtt, cue_count, original_format, original_encoding)
VALUES (@tenant_id, @video_id, @language, @label, @source, sqlc.narg('stream_index'), @is_default, @is_forced,
        @offset_ms, @vtt, @cue_count, @original_format, @original_encoding)
RETURNING *;

-- name: UpdateSubtitleMeta :one
UPDATE subtitle_tracks
SET language = @language, label = @label, offset_ms = @offset_ms, is_forced = @is_forced, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: ReplaceSubtitleContent :one
UPDATE subtitle_tracks
SET vtt = @vtt, cue_count = @cue_count, original_format = @original_format, original_encoding = @original_encoding,
    source = 'upload', stream_index = NULL, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: SetSubtitleDir :exec
UPDATE subtitle_tracks SET dir = sqlc.narg('dir'), updated_at = now() WHERE id = @id;

-- name: ClearDefaultSubtitleTrack :exec
UPDATE subtitle_tracks SET is_default = false, updated_at = now() WHERE video_id = $1 AND is_default;

-- name: SetDefaultSubtitleTrack :exec
UPDATE subtitle_tracks SET is_default = true, updated_at = now() WHERE id = $1;

-- name: DeleteSubtitleTrack :exec
DELETE FROM subtitle_tracks WHERE id = $1;

-- name: SetVideoAudioLayout :exec
UPDATE videos SET audio_layout = @audio_layout, updated_at = now() WHERE id = @id;

-- name: SetVideoIgnoredStreams :exec
UPDATE videos SET ignored_streams = @ignored_streams, updated_at = now() WHERE id = @id;

-- name: LockVideoTracks :one
-- Serialises track changes and master playlist writes of one video (transaction-scoped).
SELECT pg_advisory_xact_lock(hashtextextended('tracks:' || @video_id::text, 0))::text AS locked;

-- name: AddTrackGarbage :exec
INSERT INTO track_garbage (prefix, delete_after) VALUES (@prefix, @delete_after)
ON CONFLICT (prefix) DO UPDATE SET delete_after = EXCLUDED.delete_after;

-- name: ListDueTrackGarbage :many
SELECT prefix FROM track_garbage WHERE delete_after <= @now ORDER BY delete_after LIMIT @lim;

-- name: DeleteTrackGarbage :exec
DELETE FROM track_garbage WHERE prefix = $1;

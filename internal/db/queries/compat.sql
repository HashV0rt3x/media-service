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
    compat_tokenless_embed = @compat_tokenless_embed, updated_at = now()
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

-- name: CreatePoster :one
INSERT INTO posters (tenant_id, video_id, source, from_time) VALUES (@tenant_id, @video_id, @source, @from_time)
RETURNING *;

-- name: GetPoster :one
SELECT * FROM posters WHERE id = @id;

-- name: GetVideoPoster :one
SELECT * FROM posters WHERE id = @id AND video_id = @video_id;

-- name: ListVideoPosters :many
SELECT *, count(*) OVER ()::bigint AS total FROM posters WHERE video_id = @video_id
ORDER BY CASE WHEN @oldest_first::bool THEN created_at END ASC,
         CASE WHEN NOT @oldest_first::bool THEN created_at END DESC, id
LIMIT @lim OFFSET @off;

-- name: FinishPoster :exec
UPDATE posters SET status = 'done', storage_key = @storage_key, failure_reason = NULL, updated_at = now()
WHERE id = @id;

-- name: FailPoster :exec
UPDATE posters SET status = 'error', failure_reason = @failure_reason, updated_at = now() WHERE id = @id;

-- name: ClearActivePoster :exec
UPDATE posters SET active = false, updated_at = now() WHERE video_id = @video_id AND active;

-- name: ActivatePoster :one
UPDATE posters SET active = true, updated_at = now() WHERE id = @id AND status = 'done' RETURNING *;

-- name: DeletePoster :execrows
DELETE FROM posters WHERE id = @id AND video_id = @video_id;


-- name: CompatTenantFolders :many
-- The tenant's whole folder forest (small); projects and subtrees are computed in Go.
SELECT * FROM folders WHERE tenant_id = @tenant_id ORDER BY created_at, id;

-- name: CompatFolderStats :many
SELECT folder_id, count(*)::bigint AS items,
       COALESCE(sum(COALESCE(source_size_bytes, upload_size_bytes, 0)), 0)::bigint AS size
FROM videos WHERE tenant_id = @tenant_id AND deleted_at IS NULL
GROUP BY folder_id;

-- name: CompatVideosByIDs :many
SELECT * FROM videos WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- name: CompatRenditionsByVideos :many
SELECT * FROM renditions WHERE video_id = ANY(@ids::uuid[]) ORDER BY video_id, height, name;

-- name: CompatActivePostersByVideos :many
SELECT * FROM posters WHERE video_id = ANY(@ids::uuid[]) AND active;

-- name: CompatSubtitlesByVideos :many
SELECT * FROM subtitle_tracks WHERE video_id = ANY(@ids::uuid[]) ORDER BY video_id, position, created_at, id;

-- name: CompatAudioByVideos :many
SELECT * FROM audio_tracks WHERE video_id = ANY(@ids::uuid[])
ORDER BY video_id, (source = 'upload'), stream_index, position, created_at, id;

-- name: CompatAliasesByVideos :many
SELECT * FROM video_public_ids WHERE video_id = ANY(@ids::uuid[]) AND kind = 'alias' ORDER BY created_at, public_id;

-- name: CompatInheritPrivacyInFolders :execrows
-- Project "apply_to_videos": every video of the project inherits the project's privacy again.
UPDATE videos SET privacy_type = NULL, privacy_domains = '{}', updated_at = now()
WHERE tenant_id = @tenant_id AND folder_id = ANY(@folder_ids::uuid[]) AND deleted_at IS NULL;

-- name: CompatInheritPrivacyAtRoot :execrows
UPDATE videos SET privacy_type = NULL, privacy_domains = '{}', updated_at = now()
WHERE tenant_id = @tenant_id AND folder_id IS NULL AND deleted_at IS NULL;

-- name: ListPrivacyDomains :many
SELECT p.*, (SELECT count(*) FROM videos v WHERE v.tenant_id = p.tenant_id AND v.deleted_at IS NULL
             AND EXISTS (SELECT 1 FROM unnest(v.privacy_domains) d WHERE lower(d) = lower(p.domain)))::bigint AS media_count,
       count(*) OVER ()::bigint AS total
FROM privacy_domains p WHERE p.tenant_id = @tenant_id
ORDER BY p.created_at, p.id LIMIT @lim OFFSET @off;

-- name: GetPrivacyDomain :one
SELECT p.*, (SELECT count(*) FROM videos v WHERE v.tenant_id = p.tenant_id AND v.deleted_at IS NULL
             AND EXISTS (SELECT 1 FROM unnest(v.privacy_domains) d WHERE lower(d) = lower(p.domain)))::bigint AS media_count
FROM privacy_domains p WHERE p.id = @id AND p.tenant_id = @tenant_id;

-- name: RenamePrivacyDomain :exec
UPDATE privacy_domains SET domain = @domain, updated_at = now() WHERE id = @id AND tenant_id = @tenant_id;

-- name: SetPrivacyDomainCreatedBy :exec
UPDATE privacy_domains SET created_by = @created_by WHERE tenant_id = @tenant_id AND lower(domain) = lower(@domain) AND created_by = '';

-- name: DeletePrivacyDomainRow :exec
DELETE FROM privacy_domains WHERE id = @id AND tenant_id = @tenant_id;

-- name: CreateCompatUpload :one
INSERT INTO compat_uploads (tenant_id, video_id, size_bytes, replace, source_url, expires_at)
VALUES (@tenant_id, @video_id, sqlc.narg(size_bytes), @replace, sqlc.narg(source_url), @expires_at)
RETURNING *;

-- name: GetCompatUpload :one
SELECT * FROM compat_uploads WHERE id = @id;

-- name: CompleteCompatUpload :exec
UPDATE compat_uploads SET completed_at = now() WHERE id = @id;

-- name: StartReplacement :one
-- Returns no row when a replacement of this video is already running (409322).
INSERT INTO video_replacements (video_id, tenant_id, version)
VALUES (@video_id, @tenant_id, @version)
ON CONFLICT (video_id) DO NOTHING
RETURNING *;

-- name: GetReplacement :one
SELECT * FROM video_replacements WHERE video_id = @video_id;

-- name: SetReplacementStatus :exec
UPDATE video_replacements SET status = @status, updated_at = now() WHERE video_id = @video_id;

-- name: DeleteReplacement :exec
DELETE FROM video_replacements WHERE video_id = @video_id;

-- name: CountUploadedAudio :one
SELECT count(*)::bigint FROM audio_tracks WHERE video_id = @video_id AND source = 'upload';

-- name: CreatePosterFromURL :one
INSERT INTO posters (tenant_id, video_id, source, source_url) VALUES (@tenant_id, @video_id, 'url', @source_url)
RETURNING *;

-- name: DeleteRenditions :exec
DELETE FROM renditions WHERE video_id = @video_id;

-- name: InsertReadyRendition :exec
INSERT INTO renditions (video_id, name, width, height, bitrate_bps, codecs, status, size_bytes)
VALUES (@video_id, @name, @width, @height, @bitrate_bps, @codecs, 'ready', @size_bytes);

-- name: SwitchVideoVersion :one
-- The replacement is ready: the video now plays version @version (muxed audio).
UPDATE videos SET version = @version, audio_layout = 'muxed', duration_seconds = @duration_seconds,
    width = @width, height = @height, source_metadata = @source_metadata, updated_at = now()
WHERE id = @id RETURNING *;

-- name: DeleteStreamAudioTracks :many
DELETE FROM audio_tracks WHERE video_id = @video_id AND source = 'stream' RETURNING dir;

-- name: DropStaleReplacement :exec
-- A replacement whose upload never arrived (24 h) no longer blocks a new one.
DELETE FROM video_replacements WHERE video_id = @video_id AND status = 'uploading' AND updated_at < now() - interval '24 hours';

-- name: CreateImportRun :one
INSERT INTO import_runs (tenant_id, source, dry_run) VALUES (@tenant_id, @source, @dry_run) RETURNING *;

-- name: FinishImportRun :exec
UPDATE import_runs SET finished_at = now(), report = @report WHERE id = @id;

-- name: GetImportItem :one
SELECT * FROM import_items WHERE tenant_id = @tenant_id AND source = @source AND kind = @kind AND source_id = @source_id;

-- name: SetImportItem :exec
INSERT INTO import_items (tenant_id, source, kind, source_id, target_id, status, detail)
VALUES (@tenant_id, @source, @kind, @source_id, sqlc.narg(target_id), @status, @detail)
ON CONFLICT (tenant_id, source, kind, source_id) DO UPDATE
SET target_id = EXCLUDED.target_id, status = EXCLUDED.status, detail = EXCLUDED.detail, updated_at = now();

-- name: CreateImportedPoster :one
INSERT INTO posters (id, tenant_id, video_id, source, status, active, storage_key)
VALUES (@id, @tenant_id, @video_id, 'import', 'done', @active, @storage_key)
RETURNING *;

-- name: FolderOwner :one
SELECT tenant_id, kind FROM folders WHERE id = @id;

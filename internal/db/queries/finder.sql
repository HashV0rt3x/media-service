-- Phase 16: the Finder list on the Videos page. Folders come first (FinderFolders), then one
-- page of videos (FinderVideos, 200 at a time, offset paging) in the user's sort order.

-- name: FinderFolders :many
SELECT f.id, f.tenant_id, f.parent_id, f.name, f.updated_at,
  (SELECT count(*) FROM videos v WHERE v.folder_id = f.id AND v.deleted_at IS NULL)::bigint AS video_count,
  (SELECT count(*) FROM folders c WHERE c.parent_id = f.id)::bigint AS folder_count
FROM folders f
WHERE f.tenant_id = @tenant_id AND f.parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)
ORDER BY
  CASE WHEN @sort::text = 'modified' AND @dir::text = 'asc' THEN f.updated_at END ASC,
  CASE WHEN @sort::text = 'modified' AND @dir::text = 'desc' THEN f.updated_at END DESC,
  CASE WHEN @dir::text = 'desc' AND @sort::text = 'name' THEN lower(f.name) END DESC,
  lower(f.name), f.id;

-- name: FinderVideos :many
-- in_folder: one folder (folder_id NULL = the root) of one tenant; otherwise a search over the
-- filters. Languages: audio (ready) and subtitle tracks.
SELECT v.id, v.tenant_id, v.folder_id, v.title, v.status, v.partial, v.has_poster, v.duration_seconds, v.version,
       COALESCE(CASE WHEN v.sprite_version = v.version THEN v.sprite_count END, 0)::integer AS sprite_count,
  v.source_size_bytes, v.created_at, v.updated_at, v.deleted_at, t.name AS tenant_name, f.name AS folder_name,
  ARRAY(SELECT DISTINCT l FROM (
      SELECT a.language AS l FROM audio_tracks a WHERE a.video_id = v.id AND a.status = 'ready' AND a.language <> 'und'
      UNION SELECT s.language FROM subtitle_tracks s WHERE s.video_id = v.id AND s.language <> 'und') x ORDER BY l)::text[] AS languages
FROM videos v
JOIN tenants t ON t.id = v.tenant_id
LEFT JOIN folders f ON f.id = v.folder_id
WHERE (sqlc.narg(tenant_id)::uuid IS NULL OR v.tenant_id = sqlc.narg(tenant_id))
  AND (NOT @in_folder::bool OR v.folder_id IS NOT DISTINCT FROM sqlc.narg(folder_id))
  AND (sqlc.narg(status)::text IS NULL OR v.status = sqlc.narg(status))
  AND (sqlc.narg(since)::timestamptz IS NULL OR v.created_at >= sqlc.narg(since))
  AND (sqlc.narg(until)::timestamptz IS NULL OR v.created_at < sqlc.narg(until))
  AND (sqlc.narg(q)::text IS NULL OR v.title ILIKE '%' || sqlc.narg(q) || '%' OR v.id::text LIKE sqlc.narg(q) || '%')
  AND (@include_deleted::bool OR v.deleted_at IS NULL)
ORDER BY
  CASE WHEN @sort::text = 'name' AND @dir::text = 'asc' THEN lower(v.title) END ASC,
  CASE WHEN @sort::text = 'name' AND @dir::text = 'desc' THEN lower(v.title) END DESC,
  CASE WHEN @sort::text = 'duration' AND @dir::text = 'asc' THEN v.duration_seconds END ASC NULLS FIRST,
  CASE WHEN @sort::text = 'duration' AND @dir::text = 'desc' THEN v.duration_seconds END DESC NULLS LAST,
  CASE WHEN @sort::text = 'size' AND @dir::text = 'asc' THEN v.source_size_bytes END ASC NULLS FIRST,
  CASE WHEN @sort::text = 'size' AND @dir::text = 'desc' THEN v.source_size_bytes END DESC NULLS LAST,
  CASE WHEN @sort::text = 'status' AND @dir::text = 'asc' THEN v.status END ASC,
  CASE WHEN @sort::text = 'status' AND @dir::text = 'desc' THEN v.status END DESC,
  CASE WHEN @sort::text = 'modified' AND @dir::text = 'asc' THEN v.updated_at END ASC,
  CASE WHEN @sort::text = 'modified' AND @dir::text = 'desc' THEN v.updated_at END DESC,
  lower(v.title), v.id
LIMIT @lim OFFSET @off;

-- name: FolderTenant :one
SELECT tenant_id FROM folders WHERE id = @id;

-- name: FolderMosaics :many
-- Phase 17: up to four poster videos per folder (its own ready videos with a poster, by title)
-- for the 2x2 mosaic of folder cards in the grid and gallery views.
SELECT f.id::uuid AS folder_id, p.id AS video_id
FROM unnest(@folder_ids::uuid[]) AS f(id)
CROSS JOIN LATERAL (
  SELECT v.id FROM videos v
  WHERE v.tenant_id = @tenant_id AND v.folder_id = f.id AND v.deleted_at IS NULL AND v.status = 'ready' AND v.has_poster
  ORDER BY v.title, v.id -- the order of videos_folder_idx: stops after four
  LIMIT 4) p
ORDER BY f.id;

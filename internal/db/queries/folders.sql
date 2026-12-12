-- name: CreateFolder :one
INSERT INTO folders (tenant_id, parent_id, name) VALUES (@tenant_id, sqlc.narg(parent_id), @name)
RETURNING *;

-- name: EnsureFolder :one
-- Get-or-create a child folder by name (case-insensitive), race-free.
WITH ins AS (
  INSERT INTO folders (tenant_id, parent_id, name) VALUES (@tenant_id, sqlc.narg(parent_id), @name)
  ON CONFLICT (tenant_id, parent_id, lower(name)) DO NOTHING
  RETURNING id
)
SELECT id FROM ins
UNION ALL
SELECT f.id FROM folders f
WHERE f.tenant_id = @tenant_id AND f.parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id) AND lower(f.name) = lower(@name)
LIMIT 1;

-- name: GetFolder :one
SELECT * FROM folders WHERE id = @id;

-- name: ListChildFolders :many
SELECT f.*,
  (SELECT count(*) FROM videos v WHERE v.folder_id = f.id AND v.deleted_at IS NULL)::bigint AS video_count,
  (SELECT count(*) FROM folders c WHERE c.parent_id = f.id)::bigint AS folder_count
FROM folders f
WHERE f.tenant_id = @tenant_id AND f.parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)
ORDER BY lower(f.name);

-- name: FolderAncestors :many
-- The folder and its ancestors, root first (breadcrumbs, depth).
WITH RECURSIVE up AS (
  SELECT f.id, f.parent_id, f.name, 0 AS lvl FROM folders f WHERE f.id = @id
  UNION ALL
  SELECT p.id, p.parent_id, p.name, up.lvl + 1 FROM folders p JOIN up ON p.id = up.parent_id
)
SELECT id, name FROM up ORDER BY lvl DESC;

-- name: FolderSubtree :many
-- The folder and all its descendants with their depth below it.
WITH RECURSIVE down AS (
  SELECT f.id, 0 AS depth FROM folders f WHERE f.id = @id
  UNION ALL
  SELECT c.id, down.depth + 1 FROM folders c JOIN down ON c.parent_id = down.id
)
SELECT id, depth::int AS depth FROM down;

-- name: FolderPaths :many
-- Every folder of a tenant with its full path (destination pickers).
WITH RECURSIVE tree AS (
  SELECT f.id, f.name::text AS path, 1 AS depth FROM folders f WHERE f.tenant_id = @tenant_id AND f.parent_id IS NULL
  UNION ALL
  SELECT c.id, tree.path || ' / ' || c.name, tree.depth + 1 FROM folders c JOIN tree ON c.parent_id = tree.id
)
SELECT id, path::text AS path, depth::int AS depth FROM tree ORDER BY lower(path) LIMIT 5000;

-- name: RenameFolder :exec
UPDATE folders SET name = @name, updated_at = now() WHERE id = @id;

-- name: MoveFolder :exec
UPDATE folders SET parent_id = sqlc.narg(parent_id), updated_at = now() WHERE id = @id;

-- name: DeleteFolder :exec
DELETE FROM folders WHERE id = @id;

-- name: VideosInFolders :many
SELECT id FROM videos WHERE folder_id = ANY(@folder_ids::uuid[]) AND deleted_at IS NULL;

-- name: FindAdoptableUpload :one
-- A video the same admin created for this upload (same folder, title and size) during the last
-- day whose upload never started: the browser was reloaded while the create request was in
-- flight, so it never learned the id. Adopting it avoids a false duplicate and an orphan.
SELECT v.id FROM videos v
WHERE v.tenant_id = @tenant_id AND v.folder_id IS NOT DISTINCT FROM sqlc.narg(folder_id) AND v.title = @title
  AND v.status = 'created' AND v.upload_size_bytes = @size::bigint AND v.deleted_at IS NULL
  AND v.created_at > now() - interval '24 hours'
  AND EXISTS (SELECT 1 FROM admin_audit_log a WHERE a.action = 'video.upload.create' AND a.target_id = v.id::text
              AND a.admin_id = @admin_id AND a.success)
ORDER BY v.created_at DESC
LIMIT 1;

-- name: FindVideosByTitle :many
-- Non-deleted videos with exactly this title in one folder (NULL = root), for duplicates.
SELECT id FROM videos
WHERE tenant_id = @tenant_id AND folder_id IS NOT DISTINCT FROM sqlc.narg(folder_id) AND title = @title AND deleted_at IS NULL;

-- name: TitlesLike :many
SELECT title FROM videos
WHERE tenant_id = @tenant_id AND folder_id IS NOT DISTINCT FROM sqlc.narg(folder_id) AND deleted_at IS NULL
  AND starts_with(title, @prefix::text);

-- name: CreateFolderOfKind :one
-- Phase 14: projects (D1) are root folders with kind = 'project' and privacy settings.
INSERT INTO folders (id, tenant_id, parent_id, name, kind, privacy_type, privacy_domains)
VALUES (COALESCE(sqlc.narg(id)::uuid, gen_random_uuid()), @tenant_id, sqlc.narg(parent_id), @name, @kind, @privacy_type, @privacy_domains)
RETURNING *;

-- name: SetProjectPrivacy :one
UPDATE folders SET privacy_type = @privacy_type, privacy_domains = @privacy_domains, updated_at = now()
WHERE id = @id AND kind = 'project' RETURNING *;

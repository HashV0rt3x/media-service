-- +goose Up
-- Phase 12 Part 3: nested folders per tenant. The composite keys make cross-tenant links
-- impossible in the database: a folder's parent and a video's folder must belong to the same
-- tenant.
CREATE TABLE folders (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    parent_id  uuid,
    name       text        NOT NULL CHECK (length(name) BETWEEN 1 AND 255 AND name = btrim(name)
                                            AND name NOT IN ('.', '..') AND name !~ '[/\\[:cntrl:]]'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, parent_id) REFERENCES folders (tenant_id, id) ON DELETE CASCADE,
    CHECK (parent_id IS NULL OR parent_id <> id)
);
-- Names are unique per parent (case-insensitive); the root is one parent too.
CREATE UNIQUE INDEX folders_name_uniq ON folders (tenant_id, parent_id, lower(name)) NULLS NOT DISTINCT;

ALTER TABLE videos
    ADD COLUMN folder_id uuid,
    ADD CONSTRAINT videos_folder_fk FOREIGN KEY (tenant_id, folder_id)
        REFERENCES folders (tenant_id, id) ON DELETE SET NULL (folder_id);
CREATE INDEX videos_folder_idx ON videos (tenant_id, folder_id, title) WHERE deleted_at IS NULL;

-- +goose Down
DROP INDEX videos_folder_idx;
ALTER TABLE videos DROP CONSTRAINT videos_folder_fk, DROP COLUMN folder_id;
DROP TABLE folders;

-- +goose Up
-- Phase 14 Part 6: state of `mediactl import kinescope` (resumable, idempotent).

CREATE TABLE import_runs (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    source      text        NOT NULL CHECK (source IN ('kinescope')),
    dry_run     boolean     NOT NULL,
    started_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    report      jsonb
);
CREATE INDEX import_runs_tenant_idx ON import_runs (tenant_id, started_at DESC);

-- One row per source object; a finished item is never imported twice.
CREATE TABLE import_items (
    tenant_id  uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    source     text        NOT NULL CHECK (source IN ('kinescope')),
    kind       text        NOT NULL CHECK (kind IN ('project', 'folder', 'video', 'subtitle', 'poster')),
    source_id  text        NOT NULL CHECK (length(source_id) BETWEEN 1 AND 100),
    target_id  uuid,
    status     text        NOT NULL CHECK (status IN ('done', 'failed', 'not_downloadable')),
    detail     text        NOT NULL DEFAULT '' CHECK (length(detail) <= 2000),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, source, kind, source_id)
);

-- +goose Down
DROP TABLE import_items;
DROP TABLE import_runs;

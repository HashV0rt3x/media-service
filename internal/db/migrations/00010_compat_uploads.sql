-- +goose Up
-- Phase 14 Part 4: the Kinescope-compatible uploader (contract §11). Additive only.

-- One row per /v2/init or /v2/video upload. The id is the capability in the returned endpoint
-- (https://<uploader>/v2/upload/<id>, used without a token): random, single video, expires.
CREATE TABLE compat_uploads (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid        NOT NULL,
    video_id     uuid        NOT NULL,
    size_bytes   bigint      CHECK (size_bytes > 0),
    replace      boolean     NOT NULL DEFAULT false,
    source_url   text        CHECK (length(source_url) <= 2048),
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    completed_at timestamptz,
    FOREIGN KEY (tenant_id, video_id) REFERENCES videos (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX compat_uploads_video_idx ON compat_uploads (video_id);

-- A replacement of a video's file in progress (X-Replace-Video-ID, contract §11.3). At most one
-- per video (409322 otherwise). The new version is encoded into v<version>/ directories while the
-- current one keeps playing; the row is removed when the switch is made or the attempt fails.
CREATE TABLE video_replacements (
    video_id   uuid PRIMARY KEY,
    tenant_id  uuid        NOT NULL,
    version    integer     NOT NULL CHECK (version > 0),
    status     text        NOT NULL DEFAULT 'uploading' CHECK (status IN ('uploading', 'processing')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, video_id) REFERENCES videos (tenant_id, id) ON DELETE CASCADE
);

-- Poster images fetched from a URL (/v2/poster, X-Poster-URL).
ALTER TABLE posters
    ADD COLUMN source_url text CHECK (length(source_url) <= 2048),
    ADD CONSTRAINT posters_url_source CHECK ((source = 'url') = (source_url IS NOT NULL));

-- +goose Down
ALTER TABLE posters DROP CONSTRAINT posters_url_source, DROP COLUMN source_url;
DROP TABLE video_replacements;
DROP TABLE compat_uploads;

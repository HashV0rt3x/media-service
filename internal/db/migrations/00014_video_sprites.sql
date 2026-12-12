-- +goose Up
-- Phase 17: frame sprites for hover previews. The worker writes one JPEG sheet of up to 100
-- 160x90 frames plus a WebVTT index under videos/<id>/sprites/<version>/ and records here which
-- version they belong to and how many frames the sheet holds. sprite_version <> version (a
-- replaced file) or NULL means "no current sprites": the UI shows none and the backfill picks the
-- video up again.
ALTER TABLE videos
    ADD COLUMN sprite_version integer CHECK (sprite_version >= 0),
    ADD COLUMN sprite_count   integer CHECK (sprite_count BETWEEN 1 AND 100),
    ADD CONSTRAINT videos_sprites_together CHECK ((sprite_version IS NULL) = (sprite_count IS NULL));

-- +goose Down
ALTER TABLE videos
    DROP CONSTRAINT videos_sprites_together,
    DROP COLUMN sprite_count,
    DROP COLUMN sprite_version;

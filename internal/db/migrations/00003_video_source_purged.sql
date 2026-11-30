-- +goose Up
-- Set when the source upload of a failed video has been deleted by the maintenance job.
ALTER TABLE videos ADD COLUMN source_purged_at timestamptz;
CREATE INDEX videos_failed_unpurged_idx ON videos (updated_at) WHERE status = 'failed' AND source_purged_at IS NULL;

-- +goose Down
DROP INDEX videos_failed_unpurged_idx;
ALTER TABLE videos DROP COLUMN source_purged_at;

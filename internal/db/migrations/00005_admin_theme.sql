-- +goose Up
-- Per-user UI theme of the admin panel (Phase 12): 'system' follows prefers-color-scheme.
ALTER TABLE admins ADD COLUMN theme text NOT NULL DEFAULT 'system' CHECK (theme IN ('system', 'light', 'dark'));

-- +goose Down
ALTER TABLE admins DROP COLUMN theme;

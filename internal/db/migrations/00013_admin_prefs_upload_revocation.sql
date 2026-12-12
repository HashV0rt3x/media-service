-- +goose Up
-- Phase 16: per-user UI preferences (allowlisted keys, validated in Go, size-capped here too) and
-- revocation of admin-issued upload tokens. An upload token issued to an admin-panel user carries
-- the user's id and its issue time; it is rejected when it was issued at or before
-- upload_tokens_valid_after (bumped on logout, disable and downgrade to a role without upload).
ALTER TABLE admins
    ADD COLUMN ui_prefs jsonb NOT NULL DEFAULT '{}'
        CHECK (jsonb_typeof(ui_prefs) = 'object' AND octet_length(ui_prefs::text) <= 16384),
    ADD COLUMN upload_tokens_valid_after timestamptz;

-- +goose Down
ALTER TABLE admins
    DROP COLUMN upload_tokens_valid_after,
    DROP COLUMN ui_prefs;

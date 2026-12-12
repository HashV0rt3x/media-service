-- +goose Up
-- Phase 18 (ADR 0018): per-tenant HLS origin lock. When on, our player pages get "locked" links
-- (nginx serves them only to requests from the player's own origin, by Fetch Metadata) and API
-- keys can ask for "app" links. Off by default; only a platform admin changes it (audited).
ALTER TABLE tenants ADD COLUMN hls_origin_lock boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE tenants DROP COLUMN hls_origin_lock;

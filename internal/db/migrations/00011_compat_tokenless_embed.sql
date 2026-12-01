-- +goose Up
-- Phase 14 Part 5 (decision D7): token-less player pages on the compatibility player host,
-- per tenant, off by default; only a platform admin can change it (audited).
ALTER TABLE tenants ADD COLUMN compat_tokenless_embed boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE tenants DROP COLUMN compat_tokenless_embed;

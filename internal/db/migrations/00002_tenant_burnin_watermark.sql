-- +goose Up
-- Optional logo burned into every rendition of the tenant's videos (see ADR 0005).
ALTER TABLE tenants
    ADD COLUMN burnin_logo_key text,
    ADD COLUMN burnin_position text NOT NULL DEFAULT 'top-right'
        CHECK (burnin_position IN ('top-left', 'top-right', 'bottom-left', 'bottom-right')),
    ADD COLUMN burnin_opacity real NOT NULL DEFAULT 0.6 CHECK (burnin_opacity > 0 AND burnin_opacity <= 1),
    ADD COLUMN burnin_scale real NOT NULL DEFAULT 0.12 CHECK (burnin_scale >= 0.02 AND burnin_scale <= 0.5);

-- +goose Down
ALTER TABLE tenants
    DROP COLUMN burnin_logo_key,
    DROP COLUMN burnin_position,
    DROP COLUMN burnin_opacity,
    DROP COLUMN burnin_scale;

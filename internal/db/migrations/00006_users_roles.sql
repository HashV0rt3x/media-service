-- +goose Up
-- Phase 12 Part 2: every admin-panel account is a user with a role. platform_admin has no tenant;
-- every other role belongs to exactly one tenant (enforced here, not only in Go).
ALTER TABLE admins
    ADD COLUMN role text NOT NULL DEFAULT 'platform_admin'
        CHECK (role IN ('platform_admin', 'tenant_admin', 'tenant_editor', 'tenant_viewer')),
    ADD COLUMN tenant_id uuid REFERENCES tenants (id) ON DELETE RESTRICT,
    ADD COLUMN require_2fa boolean NOT NULL DEFAULT false,   -- invited users must enrol TOTP
    ADD COLUMN invited_by uuid REFERENCES admins (id) ON DELETE SET NULL,
    ALTER COLUMN password_hash DROP NOT NULL,               -- NULL = invite not accepted yet
    ADD CONSTRAINT admins_role_tenant CHECK ((role = 'platform_admin') = (tenant_id IS NULL));
ALTER TABLE admins ALTER COLUMN role DROP DEFAULT;       -- existing accounts became platform_admin
CREATE INDEX admins_tenant_idx ON admins (tenant_id);

-- Single-use invite links. Only the SHA-256 of the token is stored.
CREATE TABLE admin_invites (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    admin_id   uuid        NOT NULL REFERENCES admins (id) ON DELETE CASCADE,
    token_hash text        NOT NULL UNIQUE,
    created_by uuid REFERENCES admins (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    used_at    timestamptz
);
CREATE INDEX admin_invites_admin_idx ON admin_invites (admin_id);

-- The tenant an audited action concerns (NULL = platform-wide). No FK: the log outlives tenants.
ALTER TABLE admin_audit_log ADD COLUMN tenant_id uuid;
CREATE INDEX admin_audit_tenant_idx ON admin_audit_log (tenant_id, id DESC);

-- +goose Down
DROP INDEX admin_audit_tenant_idx;
ALTER TABLE admin_audit_log DROP COLUMN tenant_id;
DROP TABLE admin_invites;
DROP INDEX admins_tenant_idx;
DELETE FROM admins WHERE password_hash IS NULL;
ALTER TABLE admins
    DROP CONSTRAINT admins_role_tenant,
    ALTER COLUMN password_hash SET NOT NULL,
    DROP COLUMN invited_by,
    DROP COLUMN require_2fa,
    DROP COLUMN tenant_id,
    DROP COLUMN role;

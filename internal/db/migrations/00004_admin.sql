-- +goose Up
CREATE TABLE admins (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email            text        NOT NULL UNIQUE CHECK (email = lower(email) AND length(email) BETWEEN 3 AND 254),
    name             text        NOT NULL DEFAULT '',
    password_hash    text        NOT NULL,              -- argon2id PHC string
    totp_secret_enc  bytea,                             -- AES-GCM sealed, NULL = no 2FA
    totp_enabled     boolean     NOT NULL DEFAULT false,
    totp_last_step   bigint      NOT NULL DEFAULT 0,    -- replay protection
    failed_logins    integer     NOT NULL DEFAULT 0,
    locked_until     timestamptz,
    last_login_at    timestamptz,
    disabled_at      timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE admin_sessions (
    id           text PRIMARY KEY,                     -- hex SHA-256 of the cookie token
    admin_id     uuid        NOT NULL REFERENCES admins (id) ON DELETE CASCADE,
    csrf_token   text        NOT NULL,
    mfa_pending  boolean     NOT NULL DEFAULT false,   -- password ok, TOTP not yet verified
    ip           text        NOT NULL DEFAULT '',
    user_agent   text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL                  -- absolute lifetime
);
CREATE INDEX admin_sessions_admin_idx ON admin_sessions (admin_id);

CREATE TABLE admin_audit_log (
    id          bigserial PRIMARY KEY,
    admin_id    uuid REFERENCES admins (id) ON DELETE SET NULL,
    admin_email text        NOT NULL DEFAULT '',
    action      text        NOT NULL,
    target_type text        NOT NULL DEFAULT '',
    target_id   text        NOT NULL DEFAULT '',
    details     jsonb       NOT NULL DEFAULT '{}',
    success     boolean     NOT NULL DEFAULT true,
    ip          text        NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX admin_audit_created_idx ON admin_audit_log (created_at DESC);
CREATE INDEX admin_audit_action_idx ON admin_audit_log (action, created_at DESC);

-- +goose Down
DROP TABLE admin_audit_log;
DROP TABLE admin_sessions;
DROP TABLE admins;

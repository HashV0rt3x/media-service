-- +goose Up
CREATE TABLE tenants (
    id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name                 text        NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    -- Hostnames allowed to embed the player (CSP frame-ancestors), e.g. 'myrobo.uz', '*.myrobo.uz'.
    allowed_domains      text[]      NOT NULL DEFAULT '{}',
    max_upload_bytes     bigint      NOT NULL DEFAULT 5368709120 CHECK (max_upload_bytes > 0),
    max_duration_seconds integer     NOT NULL DEFAULT 14400 CHECK (max_duration_seconds > 0),
    storage_quota_bytes  bigint      NOT NULL DEFAULT 1099511627776 CHECK (storage_quota_bytes > 0),
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE api_keys (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    name         text        NOT NULL DEFAULT '',
    -- Public, random lookup prefix embedded in the key; the secret part is only stored hashed.
    prefix       text        NOT NULL UNIQUE,
    key_hash     bytea       NOT NULL CHECK (length(key_hash) = 32),
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    revoked_at   timestamptz
);
CREATE INDEX api_keys_tenant_idx ON api_keys (tenant_id);

CREATE TABLE videos (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id         uuid        NOT NULL REFERENCES tenants (id) ON DELETE RESTRICT,
    title             text        NOT NULL DEFAULT '' CHECK (length(title) <= 500),
    status            text        NOT NULL DEFAULT 'created'
                      CHECK (status IN ('created', 'uploading', 'uploaded', 'processing', 'ready', 'failed')),
    partial           boolean     NOT NULL DEFAULT false,
    failure_reason    text,
    upload_size_bytes bigint      CHECK (upload_size_bytes > 0),
    source_size_bytes bigint,
    duration_seconds  double precision,
    width             integer,
    height            integer,
    source_metadata   jsonb,
    has_poster        boolean     NOT NULL DEFAULT false,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    ready_at          timestamptz,
    deleted_at        timestamptz,
    CONSTRAINT videos_partial_only_when_ready CHECK (NOT partial OR status = 'ready')
);
CREATE INDEX videos_tenant_list_idx ON videos (tenant_id, created_at DESC, id DESC) WHERE deleted_at IS NULL;

CREATE TABLE renditions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    video_id    uuid        NOT NULL REFERENCES videos (id) ON DELETE CASCADE,
    name        text        NOT NULL,
    width       integer     NOT NULL,
    height      integer     NOT NULL,
    bitrate_bps integer     NOT NULL,
    codecs      text        NOT NULL,
    status      text        NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'processing', 'ready', 'failed')),
    size_bytes  bigint,
    error       text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (video_id, name)
);

CREATE TABLE webhook_endpoints (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    url        text        NOT NULL,
    -- HMAC signing secret, AES-256-GCM encrypted with WEBHOOK_ENCRYPTION_KEY.
    secret_enc bytea       NOT NULL,
    events     text[]      NOT NULL,
    enabled    boolean     NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webhook_endpoints_tenant_idx ON webhook_endpoints (tenant_id);

CREATE TABLE webhook_deliveries (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    endpoint_id      uuid        NOT NULL REFERENCES webhook_endpoints (id) ON DELETE CASCADE,
    tenant_id        uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    event_id         uuid        NOT NULL,
    event_type       text        NOT NULL,
    payload          jsonb       NOT NULL,
    status           text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'succeeded', 'failed')),
    attempts         integer     NOT NULL DEFAULT 0,
    last_status_code integer,
    last_error       text,
    last_attempt_at  timestamptz,
    delivered_at     timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX webhook_deliveries_endpoint_idx ON webhook_deliveries (endpoint_id, created_at DESC);

-- +goose Down
DROP TABLE webhook_deliveries;
DROP TABLE webhook_endpoints;
DROP TABLE renditions;
DROP TABLE videos;
DROP TABLE api_keys;
DROP TABLE tenants;

-- +goose Up
-- Phase 14 Part 2: data for the Kinescope-compatible API (docs/kinescope-compat/contract.md,
-- decisions D1–D6 in docs/PROGRESS.md). Additive only: every existing row keeps its meaning, and
-- the Down section removes exactly what Up adds.

-- D2 / D6: per-tenant compatibility settings, both off by default.
ALTER TABLE tenants
    ADD COLUMN compat_strict_done     boolean NOT NULL DEFAULT false,
    ADD COLUMN compat_stable_hls_link boolean NOT NULL DEFAULT false;

-- D1: a Kinescope project is a root-level folder with kind = 'project'. Privacy settings live on
-- projects only (contract §10); ordinary folders keep the defaults.
ALTER TABLE folders
    ADD COLUMN kind            text   NOT NULL DEFAULT 'folder' CHECK (kind IN ('folder', 'project')),
    ADD COLUMN privacy_type    text   NOT NULL DEFAULT 'anywhere'
                               CHECK (privacy_type IN ('anywhere', 'nowhere', 'custom')),
    ADD COLUMN privacy_domains text[] NOT NULL DEFAULT '{}' CHECK (cardinality(privacy_domains) <= 1000),
    ADD CONSTRAINT folders_project_is_root CHECK (kind = 'folder' OR parent_id IS NULL),
    ADD CONSTRAINT folders_privacy_on_projects
        CHECK (kind = 'project' OR (privacy_type = 'anywhere' AND privacy_domains = '{}'));

-- Video fields of the Kinescope video object (contract §7). privacy_type NULL = inherit from the
-- project (then the tenant).
ALTER TABLE videos
    ADD COLUMN description     text    NOT NULL DEFAULT '' CHECK (length(description) <= 10000),
    ADD COLUMN subtitle        text    NOT NULL DEFAULT '' CHECK (length(subtitle) <= 500),
    ADD COLUMN tags            text[]  NOT NULL DEFAULT '{}' CHECK (cardinality(tags) <= 100),
    ADD COLUMN version         integer NOT NULL DEFAULT 0 CHECK (version >= 0),
    ADD COLUMN privacy_type    text    CHECK (privacy_type IN ('anywhere', 'nowhere', 'custom')),
    ADD COLUMN privacy_domains text[]  NOT NULL DEFAULT '{}' CHECK (cardinality(privacy_domains) <= 1000);

-- Subtitle order (Kinescope "reorder"; also the order of the player menu).
ALTER TABLE subtitle_tracks ADD COLUMN position integer NOT NULL DEFAULT 0 CHECK (position >= 0);

-- Posters: many per video, at most one active (contract §9). storage_key NULL means the legacy
-- poster at videos/<id>/poster.jpg written by the worker before this phase.
CREATE TABLE posters (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id      uuid             NOT NULL,
    video_id       uuid             NOT NULL,
    source         text             NOT NULL CHECK (source IN ('auto', 'frame', 'url', 'import')),
    from_time      double precision NOT NULL DEFAULT 0 CHECK (from_time >= 0),
    status         text             NOT NULL DEFAULT 'processing' CHECK (status IN ('processing', 'done', 'error')),
    active         boolean          NOT NULL DEFAULT false,
    storage_key    text             CHECK (storage_key ~ '^videos/[0-9a-f-]{36}/posters/[0-9a-f-]{36}\.jpg$'),
    failure_reason text,
    created_at     timestamptz      NOT NULL DEFAULT now(),
    updated_at     timestamptz      NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, video_id) REFERENCES videos (tenant_id, id) ON DELETE CASCADE,
    CHECK (NOT active OR status = 'done')
);
CREATE UNIQUE INDEX posters_one_active ON posters (video_id) WHERE active;
CREATE INDEX posters_video_idx ON posters (video_id, created_at DESC);
INSERT INTO posters (tenant_id, video_id, source, status, active, created_at, updated_at)
SELECT tenant_id, id, 'auto', 'done', true, COALESCE(ready_at, created_at), COALESCE(ready_at, created_at)
FROM videos WHERE has_poster;

-- Compatibility API tokens (contract §2): a random UUID shown once; only SHA-256 is stored.
CREATE TABLE compat_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id    uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    name         text        NOT NULL DEFAULT '' CHECK (length(name) <= 200),
    token_hash   bytea       NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    scopes       text[]      NOT NULL DEFAULT '{read,write,delete}'
                             CHECK (cardinality(scopes) > 0 AND scopes <@ '{read,write,delete}'::text[]),
    created_by   text        NOT NULL DEFAULT '' CHECK (length(created_by) <= 320),
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    revoked_at   timestamptz
);
CREATE INDEX compat_tokens_tenant_idx ON compat_tokens (tenant_id);

-- Every public video identifier — each video's own id and every imported alias (Kinescope
-- UUIDs, numeric short ids, base58 ids) — lives in one table with one primary key. An alias can
-- therefore never equal another video's id or alias, in any tenant. Own ids are registered by a
-- trigger, so videos created by any code path are covered; soft-deleted videos keep theirs.
CREATE TABLE video_public_ids (
    public_id  text PRIMARY KEY
               CHECK (public_id ~ '^([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[1-9][0-9]{0,18}|[1-9A-HJ-NP-Za-km-z]{21,22})$'),
    tenant_id  uuid        NOT NULL,
    video_id   uuid        NOT NULL,
    kind       text        NOT NULL CHECK (kind IN ('id', 'alias')),
    source     text        NOT NULL DEFAULT '' CHECK (length(source) <= 64),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, video_id) REFERENCES videos (tenant_id, id) ON DELETE CASCADE,
    CHECK (kind <> 'id' OR public_id = video_id::text)
);
CREATE UNIQUE INDEX video_public_ids_one_own ON video_public_ids (video_id) WHERE kind = 'id';
CREATE INDEX video_public_ids_video_idx ON video_public_ids (video_id);
INSERT INTO video_public_ids (public_id, tenant_id, video_id, kind)
SELECT id::text, tenant_id, id, 'id' FROM videos;

-- +goose StatementBegin
CREATE FUNCTION register_video_public_id() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO video_public_ids (public_id, tenant_id, video_id, kind)
    VALUES (NEW.id::text, NEW.tenant_id, NEW.id, 'id');
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER videos_register_public_id AFTER INSERT ON videos
    FOR EACH ROW EXECUTE FUNCTION register_video_public_id();

-- Kinescope privacy-domain objects (contract §10). tenants.allowed_domains stays the effective
-- list that the embed CSP reads; this table adds stable ids and timestamps. A trigger keeps it in
-- step with every write to allowed_domains (admin panel, mediactl, compat API): new domains get a
-- row, removed ones are archived, re-added ones are un-archived.
CREATE TABLE privacy_domains (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    domain      text        NOT NULL CHECK (length(domain) BETWEEN 1 AND 253),
    created_by  text        NOT NULL DEFAULT '' CHECK (length(created_by) <= 320),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz,
    archived_at timestamptz
);
CREATE UNIQUE INDEX privacy_domains_uniq ON privacy_domains (tenant_id, lower(domain));

-- +goose StatementBegin
CREATE FUNCTION sync_privacy_domains() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO privacy_domains (tenant_id, domain)
    SELECT NEW.id, d FROM unnest(NEW.allowed_domains) AS d
    ON CONFLICT (tenant_id, lower(domain)) DO UPDATE
        SET archived_at = NULL, updated_at = now()
        WHERE privacy_domains.archived_at IS NOT NULL;
    UPDATE privacy_domains p SET archived_at = now(), updated_at = now()
    WHERE p.tenant_id = NEW.id AND p.archived_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM unnest(NEW.allowed_domains) AS d WHERE lower(d) = lower(p.domain));
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER tenants_sync_privacy_domains AFTER INSERT OR UPDATE OF allowed_domains ON tenants
    FOR EACH ROW EXECUTE FUNCTION sync_privacy_domains();
INSERT INTO privacy_domains (tenant_id, domain, created_at)
SELECT DISTINCT ON (t.id, lower(d)) t.id, d, t.created_at FROM tenants t, unnest(t.allowed_domains) AS d;

-- Kinescope-format webhooks (contract §13): Basic-auth credentials we must send, so the password
-- is AES-256-GCM sealed with WEBHOOK_ENCRYPTION_KEY like the signing secret (never plaintext).
ALTER TABLE webhook_endpoints
    ADD COLUMN format             text NOT NULL DEFAULT 'native' CHECK (format IN ('native', 'compat')),
    ADD COLUMN name               text NOT NULL DEFAULT '' CHECK (length(name) <= 255),
    ADD COLUMN basic_login        text NOT NULL DEFAULT '' CHECK (length(basic_login) <= 255 AND basic_login !~ '[:[:cntrl:]]'),
    ADD COLUMN basic_password_enc bytea,
    ADD CONSTRAINT webhook_endpoints_basic_auth_compat_only
        CHECK (format = 'compat' OR (basic_login = '' AND basic_password_enc IS NULL));

-- +goose Down
ALTER TABLE webhook_endpoints
    DROP CONSTRAINT webhook_endpoints_basic_auth_compat_only,
    DROP COLUMN basic_password_enc, DROP COLUMN basic_login, DROP COLUMN name, DROP COLUMN format;
DROP TRIGGER tenants_sync_privacy_domains ON tenants;
DROP FUNCTION sync_privacy_domains();
DROP TABLE privacy_domains;
DROP TRIGGER videos_register_public_id ON videos;
DROP FUNCTION register_video_public_id();
DROP TABLE video_public_ids;
DROP TABLE compat_tokens;
DROP TABLE posters;
ALTER TABLE subtitle_tracks DROP COLUMN position;
ALTER TABLE videos
    DROP COLUMN privacy_domains, DROP COLUMN privacy_type, DROP COLUMN version,
    DROP COLUMN tags, DROP COLUMN subtitle, DROP COLUMN description;
ALTER TABLE folders
    DROP CONSTRAINT folders_privacy_on_projects, DROP CONSTRAINT folders_project_is_root,
    DROP COLUMN privacy_domains, DROP COLUMN privacy_type, DROP COLUMN kind;
ALTER TABLE tenants DROP COLUMN compat_stable_hls_link, DROP COLUMN compat_strict_done;

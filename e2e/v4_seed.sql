-- Phase 19 screenshot data (docs/admin-screenshots/v4/) for one tenant (psql variable tn = tenant
-- name), one browser per stack:
--   BROWSERS=chrome SEED_SQL=e2e/v4_seed.sql SEED_CMD="PREVIEW_HLS=all python3 e2e/preview_media.py" \
--     e2e/run_admin_stack.sh e2e/oqim_shots.py
-- Mirrors the Oqim mockups with neutral names: the tenant becomes "Demo akademiya" and its people
-- get fixed addresses (dilnoza@example.uz signs in; a second browser's seed in the same stack
-- would fail on them); the course "Robototexnika kursi" with two modules, seven lessons in two or
-- three languages, one processing and one failed two hours ago; more folders (one empty) and
-- top-level videos in every state; an open invite and a blocked user; API keys and a
-- compatibility token; webhook endpoints with deliveries; a few days of audit entries;
-- renditions and transcode jobs. Example names, domains and addresses only.
\set ON_ERROR_STOP 1
BEGIN;
CREATE TEMP TABLE t AS SELECT id, lower(replace(name, 'E2E-', '')) AS b FROM tenants WHERE name = :'tn';
UPDATE tenants SET name = 'Demo akademiya', allowed_domains = ARRAY['lms.example.uz', '*.example.uz'] WHERE id = (SELECT id FROM t);

-- folders: (name, parent)
CREATE TEMP TABLE ff (name text, parent text);
INSERT INTO ff VALUES ('Robototexnika kursi', NULL), ('Arduino loyihalari', NULL), ('Python dasturlash', NULL),
  ('3D modellashtirish', NULL), ('Arxiv', NULL), ('Modul 1 — Asoslar', 'Robototexnika kursi'), ('01-Kirish', 'Robototexnika kursi');
INSERT INTO folders (tenant_id, name) SELECT t.id, ff.name FROM t, ff WHERE ff.parent IS NULL;
INSERT INTO folders (tenant_id, parent_id, name)
  SELECT t.id, p.id, ff.name FROM t, ff JOIN folders p ON p.name = ff.parent WHERE p.tenant_id = (SELECT id FROM t);

-- videos: (folder or NULL, title, seconds, status, languages, hours ago)
CREATE TEMP TABLE vv (folder text, title text, secs int, st text, langs text[], ago int);
INSERT INTO vv VALUES
  ('Robototexnika kursi', '3-dars. Sensorlar bilan ishlash', 760, 'ready', ARRAY['uz', 'ru'], 1),
  ('Robototexnika kursi', '4-dars. Servo motor', 592, 'ready', ARRAY['uz'], 2),
  ('Robototexnika kursi', '5-dars. Ultratovush datchigi', 978, 'processing', ARRAY[]::text[], 0),
  ('Robototexnika kursi', 'Yakuniy loyiha — eski yozuv', 0, 'failed', ARRAY[]::text[], 2),
  ('Modul 1 — Asoslar', '1-dars. Robot nima?', 720, 'ready', ARRAY['uz', 'ru'], 70),
  ('Modul 1 — Asoslar', '2-dars. Motorlar va g''ildiraklar', 1080, 'ready', ARRAY['uz', 'ru'], 69),
  ('01-Kirish', 'Kursga kirish', 362, 'ready', ARRAY['uz', 'ru', 'en'], 96),
  ('01-Kirish', 'Xavfsizlik qoidalari', 488, 'ready', ARRAY['uz'], 95),
  ('Arduino loyihalari', 'Svetofor', 841, 'ready', ARRAY['uz'], 120),
  ('Arduino loyihalari', 'Termometr', 1017, 'ready', ARRAY['uz', 'ru'], 118),
  ('Arduino loyihalari', 'Avtomatik eshik', 1380, 'ready', ARRAY[]::text[], 117),
  ('Python dasturlash', 'O''zgaruvchilar', 960, 'ready', ARRAY['uz'], 200),
  ('Python dasturlash', 'Sikllar', 1200, 'processing', ARRAY[]::text[], 0),
  ('3D modellashtirish', 'Tinkercad bilan tanishuv', 1320, 'ready', ARRAY['uz'], 300),
  ('3D modellashtirish', 'Robot korpusi', 1860, 'ready', ARRAY['ru'], 290),
  (NULL, 'Ota-onalar bilan uchrashuv', 2100, 'ready', ARRAY['uz'], 26),
  (NULL, 'Savol-javob sessiyasi', 2880, 'ready', ARRAY['uz', 'ru'], 30),
  (NULL, 'Chiziq bo''ylab yuruvchi robot', 1620, 'ready', ARRAY['uz'], 50),
  (NULL, 'LED matritsa', 660, 'ready', ARRAY[]::text[], 52),
  (NULL, 'Bluetooth orqali boshqarish', 1140, 'uploaded', ARRAY[]::text[], 0),
  (NULL, 'Musobaqaga tayyorgarlik', 2520, 'uploading', ARRAY[]::text[], 0);
INSERT INTO videos (tenant_id, folder_id, title, status, has_poster, width, height, upload_size_bytes, source_size_bytes,
                    duration_seconds, ready_at, failure_reason, created_at, updated_at)
  SELECT t.id, f.id, vv.title, vv.st, vv.st = 'ready', 1920, 1080, greatest(vv.secs, 60) * 250000,
         CASE WHEN vv.st <> 'uploading' THEN greatest(vv.secs, 60) * 250000 END,
         CASE WHEN vv.st IN ('ready', 'processing') THEN vv.secs END,
         CASE WHEN vv.st = 'ready' THEN now() - make_interval(hours => vv.ago) END,
         CASE WHEN vv.st = 'failed' THEN 'ffprobe: invalid data found when processing input (the file is damaged)' END,
         now() - make_interval(hours => vv.ago, mins => 20),
         CASE vv.st WHEN 'ready' THEN now() - make_interval(hours => vv.ago) + make_interval(mins => length(vv.title) % 20) -- edited after
                    WHEN 'failed' THEN now() - make_interval(hours => vv.ago, mins => 15)                   -- its last attempt failed
                    ELSE now() - make_interval(mins => length(vv.title) % 20) END                        -- the latest progress
  FROM t CROSS JOIN vv LEFT JOIN folders f ON f.name = vv.folder AND f.tenant_id = t.id;
-- subtitles from SRT files (Russian ones in Windows-1251), published for the ready videos
INSERT INTO subtitle_tracks (tenant_id, video_id, language, label, source, vtt, cue_count, original_format, original_encoding,
                             is_default, dir)
  SELECT v.tenant_id, v.id, l, CASE l WHEN 'uz' THEN 'Oʻzbekcha' WHEN 'ru' THEN 'Русский' ELSE 'English' END, 'upload',
         E'WEBVTT\n\n00:00.000 --> 00:02.000\nSalom\n', 120 + 7 * length(v.title), 'srt',
         CASE l WHEN 'ru' THEN 'windows-1251' ELSE 'utf-8' END, l = vv.langs[1],
         CASE WHEN v.status = 'ready' THEN 's' || substr(md5(v.id::text || l), 1, 12) END
  FROM t JOIN videos v ON v.tenant_id = t.id JOIN vv ON vv.title = v.title, unnest(vv.langs) l;
INSERT INTO renditions (video_id, name, width, height, bitrate_bps, codecs, status, size_bytes)
  SELECT v.id, r.n, r.w, r.h, r.b, 'avc1.640028,mp4a.40.2', 'ready', (v.duration_seconds * r.b / 8)::bigint
  FROM videos v, (VALUES ('360p', 640, 360, 800000), ('720p', 1280, 720, 2500000), ('1080p', 1920, 1080, 5000000)) r(n, w, h, b)
  WHERE v.tenant_id = (SELECT id FROM t) AND v.status = 'ready';
-- transcode jobs as the worker leaves them (no worker runs on this stack): done for the ready
-- videos, running for the processing ones, waiting for the uploaded one, five failed attempts
INSERT INTO river_job (args, kind, queue, max_attempts, state, attempt, attempted_at, created_at, scheduled_at, errors, finalized_at)
  SELECT jsonb_build_object('video_id', v.id), 'transcode', 'transcode', 5,
         (CASE v.status WHEN 'ready' THEN 'completed' WHEN 'processing' THEN 'running' WHEN 'uploaded' THEN 'available' ELSE 'discarded' END)::river_job_state,
         CASE v.status WHEN 'uploaded' THEN 0 WHEN 'failed' THEN 5 ELSE 1 END,
         CASE WHEN v.status = 'processing' THEN now() - interval '3 minutes'
              WHEN v.status <> 'uploaded' THEN v.created_at + interval '1 minute' END,
         v.created_at, v.created_at,
         CASE WHEN v.status = 'failed' THEN ARRAY(SELECT jsonb_build_object('at', v.created_at + make_interval(mins => n), 'attempt', n,
                'error', 'ffprobe: invalid data found when processing input', 'trace', '') FROM generate_series(1, 5) n) END,
         CASE v.status WHEN 'ready' THEN v.ready_at WHEN 'failed' THEN v.created_at + interval '5 minutes' END
  FROM videos v WHERE v.tenant_id = (SELECT id FROM t) AND v.status IN ('ready', 'processing', 'uploaded', 'failed')
  ORDER BY v.created_at;

-- people: the tenant admin signs in for the screenshots; the editor has 2FA (its code step is
-- shown); the viewer is blocked; a fourth person has an open invite
UPDATE admins SET email = 'dilnoza@example.uz', name = 'Dilnoza Karimova', last_login_at = now() - interval '2 hours'
  WHERE email LIKE 'admin-%' AND tenant_id = (SELECT id FROM t);
UPDATE admins SET email = 'bekzod@example.uz', name = 'Bekzod Qodirov', totp_enabled = true,
                  last_login_at = now() - interval '21 hours'
  WHERE email LIKE 'editor-%' AND tenant_id = (SELECT id FROM t);
UPDATE admins SET email = 'malika@example.uz', name = 'Malika Nurmatova', disabled_at = now() - interval '1 day',
                  last_login_at = now() - interval '9 days'
  WHERE email LIKE 'viewer-%' AND tenant_id = (SELECT id FROM t);
INSERT INTO admins (email, name, role, tenant_id, require_2fa)
  SELECT 'sardor@example.uz', 'Sardor Aliyev', 'tenant_editor', t.id, true FROM t;
INSERT INTO admin_invites (admin_id, token_hash, expires_at)
  SELECT a.id, md5(a.email), now() + interval '47 hours 20 minutes' FROM admins a WHERE a.email = 'sardor@example.uz';

-- API keys (one revoked) and a compatibility token (random hashes: no key works)
INSERT INTO api_keys (tenant_id, name, prefix, key_hash, created_at, last_used_at)
  SELECT id, 'lms-prod', 'p' || substr(md5(b || 'a'), 1, 7), decode(md5(b || 'a') || md5(b || 'b'), 'hex'),
         now() - interval '40 days', now() - interval '5 minutes' FROM t;
INSERT INTO api_keys (tenant_id, name, prefix, key_hash, created_at, last_used_at, revoked_at)
  SELECT id, 'eski-staging', 's' || substr(md5(b || 'c'), 1, 7), decode(md5(b || 'c') || md5(b || 'd'), 'hex'),
         now() - interval '90 days', now() - interval '31 days', now() - interval '30 days' FROM t;
INSERT INTO compat_tokens (tenant_id, name, token_hash, scopes, created_by, created_at, last_used_at)
  SELECT id, 'migratsiya', decode(md5(b || 'e') || md5(b || 'f'), 'hex'), '{read,write}', 'e2e@example.com',
         now() - interval '12 days', now() - interval '1 hour' FROM t;

-- webhooks: a healthy endpoint, a failing one and a disabled compatibility one
INSERT INTO webhook_endpoints (tenant_id, url, secret_enc, events, enabled)
  SELECT id, 'https://lms.example.uz/hooks/media', '\x00', ARRAY['video.ready', 'video.failed'], true FROM t;
INSERT INTO webhook_endpoints (tenant_id, url, secret_enc, events, enabled)
  SELECT id, 'https://staging.example.uz/hooks', '\x00', ARRAY['video.ready', 'video.deleted', 'video.updated'], true FROM t;
INSERT INTO webhook_endpoints (tenant_id, url, secret_enc, events, enabled, format, basic_login)
  SELECT id, 'https://old.example.uz/callback', '\x00', ARRAY['video.ready'], false, 'compat', 'lms' FROM t;
INSERT INTO webhook_deliveries (endpoint_id, tenant_id, event_id, event_type, payload, status, attempts, last_status_code,
                                last_attempt_at, delivered_at, created_at)
  SELECT e.id, e.tenant_id, gen_random_uuid(), ev, '{}', 'succeeded', 1, 200, now() - make_interval(mins => n * 37),
         now() - make_interval(mins => n * 37), now() - make_interval(mins => n * 37)
  FROM webhook_endpoints e, generate_series(1, 6) n, LATERAL (SELECT (ARRAY['video.ready', 'video.failed'])[1 + n % 2] AS ev) x
  WHERE e.tenant_id = (SELECT id FROM t) AND e.url LIKE 'https://lms.%';
INSERT INTO webhook_deliveries (endpoint_id, tenant_id, event_id, event_type, payload, status, attempts, last_status_code,
                                last_error, last_attempt_at, created_at)
  SELECT e.id, e.tenant_id, gen_random_uuid(), 'video.ready', '{}', st, att, code, err, now() - make_interval(mins => n * 20),
         now() - make_interval(mins => n * 20)
  FROM webhook_endpoints e, (VALUES (1, 'failed', 8, 502, 'bad gateway'), (2, 'pending', 3, 503, 'service unavailable'),
                                    (3, 'failed', 8, NULL::int, 'dial tcp: i/o timeout')) v(n, st, att, code, err)
  WHERE e.tenant_id = (SELECT id FROM t) AND e.url LIKE 'https://staging.%';

-- audit: a few days of actions by the people above and one failed sign-in, from documentation
-- addresses (RFC 5737); oldest first (the log lists by id)
INSERT INTO admin_audit_log (admin_email, action, target_type, target_id, details, success, ip, created_at, tenant_id)
  SELECT a.who, a.action, a.tt, a.tid, a.det::jsonb, a.ok, a.ip, now() - a.ago, t.id
  FROM t, (VALUES
    ('bekzod@example.uz', 'track.subtitle_add', 'video', '3f0c1a2e-8d4b-4c55-9a77-1b2c3d4e5f60', '{"lang": "ru", "title": "3-dars"}', true, '203.0.113.12', interval '18 minutes'),
    ('dilnoza@example.uz', 'folder.upload', 'folder', 'b1f2c3d4-0000-4000-8000-000000000021', '{"videos": 7}', true, '203.0.113.12', interval '2 hours'),
    ('admin@example.uz', 'login.failure', 'admin', '', '{"reason": "password", "locked_minutes": 15}', false, '192.0.2.66', interval '4 hours'),
    ('dilnoza@example.uz', 'apikey.create', 'apikey', 'lms-prod', '{}', true, '203.0.113.12', interval '5 hours'),
    ('dilnoza@example.uz', 'account.2fa.enable', 'admin', '', '{}', true, '203.0.113.12', interval '7 hours'),
    ('dilnoza@example.uz', 'video.delete', 'video', '9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d', '{"title": "Eski dars"}', true, '203.0.113.12', interval '3 days'),
    ('dilnoza@example.uz', 'user.invite', 'admin', 'sardor@example.uz', '{"role": "tenant_editor"}', true, '203.0.113.12', interval '12 days')
  ) a(who, action, tt, tid, det, ok, ip, ago)
  ORDER BY a.ago DESC;
COMMIT;

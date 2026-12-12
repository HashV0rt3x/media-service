-- Phase 17 design preview data for one tenant (psql variable tn = tenant name), loaded by
--   SEED_SQL=e2e/v3_preview_seed.sql SEED_CMD="python3 e2e/preview_media.py" \
--     e2e/run_admin_stack.sh e2e/v3_preview_shots.py
-- Course-like folders and videos in every state; e2e/preview_media.py then draws a poster for
-- every video with has_poster and a short playable HLS for the ready top-level ones.
\set ON_ERROR_STOP 1
BEGIN;
CREATE TEMP TABLE t AS SELECT id FROM tenants WHERE name = :'tn';
INSERT INTO folders (tenant_id, name)
  SELECT id, n FROM t, unnest(ARRAY['Robototexnika asoslari', 'Arduino loyihalari', 'Python dasturlash', '3D modellashtirish', 'Arxiv']) n;

-- folder videos: (folder, title, minutes)
CREATE TEMP TABLE fv (folder text, title text, mins int, st text);
INSERT INTO fv VALUES
  ('Robototexnika asoslari', '1-dars. Robot nima?', 12, 'ready'),
  ('Robototexnika asoslari', '2-dars. Motorlar va g''ildiraklar', 18, 'ready'),
  ('Robototexnika asoslari', '3-dars. Sensorlar', 21, 'ready'),
  ('Robototexnika asoslari', '4-dars. Batareya va quvvat', 15, 'ready'),
  ('Robototexnika asoslari', '5-dars. Birinchi robot', 26, 'ready'),
  ('Robototexnika asoslari', '6-dars. Masofa o''lchash', 19, 'ready'),
  ('Arduino loyihalari', 'Svetofor', 14, 'ready'),
  ('Arduino loyihalari', 'Termometr', 17, 'ready'),
  ('Arduino loyihalari', 'Avtomatik eshik', 23, 'ready'),
  ('Python dasturlash', 'O''zgaruvchilar', 16, 'ready'),
  ('Python dasturlash', 'Sikllar', 20, 'processing'),
  ('3D modellashtirish', 'Tinkercad bilan tanishuv', 22, 'ready'),
  ('3D modellashtirish', 'Robot korpusi', 31, 'ready');
INSERT INTO videos (tenant_id, folder_id, title, status, has_poster, width, height, upload_size_bytes, source_size_bytes, duration_seconds, ready_at, created_at, updated_at)
  SELECT t.id, f.id, fv.title, fv.st, fv.st = 'ready', 1920, 1080, fv.mins * 9000000, fv.mins * 9000000, fv.mins * 60 + 17,
         CASE WHEN fv.st = 'ready' THEN now() END, now() - make_interval(days => fv.mins), now() - make_interval(hours => fv.mins)
  FROM t JOIN folders f ON f.tenant_id = t.id JOIN fv ON fv.folder = f.name;

-- top-level videos in every state
CREATE TEMP TABLE tv (title text, mins int, st text, langs text[]);
INSERT INTO tv VALUES
  ('Arduino bilan tanishuv', 14, 'ready', ARRAY['uz', 'ru']),
  ('Bluetooth orqali boshqarish', 19, 'processing', ARRAY[]::text[]),
  ('Chiziq bo''ylab yuruvchi robot', 27, 'ready', ARRAY['uz']),
  ('Kursga kirish', 6, 'ready', ARRAY['uz', 'ru', 'en']),
  ('LED matritsa', 11, 'ready', ARRAY[]::text[]),
  ('Musobaqaga tayyorgarlik', 42, 'uploading', ARRAY[]::text[]),
  ('Ota-onalar bilan uchrashuv', 35, 'ready', ARRAY['uz']),
  ('Savol-javob sessiyasi', 48, 'ready', ARRAY['uz', 'ru']),
  ('Servo motorlarni boshqarish', 16, 'ready', ARRAY['uz', 'en']),
  ('Ultratovush sensori', 13, 'ready', ARRAY['ru']),
  ('Xavfsizlik qoidalari', 8, 'ready', ARRAY['uz']),
  ('Yakuniy loyiha taqdimoti', 25, 'failed', ARRAY[]::text[]);
INSERT INTO videos (tenant_id, title, status, has_poster, width, height, upload_size_bytes, source_size_bytes, duration_seconds, ready_at, failure_reason, created_at, updated_at)
  SELECT t.id, tv.title, tv.st, tv.st = 'ready', 1920, 1080, tv.mins * 9000000, tv.mins * 9000000,
         CASE WHEN tv.st IN ('ready', 'processing') THEN tv.mins * 60 + 31 END,
         CASE WHEN tv.st = 'ready' THEN now() END, CASE WHEN tv.st = 'failed' THEN 'ffprobe: no video stream' END,
         now() - make_interval(days => tv.mins), now() - make_interval(hours => tv.mins)
  FROM t, tv;
INSERT INTO subtitle_tracks (tenant_id, video_id, language, label, source, vtt, cue_count)
  SELECT v.tenant_id, v.id, l, upper(l), 'upload', E'WEBVTT\n\n00:00.000 --> 00:02.000\nSalom\n', 1
  FROM t JOIN videos v ON v.tenant_id = t.id JOIN tv ON tv.title = v.title, unnest(tv.langs) l;
COMMIT;

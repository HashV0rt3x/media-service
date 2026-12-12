-- Finder e2e data for one tenant (psql variable tn = tenant name), loaded by
-- SEED_SQL=e2e/finder_seed.sql e2e/run_admin_stack.sh e2e/finder_e2e.py
--   Katta/                5,000 ready videos (paging and scrolling)
--   Kurs/Hafta 1/Lab/     3 videos;  Kurs/Hafta 1: 2 videos;  Kurs/Hafta 2: empty
--   (top level)           Kirish, Xulosa, O'chiriladi (mouse part), Klaviatura 1, 2 (keyboard part)
-- Videos are rows only (no media files): the Finder lists them, playback is not part of this test.
\set ON_ERROR_STOP 1
BEGIN;
CREATE TEMP TABLE t AS SELECT id FROM tenants WHERE name = :'tn';
INSERT INTO folders (tenant_id, name) SELECT id, 'Katta' FROM t;
INSERT INTO folders (tenant_id, name) SELECT id, 'Kurs' FROM t;
INSERT INTO folders (tenant_id, parent_id, name)
  SELECT t.id, f.id, n FROM t JOIN folders f ON f.tenant_id = t.id AND f.name = 'Kurs', unnest(ARRAY['Hafta 1', 'Hafta 2']) n;
INSERT INTO folders (tenant_id, parent_id, name)
  SELECT t.id, f.id, 'Lab' FROM t JOIN folders f ON f.tenant_id = t.id AND f.name = 'Hafta 1';

INSERT INTO videos (tenant_id, folder_id, title, status, upload_size_bytes, source_size_bytes, duration_seconds, ready_at, created_at, updated_at)
  SELECT t.id, f.id, 'Dars ' || lpad(g::text, 4, '0'), 'ready', 1000000 + g, 1000000 + g, 60 + g % 600, now(),
         now() - make_interval(secs => g), now() - make_interval(secs => g)
  FROM t JOIN folders f ON f.tenant_id = t.id AND f.name = 'Katta', generate_series(1, 5000) g;
INSERT INTO videos (tenant_id, folder_id, title, status, upload_size_bytes, source_size_bytes, duration_seconds)
  SELECT t.id, f.id, 'Lab video ' || g, 'uploaded', 1000, 1000, 30 * g FROM t JOIN folders f ON f.tenant_id = t.id AND f.name = 'Lab', generate_series(1, 3) g;
INSERT INTO videos (tenant_id, folder_id, title, status, upload_size_bytes, source_size_bytes, duration_seconds)
  SELECT t.id, f.id, 'Hafta video ' || g, 'uploaded', 1000, 1000, 40 * g FROM t JOIN folders f ON f.tenant_id = t.id AND f.name = 'Hafta 1', generate_series(1, 2) g;
INSERT INTO videos (tenant_id, title, status, upload_size_bytes, source_size_bytes, duration_seconds)
  SELECT t.id, n, 'uploaded', 1000, 1000, 90 FROM t, unnest(ARRAY['Kirish', 'Xulosa', 'O''chiriladi', 'Klaviatura 1', 'Klaviatura 2']) n;
COMMIT;

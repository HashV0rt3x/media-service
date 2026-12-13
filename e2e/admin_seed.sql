-- e2e/admin_e2e.py's data for one tenant (psql variable tn = tenant name), loaded by
--   WORKER=1 SEED_SQL=e2e/admin_seed.sql e2e/run_admin_stack.sh e2e/admin_e2e.py
-- One video that failed an hour ago: the Overview lists it and the Videos status filter has
-- something to leave out next to the uploaded (ready) video.
\set ON_ERROR_STOP 1
INSERT INTO videos (tenant_id, title, status, failure_reason, created_at, updated_at)
  SELECT id, 'Buzilgan fayl', 'failed', 'ffprobe: no video stream', now() - interval '2 hours', now() - interval '1 hour'
  FROM tenants WHERE name = :'tn';

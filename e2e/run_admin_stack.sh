#!/usr/bin/env bash
# Isolated admin stack for browser tests (Phase 16): api + throwaway Postgres container + own
# media dir behind a TLS proxy (e2e/tus_cut_proxy.py, no cuts; MBPS throttles the link so uploads
# take long enough to navigate around). Never touches the dev stack.
#
#   e2e/run_admin_stack.sh e2e/upload_manager_e2e.py            # chrome firefox webkit
#   BROWSERS=chrome MBPS=40 e2e/run_admin_stack.sh e2e/finder_e2e.py
#   SEED_SQL=e2e/finder_seed.sql e2e/run_admin_stack.sh e2e/finder_e2e.py
#   SEED_SQL=e2e/v3_preview_seed.sql SEED_CMD="python3 e2e/preview_media.py" e2e/run_admin_stack.sh e2e/v3_preview_shots.py
#   HOLD=1 e2e/run_admin_stack.sh                                # just run the stack (Ctrl-C ends)
#   WORKER=1 e2e/run_admin_stack.sh e2e/admin_e2e.py             # also run a transcoding worker
#
# Seeds per browser b: tenant "E2E-<b>" with tenant_admin admin-<b>@example.com, tenant_editor
# editor-<b>@example.com and tenant_viewer viewer-<b>@example.com (password $ADMIN_PASSWORD, like
# the platform admin e2e@example.com). The script gets MEDIA_BASE_URL, ADMIN_EMAIL,
# ADMIN_PASSWORD, E2E_BROWSER, E2E_TENANT, E2E_FIXTURE=/fixture, E2E_SHOTS=/shots, MEDIA_DIR=/media
# and E2E_WORKER (1 with WORKER=1: uploads get transcoded; there is no nginx, so a script that plays
# a video serves /hls/ itself from MEDIA_DIR).
# Needs: go, podman, openssl, python3, ffmpeg (fixtures and the worker); image localhost/media-e2e:latest.
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT=$PWD
SCRIPT=${1:-}
WORK=${WORK:-$HOME/.cache/media-e2e-admin}
BROWSERS=${BROWSERS:-"chrome firefox webkit"}
MBPS=${MBPS:-0}
CHUNK_MB=${CHUNK_MB:-5}
PG_PORT=${PG_PORT:-55441}
API_PORT=${API_PORT:-18081}
PROXY_PORT=${PROXY_PORT:-9444}
WORKER=${WORKER:-0}
WORKER_METRICS_PORT=${WORKER_METRICS_PORT:-19091}
SHOTS=${SHOTS:-$WORK/shots}
PG=ms-e2e-admin-pg
mkdir -p "$WORK"/{bin,media,fixture,work} "$SHOTS"

cleanup() {
  [[ -n "${API_PID:-}" ]] && kill "$API_PID" 2>/dev/null || true
  [[ -n "${WORKER_PID:-}" ]] && kill "$WORKER_PID" 2>/dev/null || true
  [[ -n "${PROXY_PID:-}" ]] && kill "$PROXY_PID" 2>/dev/null || true
  podman rm -f "$PG" >/dev/null 2>&1 || true
}
trap cleanup EXIT

go build -o "$WORK/bin/" ./cmd/api ./cmd/mediactl ./cmd/worker

podman rm -f "$PG" >/dev/null 2>&1 || true
podman run -d --rm --name "$PG" -e POSTGRES_PASSWORD=e2e -p 127.0.0.1:$PG_PORT:5432 docker.io/library/postgres:17-alpine >/dev/null
for _ in $(seq 60); do podman exec "$PG" pg_isready -U postgres >/dev/null 2>&1 && break; sleep 1; done
sleep 2
psql_() { podman exec -i "$PG" psql -U postgres -v ON_ERROR_STOP=1 -qAt "$@"; }

export DATABASE_URL="postgres://postgres:e2e@127.0.0.1:$PG_PORT/postgres?sslmode=disable"
export MEDIA_ROOT=$WORK/media HTTP_ADDR=127.0.0.1:$API_PORT TRUST_PROXY_HEADERS=true LOG_FORMAT=text LOG_LEVEL=warn
export SECURE_LINK_SECRET=$(openssl rand -hex 32) TOKEN_SECRET=$(openssl rand -hex 24) WEBHOOK_ENCRYPTION_KEY=$(openssl rand -hex 32)
export ADMIN_ENABLED=true ADMIN_REQUIRE_2FA=false PUBLIC_BASE_URL=https://localhost:$PROXY_PORT
export MAX_UPLOAD_BYTES=$((8 << 30)) UPLOAD_CHUNK_MB=$CHUNK_MB PUBLIC_RATE_LIMIT_RPS=500 PUBLIC_RATE_LIMIT_BURST=2000
rm -rf "$WORK/media"/* "$WORK/work"/*
"$WORK/bin/mediactl" migrate up >/dev/null
ADMIN_EMAIL=e2e@example.com
ADMIN_PASSWORD=${ADMIN_PASSWORD:-$(openssl rand -hex 12)}
echo "$ADMIN_PASSWORD" | "$WORK/bin/mediactl" admin create --email "$ADMIN_EMAIL" --name E2E >/dev/null
for b in $BROWSERS; do
  "$WORK/bin/mediactl" tenant create --name "E2E-$b" --max-upload-bytes $((8 << 30)) >/dev/null
  for role in admin editor viewer; do
    psql_ -c "INSERT INTO admins (email, name, password_hash, role, tenant_id)
      SELECT '$role-$b@example.com', '$role $b', password_hash, 'tenant_$role', (SELECT id FROM tenants WHERE name = 'E2E-$b')
      FROM admins WHERE email = '$ADMIN_EMAIL'"
  done
  # optional per-tenant data (e.g. e2e/finder_seed.sql: 5,000 videos), psql variable tn = tenant name
  [[ -n "${SEED_SQL:-}" ]] && psql_ -v tn="E2E-$b" <"$SEED_SQL" >/dev/null
done
# optional host command after seeding (e.g. e2e/preview_media.py: posters and HLS for the seed)
if [[ -n "${SEED_CMD:-}" ]]; then PG_CONTAINER=$PG bash -c "$SEED_CMD"; fi

"$WORK/bin/api" >"$WORK/api.log" 2>&1 &
API_PID=$!
for _ in $(seq 30); do curl -fsS "http://127.0.0.1:$API_PORT/healthz" >/dev/null 2>&1 && break; sleep 0.5; done
kill -0 "$API_PID" 2>/dev/null || { echo "api did not start:"; cat "$WORK/api.log"; exit 1; }
if [[ $WORKER == 1 ]]; then
  METRICS_ADDR=127.0.0.1:$WORKER_METRICS_PORT WORK_DIR=$WORK/work "$WORK/bin/worker" >"$WORK/worker.log" 2>&1 &
  WORKER_PID=$!
  for _ in $(seq 30); do curl -fsS "http://127.0.0.1:$WORKER_METRICS_PORT/healthz" >/dev/null 2>&1 && break; sleep 0.5; done
  kill -0 "$WORKER_PID" 2>/dev/null || { echo "worker did not start:"; cat "$WORK/worker.log"; exit 1; }
fi

[[ -f $WORK/cert.pem ]] || openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj /CN=localhost \
  -keyout "$WORK/key.pem" -out "$WORK/cert.pem" >/dev/null 2>&1
python3 "$ROOT/e2e/tus_cut_proxy.py" --listen 127.0.0.1:$PROXY_PORT --upstream 127.0.0.1:$API_PORT \
  --cert "$WORK/cert.pem" --key "$WORK/key.pem" --log "$WORK/proxy.jsonl" --cut "" --mbps "$MBPS" >"$WORK/proxy.log" 2>&1 &
PROXY_PID=$!
sleep 1
kill -0 "$PROXY_PID" 2>/dev/null || { echo "proxy did not start (port $PROXY_PORT busy?):"; cat "$WORK/proxy.log"; exit 1; }

if [[ -z "$SCRIPT" || -n "${HOLD:-}" ]]; then
  echo "stack: https://localhost:$PROXY_PORT/admin/  $ADMIN_EMAIL / $ADMIN_PASSWORD  (db $DATABASE_URL)"
  echo "$ADMIN_PASSWORD" >"$WORK/admin-password"
  wait "$API_PID"
  exit 0
fi

rc=0
for b in $BROWSERS; do
  echo "== $b"
  podman run --rm --network host --ipc host \
    -v "$ROOT/e2e:/e2e:ro,z" -v "$WORK/fixture:/fixture:ro,z" -v "$WORK/media:/media:ro,z" -v "$SHOTS:/shots:z" \
    -e E2E_BROWSER="$b" -e E2E_TENANT="E2E-$b" -e MEDIA_BASE_URL="https://localhost:$PROXY_PORT" \
    -e E2E_FIXTURE=/fixture -e E2E_SHOTS=/shots -e MEDIA_DIR=/media -e CHUNK_BYTES=$((CHUNK_MB << 20)) \
    -e ADMIN_EMAIL="$ADMIN_EMAIL" -e ADMIN_PASSWORD="$ADMIN_PASSWORD" -e E2E_ARGS="${E2E_ARGS:-}" -e E2E_WORKER="$WORKER" \
    localhost/media-e2e:latest python3 "/e2e/$(basename "$SCRIPT")" >"$WORK/result-$b.json" || rc=1
done
exit $rc

#!/usr/bin/env bash
# Isolated stack for the HLS origin lock browser test (Phase 18, ADR 0018): throwaway Postgres,
# the api (static binary in the e2e image) and the real nginx image (secure_link + Fetch Metadata
# lock, TLS) on a podman network of their own, plus the worker on the host (ffmpeg). Links live
# HLS_LINK_TTL=30s, so a minute of playback crosses two refreshes. Never touches the dev stack.
#
#   e2e/run_lock_stack.sh                       # e2e/hls_lock_e2e.py in chrome firefox webkit
#   BROWSERS=chrome e2e/run_lock_stack.sh
#   PLAYER_E2E=1 e2e/run_lock_stack.sh          # also e2e/player_e2e.py (lock off) on this stack
#   HOLD=1 e2e/run_lock_stack.sh                # just run the stack (Ctrl-C ends)
#
# Needs: go, podman, ffmpeg, jq, curl, python3; images localhost/media-e2e:latest and
# docker.io/library/postgres:17-alpine. Builds media-service-nginx:test from deploy/nginx.
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT=$PWD
WORK=${WORK:-$HOME/.cache/media-e2e-lock}
BROWSERS=${BROWSERS:-"chrome firefox webkit"}
HTTPS_PORT=${HTTPS_PORT:-9445}
PG_PORT=${PG_PORT:-55442}
NET=ms-e2e-lock
PG=ms-e2e-lock-pg
API=ms-e2e-lock-api
NGINX=ms-e2e-lock-nginx
E2E_IMAGE=${E2E_IMAGE:-localhost/media-e2e:latest}
NGINX_IMAGE=media-service-nginx:test
mkdir -p "$WORK"/{bin,media,fixture,certs}

cleanup() {
  [[ -n "${WORKER_PID:-}" ]] && kill "$WORKER_PID" 2>/dev/null || true
  podman rm -f "$NGINX" "$API" "$PG" >/dev/null 2>&1 || true
  podman network rm "$NET" >/dev/null 2>&1 || true
}
trap cleanup EXIT
cleanup

CGO_ENABLED=0 go build -o "$WORK/bin/" ./cmd/api ./cmd/worker ./cmd/mediactl
podman build -q -t "$NGINX_IMAGE" deploy/nginx >/dev/null

# A 150-second clip: long enough to play through two 30-second links with hls.js buffering ahead.
[[ -f $WORK/fixture/long.mp4 ]] || ffmpeg -v error -y -f lavfi -i testsrc2=s=640x360:r=25:d=150 \
  -f lavfi -i sine=f=440:d=150 -c:v libopenh264 -b:v 500k -g 50 -c:a aac -b:a 64k -shortest \
  "$WORK/fixture/long.mp4"
rm -rf "$WORK/media"/*
"$WORK/bin/mediactl" dev-cert --dir "$WORK/certs" --hosts localhost,127.0.0.1 >/dev/null
chmod -R a+rX "$WORK/media" "$WORK/certs"

podman network create "$NET" >/dev/null
podman run -d --rm --name "$PG" --network "$NET" --network-alias pg -e POSTGRES_PASSWORD=e2e \
  -p 127.0.0.1:$PG_PORT:5432 docker.io/library/postgres:17-alpine >/dev/null
for _ in $(seq 60); do podman exec "$PG" pg_isready -U postgres >/dev/null 2>&1 && break; sleep 1; done
sleep 2

SECURE_LINK_SECRET=$(openssl rand -hex 32)
TOKEN_SECRET=$(openssl rand -hex 24)
WEBHOOK_ENCRYPTION_KEY=$(openssl rand -hex 32)
export DATABASE_URL="postgres://postgres:e2e@127.0.0.1:$PG_PORT/postgres?sslmode=disable"
export MEDIA_ROOT=$WORK/media LOG_FORMAT=text LOG_LEVEL=warn SECURE_LINK_SECRET TOKEN_SECRET WEBHOOK_ENCRYPTION_KEY
export PUBLIC_BASE_URL=https://localhost:$HTTPS_PORT METRICS_ADDR=127.0.0.1:0
"$WORK/bin/mediactl" migrate up >/dev/null

podman run -d --rm --name "$API" --network "$NET" --network-alias api --user 0:0 \
  -v "$WORK/bin/api:/usr/local/bin/api:ro,z" -v "$WORK/media:/data/media:z" \
  -e DATABASE_URL="postgres://postgres:e2e@pg:5432/postgres?sslmode=disable" -e MEDIA_ROOT=/data/media \
  -e HTTP_ADDR=:8080 -e PUBLIC_BASE_URL -e TRUST_PROXY_HEADERS=true -e LOG_FORMAT=json -e LOG_LEVEL=info \
  -e SECURE_LINK_SECRET -e TOKEN_SECRET -e WEBHOOK_ENCRYPTION_KEY -e ADMIN_ENABLED=false \
  -e HLS_LINK_TTL=30s -e COMPAT_PLAYER_HOST=127.0.0.1:$HTTPS_PORT \
  -e PUBLIC_RATE_LIMIT_RPS=500 -e PUBLIC_RATE_LIMIT_BURST=2000 \
  --entrypoint /usr/local/bin/api "$E2E_IMAGE" >/dev/null
podman run -d --rm --name "$NGINX" --network "$NET" \
  -p 127.0.0.1:$HTTPS_PORT:443 -e SECURE_LINK_SECRET \
  -v "$ROOT/deploy/nginx/tls/tls.conf:/etc/nginx/conf.d/tls.conf:ro,z" \
  -v "$WORK/certs:/etc/nginx/certs:ro,z" -v "$WORK/media:/data/media:ro,z" "$NGINX_IMAGE" >/dev/null

MEDIA_ROOT=$WORK/media "$WORK/bin/worker" >"$WORK/worker.log" 2>&1 &
WORKER_PID=$!

base=https://localhost:$HTTPS_PORT
for _ in $(seq 60); do curl -fsS --cacert "$WORK/certs/tls.crt" "$base/healthz" >/dev/null 2>&1 && break; sleep 1; done
curl -fsS --cacert "$WORK/certs/tls.crt" "$base/healthz" >/dev/null || { podman logs "$API" | tail -20; podman logs "$NGINX" | tail -20; exit 1; }

TENANT=$("$WORK/bin/mediactl" tenant create --name "Lock e2e" \
  --domains "localhost:$HTTPS_PORT,127.0.0.1:$HTTPS_PORT,myrobo.uz" | jq -er '.ID // .id')
export MEDIA_API_KEY
MEDIA_API_KEY=$("$WORK/bin/mediactl" apikey create --tenant "$TENANT" --name e2e | jq -er .api_key)
VIDEO=$(SSL_CERT_FILE=$WORK/certs/tls.crt "$WORK/bin/mediactl" upload --file "$WORK/fixture/long.mp4" \
  --base-url "$base" --title "Lock e2e" | grep -Eo '[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}' | head -1)
[[ -n $VIDEO ]] || { echo "upload failed"; exit 1; }
for _ in $(seq 180); do
  st=$(curl -fsS --cacert "$WORK/certs/tls.crt" -H "Authorization: Bearer $MEDIA_API_KEY" "$base/v1/videos/$VIDEO" | jq -r .status)
  [[ $st == ready || $st == failed ]] && break
  sleep 1
done
[[ $st == ready ]] || { echo "video $VIDEO: $st"; tail -20 "$WORK/worker.log"; exit 1; }

if [[ -n "${HOLD:-}" ]]; then
  echo "stack: $base  compat player https://127.0.0.1:$HTTPS_PORT  tenant $TENANT  video $VIDEO"
  echo "MEDIA_API_KEY=$MEDIA_API_KEY  DATABASE_URL=$DATABASE_URL"
  wait "$WORKER_PID"
  exit 0
fi

run() { # script browser [env...]
  local script=$1 b=$2; shift 2
  podman run --rm --network host --ipc host -v "$ROOT/e2e:/e2e:ro,z" -v "$WORK/bin/mediactl:/usr/local/bin/mediactl:ro,z" \
    -v "$WORK/certs:/certs:ro,z" -e SSL_CERT_FILE=/certs/tls.crt -e DATABASE_URL -e MEDIA_API_KEY -e MEDIA_VIDEO_ID="$VIDEO" -e E2E_TENANT="$TENANT" -e E2E_BROWSER="$b" \
    -e MEDIA_BASE_URL="$base" -e COMPAT_PLAYER_URL="https://127.0.0.1:$HTTPS_PORT" "$@" \
    "$E2E_IMAGE" python3 "/e2e/$script"
}
rc=0
for b in $BROWSERS; do
  echo "== $b"
  if run hls_lock_e2e.py "$b" >"$WORK/result-$b.json"; then echo "ok"; else echo "FAIL (see $WORK/result-$b.json)"; rc=1; fi
done
if [[ -n "${PLAYER_E2E:-}" ]]; then
  "$WORK/bin/mediactl" tenant set-hls-lock --id "$TENANT" --off >/dev/null
  echo "== player_e2e (lock off)"
  if run player_e2e.py all >"$WORK/result-player.json"; then echo "ok"; else echo "FAIL (see $WORK/result-player.json)"; rc=1; fi
fi
# The stack's own logs: no link or embed tokens (the api's request log and nginx's JSON formats).
podman logs "$NGINX" >"$WORK/nginx.log" 2>&1 || true
podman logs "$API" >"$WORK/api.log" 2>&1 || true
# The players' failure reports (hls_lock_e2e "refused" checks): one api log line each, without a
# link or a token.
want=0
for b in $BROWSERS; do
  want=$((want + $(python3 -c 'import json,sys; r=json.load(open(sys.argv[1])); print(sum(1 for k in ("on_refused","on_native_refused") if k in r))' "$WORK/result-$b.json" 2>/dev/null || echo 0)))
done
got=$(grep -c '"msg":"player event"' "$WORK/api.log" || true)
echo "== player event log lines: $got (want $want)"
if [[ "$got" != "$want" ]] || grep '"msg":"player event"' "$WORK/api.log" | grep -Eq '/hls/|"token"|"page"'; then
  echo "FAIL: player event log lines"; rc=1
fi
exit $rc

#!/usr/bin/env bash
# Reproduces / guards the "409 in the middle of a large upload" bug (ADR 0015) end to end:
# isolated api (own throwaway Postgres container and media dir, never the dev stack) behind
# e2e/tus_cut_proxy.py, which resets the browser's connection in the middle of a chunk and
# keeps the stale PATCH alive on the server; then e2e/tus_offset_e2e.py per browser.
#
#   e2e/run_tus_offset.sh                       # 2 GB + 5 GB, chrome firefox webkit
#   SIZES="200M" BROWSERS=chrome MBPS=80 e2e/run_tus_offset.sh   # throttled link
#   API_REF=<git ref> e2e/run_tus_offset.sh     # run against another build (e.g. before the fix)
#
# Needs: go, podman, openssl, python3; the browser image localhost/media-e2e:latest
# (podman build -t localhost/media-e2e:latest e2e/). Large fixtures live in $WORK (default
# ~/.cache/media-e2e-409, not tmpfs); they are reused between runs.
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT=$PWD
WORK=${WORK:-$HOME/.cache/media-e2e-409}
SIZES=${SIZES:-"2G 5G"}
BROWSERS=${BROWSERS:-"chrome firefox webkit"}
MBPS=${MBPS:-0}
CHUNK_MB=${CHUNK_MB:-32}
PG_PORT=${PG_PORT:-55440}
API_PORT=${API_PORT:-18080}
PROXY_PORT=${PROXY_PORT:-9443}
PG=ms-e2e409-pg
mkdir -p "$WORK"/{bin,fixture,media}

cleanup() {
  [[ -n "${API_PID:-}" ]] && kill "$API_PID" 2>/dev/null || true
  [[ -n "${PROXY_PID:-}" ]] && kill "$PROXY_PID" 2>/dev/null || true
  podman rm -f "$PG" >/dev/null 2>&1 || true
  [[ -n "${SRC:-}" && "$SRC" != "$ROOT" ]] && git -C "$ROOT" worktree remove --force "$SRC" 2>/dev/null || true
}
trap cleanup EXIT

# ---- build ---------------------------------------------------------------------------------
SRC=$ROOT
if [[ -n "${API_REF:-}" ]]; then
  SRC=$WORK/src-$(git rev-parse --short "$API_REF")
  git worktree add --detach "$SRC" "$API_REF" >/dev/null
fi
(cd "$SRC" && go build -o "$WORK/bin/" ./cmd/api ./cmd/mediactl)

# ---- throwaway Postgres --------------------------------------------------------------------
podman rm -f "$PG" >/dev/null 2>&1 || true
podman run -d --rm --name "$PG" -e POSTGRES_PASSWORD=e2e -p 127.0.0.1:$PG_PORT:5432 docker.io/library/postgres:17-alpine >/dev/null
for _ in $(seq 60); do podman exec "$PG" pg_isready -U postgres >/dev/null 2>&1 && break; sleep 1; done
sleep 2

export DATABASE_URL="postgres://postgres:e2e@127.0.0.1:$PG_PORT/postgres?sslmode=disable"
export MEDIA_ROOT=$WORK/media HTTP_ADDR=127.0.0.1:$API_PORT TRUST_PROXY_HEADERS=true LOG_FORMAT=text LOG_LEVEL=warn
export SECURE_LINK_SECRET=$(openssl rand -hex 24) TOKEN_SECRET=$(openssl rand -hex 24) WEBHOOK_ENCRYPTION_KEY=$(openssl rand -hex 32)
export ADMIN_ENABLED=true ADMIN_REQUIRE_2FA=false PUBLIC_BASE_URL=https://localhost:$PROXY_PORT
export MAX_UPLOAD_BYTES=$((8 << 30)) UPLOAD_CHUNK_MB=$CHUNK_MB PUBLIC_RATE_LIMIT_RPS=200 PUBLIC_RATE_LIMIT_BURST=1000
rm -rf "$WORK/media"/*
"$WORK/bin/mediactl" migrate up >/dev/null
for b in $BROWSERS; do  # one tenant per browser: the same file names never ask "duplicate?"
  "$WORK/bin/mediactl" tenant create --name "E2E-$b" --max-upload-bytes $((8 << 30)) >/dev/null
done
ADMIN_EMAIL=e2e@example.com
ADMIN_PASSWORD=$(openssl rand -hex 12)
echo "$ADMIN_PASSWORD" | "$WORK/bin/mediactl" admin create --email "$ADMIN_EMAIL" --name E2E >/dev/null

"$WORK/bin/api" >"$WORK/api.log" 2>&1 &
API_PID=$!
for _ in $(seq 30); do curl -fsS "http://127.0.0.1:$API_PORT/healthz" >/dev/null 2>&1 && break; sleep 0.5; done
kill -0 "$API_PID" 2>/dev/null || { echo "api did not start:"; cat "$WORK/api.log"; exit 1; }

# ---- proxy ---------------------------------------------------------------------------------
[[ -f $WORK/cert.pem ]] || openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj /CN=localhost \
  -keyout "$WORK/key.pem" -out "$WORK/cert.pem" >/dev/null 2>&1
: >"$WORK/cuts.jsonl"
python3 "$ROOT/e2e/tus_cut_proxy.py" --listen 127.0.0.1:$PROXY_PORT --upstream 127.0.0.1:$API_PORT \
  --cert "$WORK/cert.pem" --key "$WORK/key.pem" --log "$WORK/cuts.jsonl" --mbps "$MBPS" >"$WORK/proxy.log" 2>&1 &
PROXY_PID=$!
sleep 1
kill -0 "$PROXY_PID" 2>/dev/null || { echo "proxy did not start (port $PROXY_PORT busy?):"; cat "$WORK/proxy.log"; exit 1; }

# ---- fixtures (random bytes: a reordered or duplicated range changes the hash) --------------
FILES=""
for s in $SIZES; do
  f=$WORK/fixture/big-$s.mp4
  [[ -f $f ]] || head -c "$s" /dev/urandom >"$f"
  FILES+="${FILES:+,}/fixture/big-$s.mp4"
done

# ---- browsers ------------------------------------------------------------------------------
rc=0
for b in $BROWSERS; do
  echo "== $b ($SIZES, chunk ${CHUNK_MB} MiB, ${MBPS:-0} Mbit/s)"
  podman run --rm --network host --ipc host \
    -v "$ROOT/e2e:/e2e:ro,z" -v "$WORK/fixture:/fixture:ro,z" -v "$WORK/media:/media:ro,z" -v "$WORK:/work:z" \
    -e E2E_BROWSER="$b" -e E2E_TENANT="E2E-$b" -e MEDIA_BASE_URL="https://localhost:$PROXY_PORT" -e E2E_FILES="$FILES" \
    -e CUT_LOG=/work/cuts.jsonl -e MEDIA_DIR=/media -e EXPECT_CHUNK="${EXPECT_CHUNK:-$((CHUNK_MB << 20))}" -e E2E_TIMEOUT="${E2E_TIMEOUT:-3600}" \
    -e ADMIN_EMAIL="$ADMIN_EMAIL" -e ADMIN_PASSWORD="$ADMIN_PASSWORD" \
    localhost/media-e2e:latest python3 /e2e/tus_offset_e2e.py >"$WORK/result-$b.json" || rc=1
  # each browser uploads new videos; drop the finished bytes before the next one
  find "$WORK/media/uploads" -maxdepth 1 -type f -size +100M -delete 2>/dev/null || true
done
grep -h "^# " "$WORK"/proxy.log 2>/dev/null || true
exit $rc

# Deploying media-service

## Local / single machine (development, demos)

One file, `docker-compose.yml` at the repo root:

```sh
make init-env && make up-full      # or: docker compose --profile full up -d
```

| profile | services |
|---------|----------|
| (default, core) | postgres, migrate (one-shot), prepare (one-shot: volume owner + dev TLS cert), api (+ /admin), worker, nginx (HTTP 8000, HTTPS 8443), init (one-shot demo setup) |
| `monitoring` | prometheus, alertmanager, loki, alloy (log shipper), grafana |
| `backup` | pg-backup (pg_dump every 6 h), media-backup (restic) |
| `full` | all of the above |

Startup order is enforced with healthchecks and `depends_on` (`service_healthy`,
`service_completed_successfully`); every long-running service has a healthcheck and
`restart: unless-stopped`. Data lives in named volumes (`pgdata`, `media`, `grafana`,
`prometheus`, `loki`, `backups`, `certs`, `init-state`, `work`) and survives `make down`.
Configuration is only `.env` (see `.env.example`). Podman: `make init-env` detects it and sets
`OOM_SCORE_ADJ=500` (rootless podman refuses healthcheck `exec` otherwise) and the podman API socket
for the log shipper.

## Docker Swarm (pilot production)

Target: MyRobo's ARM64 servers running Docker Swarm. Files: `deploy/stack.yml`,
`deploy/backup/`, `deploy/observability/`. Not yet exercised on a real Swarm cluster (no Swarm
available while building) — see "Needs Jaloliddin" in `docs/PROGRESS.md`.

## 1. Images (multi-arch)

CI (`.github/workflows/ci.yml`, see the README section "CI and images") builds every image of
`docker-compose.yml` for `linux/amd64` and `linux/arm64`, scans it and pushes it to GitHub
Container Registry only on a push to `main` or of a `v*` tag (pull requests and manual runs never
push):

| image | used by |
|---|---|
| `ghcr.io/hashv0rt3x/media-service/api` | api, migrate (also `mediactl`) |
| `ghcr.io/hashv0rt3x/media-service/worker` | worker |
| `ghcr.io/hashv0rt3x/media-service/nginx` | nginx (config template baked in) |
| `ghcr.io/hashv0rt3x/media-service/postgres` | postgres, pg-backup |
| `ghcr.io/hashv0rt3x/media-service/loki` | monitoring profile (not in the stack) |

Tags: `main`, `latest` and `sha-<short commit>` only from a push to `main`; `1.2.0` and `1.2` only
from a push of a `v1.2.0` tag. No other branch, pull request or manual run pushes any tag (the push
job refuses one before pushing: `.github/scripts/check-push-tags.sh`). Deploy an immutable tag — a
release or `sha-…` — not `latest`.
Every image has a build provenance and an SBOM attestation; verify before deploying:

```sh
gh attestation verify oci://ghcr.io/hashv0rt3x/media-service/api:1.2.0 --repo HashV0rt3x/media-service
```

If the packages are private, the Swarm nodes need a read-only login
(`docker login ghcr.io` with a token that has `read:packages`) and `docker stack deploy
--with-registry-auth`.

## 2. Node preparation

```sh
docker node update --label-add media=true    <node-with-the-media-disk>
docker node update --label-add media-db=true <postgres-node>     # may be the same node
# on the media node:
sudo mkdir -p /srv/media /srv/backups && sudo chown 10001:10001 /srv/media
```

The local-filesystem storage (ADR 0002) means api, worker and nginx must share `/srv/media`,
so they are pinned to the `media=true` node. Scale out later with SeaweedFS (roadmap).

## 3. Secrets (never in the repository)

```sh
openssl rand -hex 24 | docker secret create media_pg_password -
printf 'postgres://media:%s@postgres:5432/media?sslmode=disable' "<same password>" | docker secret create media_db_url -
openssl rand -hex 32 | docker secret create media_token_secret -
openssl rand -hex 32 | docker secret create media_secure_link_secret -
openssl rand -hex 32 | docker secret create media_webhook_key -
openssl rand -hex 24 | docker secret create media_restic_password -
```

Store copies of all of them in the password manager: backups are useless without
`media_restic_password` and `media_webhook_key` (see `deploy/backup/README.md`).

## 4. Deploy

```sh
export IMAGE_TAG=1.2.0 PUBLIC_BASE_URL=https://media.<domain>   # or IMAGE_TAG=sha-<short commit>
# export IMAGE_PREFIX=ghcr.io/<owner>/<repo>   # only for a fork; default ghcr.io/hashv0rt3x/media-service
docker stack deploy --with-registry-auth -c deploy/stack.yml media
docker service logs -f media_migrate        # "app: …" / "nothing to do", then it exits
curl -fsS http://<media-node>:8080/readyz
```

Put HTTPS in front of port 8080 (existing reverse proxy / Traefik, or a TLS server block in
`deploy/nginx/templates`). `PUBLIC_BASE_URL` must be the public https origin. Whatever the
proxy, `/v1/uploads` must stream: no request buffering, HTTP/1.1 upstream, unlimited body
size, and a read timeout that covers one chunk on a slow link; see
`deploy/nginx/edge-proxy.conf.example` (an nginx server block to copy from) and ADR 0015.

## HLS link hardening (Phase 18, ADR 0018)

**Order.** nginx first, then the api: the new nginx accepts the old links and the new locked (`/l/`)
and app (`/a/`) forms; an old nginx answers the new forms with 404. Roll back in reverse: api
first, then nginx.

**Before deploying nginx**, check the link secret: the image refuses to start unless it is at
least 32 random bytes (64 hex characters, or 43+ in another encoding, no `"`, `$`, `\` or spaces).

```sh
docker exec $(docker ps -qf name=media_nginx) sh -c 'tr -d "\r\n" </run/secrets/media_secure_link_secret | wc -c'   # >= 64 for hex
```

If it is shorter, rotate it first (below). On a single server run with `docker compose` and an
`.env` file, check `.env` instead:

```sh
grep '^SECURE_LINK_SECRET=' .env | cut -d= -f2- | tr -d '\r\n' | wc -c                      # >= 64 for hex
```

**Settings** (api; defaults in brackets):

| Variable | Meaning |
|---|---|
| `HLS_LINK_TTL` [10m] | lifetime of the links of pages that run our player (embed, compat player, admin previews), 30s–1h; the player renews them before expiry |
| `HLS_REFRESH_RATE_LIMIT_RPS` / `_BURST` [5 / 100] | link refreshes per client IP (all hosts together) |
| `HLS_REFRESH_VIDEO_RATE_LIMIT_RPS` / `_BURST` [20 / 600] | link refreshes per video |

A playing viewer renews about once per 8 minutes (10-minute links), so 5/s per IP covers ~2,400
viewers behind one address (a school's NAT) and 20/s per video ~9,600 viewers of one video at the
same time. Raise them for bigger audiences; a refused refresh is retried after 10 s while the
current link still works.

**The origin lock** is per tenant and off by default. A platform admin turns it on in
`/admin/tenants/<id>` ("HLS link protection") or with
`mediactl tenant set-hls-lock --id <tenant> --on` (audited). Keep it off until playback has been
checked on real iPhones: iOS 17.1+ (hls.js) and iOS 17.0 or older (native HLS). Watch:

- nginx `hls_json` lines with `"status":403,"link":"ok"`: refused by the lock, with `ua`;
- `player_events_total{event="playback_refused"}` and the api's `player event` log lines;
- `hls_link_refresh_total{result="refused"|"rate_limited"}`.

Turning the lock off takes effect for new links at once; links already issued keep their mode
until they expire (at most `HLS_LINK_TTL` for player pages).

**Edge proxy / CDN** in front of nginx: forward the `Sec-Fetch-*` request headers, and do not cache
`/hls/` responses unless the cache honours `Vary` (the locked and app links carry
`Vary: Sec-Fetch-Site, Sec-Fetch-Dest`). Its access logs see link paths: keep them out of log
storage, as nginx does.

### Rotating the link secret

nginx checks one secret, so a rotation invalidates every link issued before it. Players of our
pages recover by themselves (a refused request is retried with a fresh link); `hls_url` links
handed to apps through the API stop working and must be requested again. Do it at a quiet time:

```sh
openssl rand -hex 32 | docker secret create media_secure_link_secret_v2 -
# Same deploy command as in "4. Deploy", with the new name (keep it in the deploy environment):
SECURE_LINK_SECRET_NAME=media_secure_link_secret_v2 docker stack deploy --with-registry-auth -c deploy/stack.yml media
docker service ps media_nginx media_api        # both running with the new secret
docker secret rm media_secure_link_secret       # so a deploy without the variable fails loudly
```

The next rotation uses `_v3`, and so on.

On a single server run with `docker compose`, the secret is `SECURE_LINK_SECRET` in `.env`: put the
output of `openssl rand -hex 32` there and recreate both containers that use it,
`docker compose up -d api nginx`.

## 5. First tenant

```sh
docker exec -it $(docker ps -qf name=media_api) mediactl tenant create --name MyRobo --domains "myrobo.uz,*.myrobo.uz"
docker exec -it $(docker ps -qf name=media_api) mediactl apikey create --tenant <id> --name myrobo-backend
```

## Admin UI (/admin)

```sh
read -rs PW; echo "$PW" | docker exec -i $(docker ps -qf name=media_api) mediactl admin create --email ops@<domain> --name Ops
```

Sign in at `https://media.<domain>/admin/login`; the stack sets `ADMIN_REQUIRE_2FA=true`, so the
first page is the 2FA enrolment. Recovery: `mediactl admin unlock|reset-2fa|set-password --email …`.
The admin UI needs HTTPS (its cookies are `Secure`/`__Host-`). Recommended: allow `/admin` only
from the office/VPN at the TLS proxy (or an nginx `allow`/`deny` block in `media-locations.inc`).

**Brand** (Phase 19). `BRAND_NAME` (default `Oqim`, up to 40 characters) is the name in page
titles, the sidebar and the sign-in page. `BRAND_LOGO_FILE` and `BRAND_ICON_FILE` (optional)
replace the built-in logo and favicon: an SVG, PNG or WebP file of at most 256 KB, mounted
read-only into the api container. They are checked at start, and the api does not start with a bad
file. They are served at `/admin/brand/logo` and `/admin/brand/icon` with their own policy
(`sandbox`, nothing loads), so an SVG opened directly cannot run script on the admin origin.
`TOTP_ISSUER` (default `media-service`) names the accounts in authenticator apps and does not
follow `BRAND_NAME`. Changing it affects new enrolments only: existing codes keep working, under the
old name in the apps.

## Resource limits (per replica)

| service | replicas | CPU limit | memory limit |
|---------|----------|-----------|--------------|
| api | **1** (see below) | 1 | 512 MiB |
| worker (ffmpeg) | 1 | 3 | 3 GiB |
| nginx | 1 | 2 | 512 MiB |
| postgres | 1 | 2 | 2 GiB |
| pg-backup / media-backup | 1 | 1 | 0.5 / 1 GiB |

### Exactly one api replica (resumable uploads)

tus uploads are written to the node's disk (`/srv/media/uploads`) and tusd locks each upload
inside the api process. That lock is what keeps a retried chunk from racing a broken one
(the cause of the "HTTP 409 in the middle of a large upload" bug, ADR 0015), and it is not
shared between processes. So:

- `deploy/stack.yml` runs `api` with `replicas: 1` and `update_config.order: stop-first`;
  an update costs a few seconds of api downtime, and uploads resume from the saved offset.
- The api holds a Postgres advisory lock for its lifetime. A second api process on the same
  database waits 30 s for it (the old task shutting down) and then exits with
  `another api process is running against this database …`. Do not "fix" that by raising
  `replicas`.
- Scaling the api out needs shared upload storage (S3/SeaweedFS) and a shared tus locker
  first; until then scale the worker, not the api.

Rate limits are per api replica (ADR 0009).

## Observability

The `monitoring` profile of `docker-compose.yml` + `deploy/observability/` contain Prometheus, alert
rules, Alertmanager, Loki, Alloy and Grafana with the pilot dashboard; deploy them as a
second stack on the `backend` network (scrape `api:8080` and `worker:9090`; Alloy needs the
Docker socket of each node).
